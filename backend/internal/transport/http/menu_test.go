package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/menu/domain"
)

type fakeMenu struct {
	MenuUseCases
	accessErr error
}

func (m fakeMenu) CheckAccess(context.Context, string, bool) error { return m.accessErr }
func (fakeMenu) CreateCategory(context.Context, string, string) (domain.Category, error) {
	return domain.Category{}, errors.New("database password=private-secret")
}

func TestMenuGuardPrecedesBodyAndIDValidation(t *testing.T) {
	router := NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), WithMenu(fakeMenu{accessErr: auth.ErrForbidden}))
	for _, route := range []struct{ method, path string }{
		{"GET", "/api/v1/menu/items?q=bad&number=bad"}, {"GET", "/api/v1/menu/categories?unknown=x"},
		{"POST", "/api/v1/menu/items"}, {"POST", "/api/v1/menu/categories"},
		{"PATCH", "/api/v1/menu/items/bad-id"}, {"PATCH", "/api/v1/menu/categories/bad-id"},
	} {
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(route.method, route.path, strings.NewReader("invalid json")))
		if res.Code != 403 {
			t.Fatalf("guard did not deny first: %s %s => %d", route.method, route.path, res.Code)
		}
	}
}

func TestMenuErrorsNeverExposeDatabaseDetails(t *testing.T) {
	var logs bytes.Buffer
	router := NewRouter(nil, slog.New(slog.NewJSONHandler(&logs, nil)), WithMenu(fakeMenu{}))
	res := staffRequest(t, router, "POST", "/menu/categories", "private-token", map[string]string{"name": "Food"})
	if res.Code != 500 || strings.Contains(res.Body.String()+logs.String(), "private-secret") || strings.Contains(logs.String(), "private-token") {
		t.Fatal("menu error exposed database details or token")
	}
}

func TestOptionalMenuFieldsRejectNullAndWrongTypes(t *testing.T) {
	for _, raw := range []string{"null", `"true"`, "1", "{}"} {
		if _, err := optionalJSONField[bool](json.RawMessage(raw)); err == nil {
			t.Fatalf("invalid boolean patch accepted: %s", raw)
		}
	}
	if value, err := optionalJSONField[bool](json.RawMessage("false")); err != nil || value == nil || *value {
		t.Fatal("explicit false must be preserved")
	}
	if value, err := optionalJSONField[int64](json.RawMessage("0")); err != nil || value == nil || *value != 0 {
		t.Fatal("explicit zero must be preserved")
	}
	if value, err := optionalJSONField[int64](nil); err != nil || value != nil {
		t.Fatal("absent field must remain absent")
	}
}
