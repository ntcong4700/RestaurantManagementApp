package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthEndpoints(t *testing.T) {
	tests := []struct {
		name   string
		path   string
		method string
		check  func(context.Context) error
		status int
		code   string
	}{
		{"live without database", "/api/v1/health/live", "GET", func(context.Context) error { t.Fatal("liveness must not ping database"); return nil }, 200, ""},
		{"ready", "/api/v1/health/ready", "GET", func(ctx context.Context) error {
			if _, ok := ctx.Deadline(); !ok {
				t.Error("readiness check must have a deadline")
			}
			return nil
		}, 200, ""},
		{"database unavailable", "/api/v1/health/ready", "GET", func(context.Context) error { return errors.New("postgres://secret") }, 503, "not_ready"},
		{"panic", "/api/v1/health/ready", "GET", func(context.Context) error { panic("secret") }, 500, "internal_error"},
		{"unknown endpoint", "/api/v1/missing", "GET", nil, 404, "not_found"},
		{"legacy endpoint not exposed", "/api/tables", "POST", nil, 404, "not_found"},
		{"method not allowed", "/api/v1/health/live", "POST", nil, 405, "method_not_allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			router := NewRouter(tt.check, slog.New(slog.NewJSONHandler(&logs, nil)))
			req := httptest.NewRequest(tt.method, tt.path+"?token=secret", nil)
			req.Header.Set("Authorization", "Bearer secret")
			req.Header.Set("X-Request-ID", "untrusted")
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			if res.Code != tt.status {
				t.Fatalf("status = %d, want %d: %s", res.Code, tt.status, res.Body)
			}
			id := res.Header().Get("X-Request-ID")
			if id == "" || id == "untrusted" {
				t.Fatal("expected server-generated request ID")
			}
			if res.Header().Get("Content-Type") != "application/json" {
				t.Fatal("response must be JSON")
			}
			if strings.Contains(res.Body.String()+logs.String(), "secret") {
				t.Fatal("response or logs contain sensitive request/database information")
			}
			if !strings.Contains(logs.String(), id) {
				t.Fatal("access log missing request ID")
			}
			var body struct {
				Status    string `json:"status"`
				RequestID string `json:"request_id"`
				Error     struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if tt.code != "" {
				if body.Error.Code != tt.code || body.RequestID != id {
					t.Fatalf("unexpected error response: %s", res.Body)
				}
			} else if body.Status != "ok" {
				t.Fatalf("unexpected health response: %s", res.Body)
			}
		})
	}
}

func TestRequestIDsAreUnique(t *testing.T) {
	router := NewRouter(nil, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	ids := make(map[string]bool)
	for range 2 {
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/v1/health/live", nil))
		id := res.Header().Get("X-Request-ID")
		if ids[id] {
			t.Fatal("request ID reused")
		}
		ids[id] = true
	}
}
