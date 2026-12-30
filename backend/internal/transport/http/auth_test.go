package http

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"restaurant-management-app/internal/auth/domain"
)

type deniedAuth struct{ AuthUseCases }

func (deniedAuth) Login(context.Context, string, []byte) (domain.Grant, error) {
	return domain.Grant{}, domain.ErrUnauthorized
}

func (deniedAuth) Refresh(context.Context, string) (domain.Grant, error) {
	return domain.Grant{}, errors.New("private database error password=secret")
}

func TestAuthJSONValidation(t *testing.T) {
	for _, tt := range []struct {
		body, contentType string
		status            int
	}{
		{`{}`, "application/json", 400},
		{`null`, "application/json", 400},
		{`{"username":"owner","password":"long-enough-password","role":"root"}`, "application/json", 400},
		{`{`, "application/json", 400},
		{`{} {}`, "application/json", 400},
		{`{}`, "text/plain", 415},
		{`{}`, "", 415},
		{`{"username":"owner","password":"` + strings.Repeat("x", 9000) + `"}`, "application/json", 413},
		{`{"username":"owner","password":"long-enough-password"}` + strings.Repeat(" ", 9000), "application/json", 413},
	} {
		router := NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), WithAuth(deniedAuth{}))
		req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(tt.body))
		req.Header.Set("Content-Type", tt.contentType)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != tt.status {
			t.Fatalf("status=%d want %d: %s", res.Code, tt.status, res.Body)
		}
	}
}

func TestLoginRateLimitsIgnoreForwardedHeaders(t *testing.T) {
	router := NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), WithAuth(deniedAuth{}))
	for i := range 6 {
		username := "OWNER"
		if i%2 == 0 {
			username = "owner"
		}
		req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"username":"`+username+`","password":"long-enough-password"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("X-Forwarded-For", "203.0.113."+strconv.Itoa(i+1))
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		want := 401
		if i == 5 {
			want = 429
		}
		if res.Code != want {
			t.Fatalf("attempt %d: status=%d want %d", i+1, res.Code, want)
		}
	}
}

func TestIPRateLimitAcrossAccounts(t *testing.T) {
	router := NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), WithAuth(deniedAuth{}))
	for i := range 31 {
		req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"username":"user_`+strconv.Itoa(i)+`","password":"long-enough-password"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", "203.0.113."+strconv.Itoa(i+1))
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		want := 401
		if i == 30 {
			want = 429
		}
		if res.Code != want {
			t.Fatalf("request %d: status=%d want %d", i+1, res.Code, want)
		}
	}
}

func TestLimiterIsBoundedAndExpires(t *testing.T) {
	now := time.Now()
	limiter := newLimiter(func() time.Time { return now })
	if !limiter.allow("one", 1, time.Minute) || limiter.allow("one", 1, time.Minute) {
		t.Fatal("window limit not enforced")
	}
	for range 9999 {
		limiter.entries[string(rune(len(limiter.entries)+256))] = bucket{until: now.Add(time.Minute)}
	}
	if limiter.allow("overflow", 1, time.Minute) || len(limiter.entries) != 10000 {
		t.Fatal("limiter exceeded bounded capacity")
	}
	now = now.Add(time.Minute)
	if !limiter.allow("overflow", 1, time.Minute) {
		t.Fatal("expired entries were not reclaimed")
	}
}

func TestPasswordWorkIsBounded(t *testing.T) {
	h := &authHandler{work: make(chan struct{}, 2)}
	h.work <- struct{}{}
	h.work <- struct{}{}
	res := httptest.NewRecorder()
	if h.acquire(res, httptest.NewRequest("POST", "/", nil)) || res.Code != 429 {
		t.Fatal("password concurrency guard did not reject excess work")
	}
}

func TestAuthErrorsNeverExposeDatabaseDetails(t *testing.T) {
	var logs bytes.Buffer
	router := NewRouter(nil, slog.New(slog.NewJSONHandler(&logs, nil)), WithAuth(deniedAuth{}))
	res := request(t, router, "POST", "/refresh", "", map[string]string{"refresh_token": "private-token"})
	if res.Code != 500 || strings.Contains(res.Body.String()+logs.String(), "secret") || strings.Contains(logs.String(), "private-token") {
		t.Fatal("raw internal error or token leaked")
	}
}
