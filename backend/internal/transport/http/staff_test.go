package http

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"restaurant-management-app/internal/users/domain"
)

type fakeStaff struct {
	StaffUseCases
	accessErr error
	createErr error
}

func (s fakeStaff) CheckAccess(context.Context, string) error { return s.accessErr }
func (s fakeStaff) Create(context.Context, string, string, []byte) (domain.Staff, error) {
	return domain.Staff{}, s.createErr
}

func TestStaffGuardRunsBeforeBodyAndIDValidation(t *testing.T) {
	router := NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), WithStaff(fakeStaff{accessErr: domain.ErrForbidden}))
	for _, route := range []struct{ method, path string }{
		{"GET", "/api/v1/users?invalid=value"}, {"POST", "/api/v1/users"},
		{"PATCH", "/api/v1/users/invalid/status"}, {"POST", "/api/v1/users/invalid/reset-password"},
	} {
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(route.method, route.path, strings.NewReader("invalid json")))
		if res.Code != 403 {
			t.Fatalf("guard did not deny first: %s %s => %d", route.method, route.path, res.Code)
		}
	}
}

func TestStaffAndAuthSharePasswordWorkLimit(t *testing.T) {
	limits := NewSecurityLimits()
	limits.work <- struct{}{}
	limits.work <- struct{}{}
	router := NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)),
		WithAuth(deniedAuth{}, limits), WithStaff(fakeStaff{}, limits))
	login := request(t, router, "POST", "/login", "", map[string]string{"username": "owner", "password": "temporary-password"})
	create := staffRequest(t, router, "POST", "/users", "test-token", map[string]string{"username": "employee", "password": "temporary-password"})
	if login.Code != 429 || create.Code != 429 {
		t.Fatal("auth and staff password work must share the same bounded slots")
	}
}

func TestStaffErrorsDoNotExposeDatabaseDetails(t *testing.T) {
	var logs bytes.Buffer
	router := NewRouter(nil, slog.New(slog.NewJSONHandler(&logs, nil)),
		WithStaff(fakeStaff{createErr: errors.New("database password=private-secret")}))
	res := staffRequest(t, router, "POST", "/users", "private-token", map[string]string{"username": "employee", "password": "temporary-password"})
	if res.Code != 500 {
		t.Fatal("unexpected error status")
	}
	for _, secret := range []string{"private-secret", "private-token", "temporary-password"} {
		if strings.Contains(res.Body.String()+logs.String(), secret) {
			t.Fatal("secret leaked through staff error handling or logs")
		}
	}
}

func TestStaffFilterValidation(t *testing.T) {
	filter, err := staffFilter("")
	if err != nil || filter.Limit != 20 || filter.Offset != 0 || filter.Status != "" {
		t.Fatal("unexpected defaults")
	}
	for _, raw := range []string{"limit=0", "limit=101", "offset=-1", "offset=10001",
		"status=", "status=root", "status=active&status=disabled", "limit=1&limit=2", "%zz", "role=root"} {
		if _, err := staffFilter(raw); err == nil {
			t.Fatalf("accepted invalid query %s", raw)
		}
	}
}
