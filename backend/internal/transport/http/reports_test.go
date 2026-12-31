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
	"restaurant-management-app/internal/reports/domain"
)

type fakeReports struct{ accessErr, reportErr error }

func (f fakeReports) CheckAccess(context.Context, string) error { return f.accessErr }
func (f fakeReports) Daily(context.Context, string, domain.Filter) (domain.Report, error) {
	return domain.Report{}, f.reportErr
}
func TestReportGuardBeforeQueryValidation(t *testing.T) {
	router := NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), WithReports(fakeReports{accessErr: auth.ErrForbidden}))
	for _, query := range []string{"", "?from=bad&unknown=1", "?collector_id=12345678-1234-1234-1234-123456789abc"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/reports/revenue/daily"+query, nil))
		if w.Code != 403 {
			t.Fatal("staff reached report query validation")
		}
	}
}
func TestReportErrorsAreSecretSafe(t *testing.T) {
	var logs bytes.Buffer
	for _, tt := range []struct {
		err  error
		want int
		code string
	}{
		{errors.New("database password=private-secret"), 500, "internal_error"},
		{domain.ErrOverflow, 422, "report_overflow"},
	} {
		router := NewRouter(nil, slog.New(slog.NewJSONHandler(&logs, nil)), WithReports(fakeReports{reportErr: tt.err}))
		r := httptest.NewRequest("GET", "/api/v1/reports/revenue/daily?from=2026-12-31&to=2026-12-31", nil)
		r.Header.Set("Authorization", "Bearer private-token")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != tt.want || !strings.Contains(w.Body.String(), tt.code) {
			t.Fatal("unexpected report error mapping")
		}
		if strings.Contains(w.Body.String()+logs.String(), "private-secret") || strings.Contains(logs.String(), "private-token") {
			t.Fatal("report error leaked a secret")
		}
	}
}
