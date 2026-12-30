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

	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/dining/domain"
)

type fakeDining struct {
	DiningUseCases
	accessErr error
}

func (d fakeDining) CheckAccess(context.Context, string, bool) error { return d.accessErr }
func (fakeDining) CreateTable(context.Context, string, string) (domain.Table, error) {
	return domain.Table{}, errors.New("database password=private-secret")
}

func TestDiningGuardPrecedesBodyAndIDValidation(t *testing.T) {
	router := NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), WithDining(fakeDining{accessErr: auth.ErrForbidden}))
	for _, route := range []struct{ method, path string }{
		{"GET", "/api/v1/tables?unknown=value"}, {"POST", "/api/v1/tables"},
		{"PATCH", "/api/v1/tables/bad-id"}, {"POST", "/api/v1/tables/bad-id/sessions"},
		{"GET", "/api/v1/sessions/bad-id"},
	} {
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(route.method, route.path, strings.NewReader("invalid json")))
		if res.Code != 403 {
			t.Fatalf("guard did not deny first: %s %s => %d", route.method, route.path, res.Code)
		}
	}
}

func TestDiningErrorsNeverExposeDatabaseDetails(t *testing.T) {
	var logs bytes.Buffer
	router := NewRouter(nil, slog.New(slog.NewJSONHandler(&logs, nil)), WithDining(fakeDining{}))
	res := staffRequest(t, router, "POST", "/tables", "private-token", map[string]string{"number": "T1"})
	if res.Code != 500 || strings.Contains(res.Body.String()+logs.String(), "private-secret") || strings.Contains(logs.String(), "private-token") {
		t.Fatal("dining error exposed database details or token")
	}
}
