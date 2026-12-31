package http

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"restaurant-management-app/internal/auth/domain"
)

type AuthUseCases interface {
	Login(context.Context, string, []byte) (domain.Grant, error)
	Refresh(context.Context, string) (domain.Grant, error)
	Authenticate(context.Context, string) (domain.Principal, error)
	Logout(context.Context, string) error
	ChangePassword(context.Context, string, []byte, []byte) error
}

// SecurityLimits shares password-work slots and bounded rate-limit storage
// across auth and staff endpoints when wired with the same instance.
type SecurityLimits struct {
	limiter *limiter
	work    chan struct{}
}

func NewSecurityLimits() *SecurityLimits {
	return &SecurityLimits{limiter: newLimiter(time.Now), work: make(chan struct{}, 2)}
}

func securityLimits(options []*SecurityLimits) *SecurityLimits {
	if len(options) > 0 && options[0] != nil {
		return options[0]
	}
	return NewSecurityLimits()
}

func WithAuth(auth AuthUseCases, shared ...*SecurityLimits) Option {
	limits := securityLimits(shared)
	h := &authHandler{auth: auth, limiter: limits.limiter, work: limits.work}
	return func(r *chi.Mux) {
		r.Route("/api/v1/auth", func(r chi.Router) {
			r.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
					defer cancel()
					next.ServeHTTP(w, r.WithContext(ctx))
				})
			})
			r.Post("/login", h.login)
			r.Post("/refresh", h.refresh)
			r.Get("/me", h.me)
			r.Post("/logout", h.logout)
			r.Post("/change-password", h.changePassword)
		})
	}
}

type authHandler struct {
	auth    AuthUseCases
	limiter *limiter
	work    chan struct{}
}

func peerIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return "unknown"
}

func digestKey(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func (h *authHandler) limited(w http.ResponseWriter, r *http.Request, key string, count int, window time.Duration) bool {
	if h.limiter.allow(key, count, window) {
		return false
	}
	w.Header().Set("Retry-After", strconv.Itoa(int(window/time.Second)))
	rateError(w, r)
	return true
}

func rateError(w http.ResponseWriter, r *http.Request) {
	if w.Header().Get("Retry-After") == "" {
		w.Header().Set("Retry-After", "60")
	}
	writeError(w, r, http.StatusTooManyRequests, "rate_limited", "Too many requests; try again later")
}

func (h *authHandler) acquire(w http.ResponseWriter, r *http.Request) bool {
	select {
	case h.work <- struct{}{}:
		return true
	default:
		rateError(w, r)
		return false
	}
}

func decodeAuth(w http.ResponseWriter, r *http.Request, value any) bool {
	return decodeJSON(w, r, value, 8)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, value any, maxKiB int64) bool {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		writeError(w, r, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxKiB<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err = decoder.Decode(value)
	if err == nil {
		var extra any
		if extraErr := decoder.Decode(&extra); extraErr != io.EOF {
			err = extraErr
			if err == nil {
				err = errors.New("extra JSON data")
			}
		}
	}
	if err != nil {
		var maxBody *http.MaxBytesError
		if errors.As(err, &maxBody) {
			writeError(w, r, http.StatusRequestEntityTooLarge, "payload_too_large", fmt.Sprintf("Request body exceeds %d KiB", maxKiB))
		} else {
			writeError(w, r, http.StatusBadRequest, "bad_request", "Invalid JSON request")
		}
		return false
	}
	return true
}

func bearer(r *http.Request) string {
	values := r.Header.Values("Authorization")
	if len(values) != 1 || len(values[0]) > 128 {
		return ""
	}
	parts := strings.Fields(values[0])
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return parts[1]
}

func authError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrUnauthorized), errors.Is(err, domain.ErrNotFound):
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "Invalid credentials or session")
	case errors.Is(err, domain.ErrBadPassword):
		writeError(w, r, http.StatusBadRequest, "bad_request", "New password must differ and contain 12-128 bytes")
	default:
		writeError(w, r, http.StatusInternalServerError, "internal_error", "Internal server error")
	}
}

func identity(user domain.Identity) map[string]any {
	return map[string]any{"id": user.ID, "username": user.Username, "role": user.Role, "must_change_password": user.MustChangePassword}
}

func grantResponse(w http.ResponseWriter, grant domain.Grant) {
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": grant.AccessToken, "refresh_token": grant.RefreshToken, "token_type": "Bearer",
		"access_expires_at": grant.AccessExpiresAt, "refresh_expires_at": grant.RefreshExpiresAt, "user": identity(grant.User),
	})
}

func (h *authHandler) login(w http.ResponseWriter, r *http.Request) {
	if h.limited(w, r, "login-ip:"+peerIP(r), 30, 15*time.Minute) {
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	if body.Username == "" || body.Password == "" {
		writeError(w, r, http.StatusBadRequest, "bad_request", "Username and password are required")
		return
	}
	// The tight limit is per account and address, so a stranger cannot lock out
	// the real user. The account-wide cap still stops distributed guessing.
	account := digestKey(strings.ToLower(body.Username))
	if h.limited(w, r, "login-user-ip:"+account+":"+peerIP(r), 5, 15*time.Minute) ||
		h.limited(w, r, "login-user:"+account, 50, 15*time.Minute) || !h.acquire(w, r) {
		return
	}
	defer func() { <-h.work }()
	secret := []byte(body.Password)
	defer clear(secret)
	grant, err := h.auth.Login(r.Context(), body.Username, secret)
	if err != nil {
		authError(w, r, err)
		return
	}
	grantResponse(w, grant)
}

func (h *authHandler) refresh(w http.ResponseWriter, r *http.Request) {
	if h.limited(w, r, "refresh-ip:"+peerIP(r), 60, time.Minute) {
		return
	}
	var body struct {
		RefreshToken string `json:"refresh_token"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	if body.RefreshToken == "" {
		writeError(w, r, http.StatusBadRequest, "bad_request", "Refresh token is required")
		return
	}
	grant, err := h.auth.Refresh(r.Context(), body.RefreshToken)
	if err != nil {
		authError(w, r, err)
		return
	}
	grantResponse(w, grant)
}

func (h *authHandler) me(w http.ResponseWriter, r *http.Request) {
	principal, err := h.auth.Authenticate(r.Context(), bearer(r))
	if err != nil {
		authError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, identity(principal.User))
}

func (h *authHandler) logout(w http.ResponseWriter, r *http.Request) {
	if err := h.auth.Logout(r.Context(), bearer(r)); err != nil {
		authError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func (h *authHandler) changePassword(w http.ResponseWriter, r *http.Request) {
	access := bearer(r)
	if access == "" {
		authError(w, r, domain.ErrUnauthorized)
		return
	}
	if h.limited(w, r, "password-ip:"+peerIP(r), 10, 15*time.Minute) ||
		h.limited(w, r, "password-token:"+digestKey(access), 5, 15*time.Minute) {
		return
	}
	var body struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if !decodeAuth(w, r, &body) || !h.acquire(w, r) {
		return
	}
	defer func() { <-h.work }()
	if body.Current == "" || body.New == "" {
		writeError(w, r, http.StatusBadRequest, "bad_request", "Current and new passwords are required")
		return
	}
	current, next := []byte(body.Current), []byte(body.New)
	defer clear(current)
	defer clear(next)
	if err := h.auth.ChangePassword(r.Context(), access, current, next); err != nil {
		authError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

type bucket struct {
	count int
	until time.Time
}

// Fixed windows, bounded memory, no goroutines, no trust in forwarded headers.
type limiter struct {
	mu      sync.Mutex
	entries map[string]bucket
	now     func() time.Time
	sweepAt time.Time
}

func newLimiter(now func() time.Time) *limiter {
	return &limiter{entries: make(map[string]bucket), now: now}
}

func (l *limiter) allow(key string, count int, window time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if !now.Before(l.sweepAt) {
		for key, entry := range l.entries {
			if !now.Before(entry.until) {
				delete(l.entries, key)
			}
		}
		l.sweepAt = now.Add(time.Minute)
	}
	entry, exists := l.entries[key]
	if !exists || !now.Before(entry.until) {
		if !exists && len(l.entries) >= 10000 {
			return false
		}
		entry = bucket{until: now.Add(window)}
	}
	if entry.count >= count {
		return false
	}
	entry.count++
	l.entries[key] = entry
	return true
}
