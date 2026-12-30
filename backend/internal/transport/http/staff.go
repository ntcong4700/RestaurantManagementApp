package http

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/users/domain"
)

type StaffUseCases interface {
	CheckAccess(context.Context, string) error
	Create(context.Context, string, string, []byte) (domain.Staff, error)
	List(context.Context, string, domain.StaffFilter) (domain.StaffPage, error)
	SetStatus(context.Context, string, string, string) (domain.Staff, error)
	ResetPassword(context.Context, string, string, []byte) error
}

func WithStaff(staff StaffUseCases, shared ...*SecurityLimits) Option {
	limits := securityLimits(shared)
	h := &staffHandler{staff: staff, gate: &authHandler{limiter: limits.limiter, work: limits.work}}
	return func(r *chi.Mux) {
		r.Group(func(r chi.Router) {
			r.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
					defer cancel()
					r = r.WithContext(ctx)
					if err := staff.CheckAccess(ctx, bearer(r)); err != nil {
						staffError(w, r, err)
						return
					}
					next.ServeHTTP(w, r)
				})
			})
			r.Get("/api/v1/users", h.list)
			r.Post("/api/v1/users", h.create)
			r.Patch("/api/v1/users/{id}/status", h.status)
			r.Post("/api/v1/users/{id}/reset-password", h.resetPassword)
		})
	}
}

type staffHandler struct {
	staff StaffUseCases
	gate  *authHandler
}

func staffError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrUnauthorized):
		authError(w, r, auth.ErrUnauthorized)
	case errors.Is(err, domain.ErrForbidden):
		writeError(w, r, http.StatusForbidden, "forbidden", "Root permission required; root/self targets cannot be managed")
	case errors.Is(err, domain.ErrPasswordChangeRequired):
		writeError(w, r, http.StatusForbidden, "password_change_required", "Change password before managing staff")
	case errors.Is(err, domain.ErrInvalidStaffInput), errors.Is(err, domain.ErrInvalidUsername), errors.Is(err, domain.ErrInvalidPassword):
		writeError(w, r, http.StatusBadRequest, "bad_request", "Invalid staff input or password policy")
	case errors.Is(err, domain.ErrUsernameTaken):
		writeError(w, r, http.StatusConflict, "conflict", "Username already in use")
	case errors.Is(err, domain.ErrStaffNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "Staff not found")
	default:
		writeError(w, r, http.StatusInternalServerError, "internal_error", "Internal server error")
	}
}

func staffResponse(user domain.Staff) map[string]any {
	return map[string]any{
		"id": user.ID, "username": user.Username, "role": user.Role, "status": user.Status,
		"must_change_password": user.MustChangePassword, "created_at": user.CreatedAt, "disabled_at": user.DisabledAt,
	}
}

func (h *staffHandler) passwordWork(w http.ResponseWriter, r *http.Request) bool {
	if h.gate.limited(w, r, "staff-hash-ip:"+peerIP(r), 30, 15*time.Minute) ||
		h.gate.limited(w, r, "staff-hash-token:"+digestKey(bearer(r)), 20, 15*time.Minute) {
		return false
	}
	return h.gate.acquire(w, r)
}

func (h *staffHandler) create(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeAuth(w, r, &body) || !h.passwordWork(w, r) {
		return
	}
	defer func() { <-h.gate.work }()
	secret := []byte(body.Password)
	defer clear(secret)
	user, err := h.staff.Create(r.Context(), bearer(r), body.Username, secret)
	if err != nil {
		staffError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, staffResponse(user))
}

func staffFilter(raw string) (domain.StaffFilter, error) {
	filter := domain.StaffFilter{Limit: 20}
	query, err := url.ParseQuery(raw)
	if err != nil {
		return filter, domain.ErrInvalidStaffInput
	}
	for key, values := range query {
		if len(values) != 1 {
			return filter, domain.ErrInvalidStaffInput
		}
		switch key {
		case "limit":
			filter.Limit, err = strconv.Atoi(values[0])
		case "offset":
			filter.Offset, err = strconv.Atoi(values[0])
		case "status":
			if values[0] == "" {
				return filter, domain.ErrInvalidStaffInput
			}
			filter.Status = values[0]
		default:
			return filter, domain.ErrInvalidStaffInput
		}
		if err != nil {
			return filter, domain.ErrInvalidStaffInput
		}
	}
	return filter, filter.Validate()
}

func (h *staffHandler) list(w http.ResponseWriter, r *http.Request) {
	filter, err := staffFilter(r.URL.RawQuery)
	if err != nil {
		staffError(w, r, err)
		return
	}
	page, err := h.staff.List(r.Context(), bearer(r), filter)
	if err != nil {
		staffError(w, r, err)
		return
	}
	items := make([]map[string]any, 0, len(page.Items))
	for _, user := range page.Items {
		items = append(items, staffResponse(user))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": page.Total, "limit": page.Limit, "offset": page.Offset})
}

func (h *staffHandler) status(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Status string `json:"status"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	user, err := h.staff.SetStatus(r.Context(), bearer(r), chi.URLParam(r, "id"), body.Status)
	if err != nil {
		staffError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, staffResponse(user))
}

func (h *staffHandler) resetPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if !decodeAuth(w, r, &body) || !h.passwordWork(w, r) {
		return
	}
	defer func() { <-h.gate.work }()
	secret := []byte(body.Password)
	defer clear(secret)
	if err := h.staff.ResetPassword(r.Context(), bearer(r), chi.URLParam(r, "id"), secret); err != nil {
		staffError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}
