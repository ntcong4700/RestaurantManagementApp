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
	"restaurant-management-app/internal/payments/domain"
)

type fakePayments struct {
	PaymentUseCases
	accessErr error
}

func (p fakePayments) CheckAccess(context.Context, string) error { return p.accessErr }
func (fakePayments) Create(context.Context, string, string, string, domain.Input) (domain.Receipt, error) {
	return domain.Receipt{}, errors.New("database password=private-secret")
}

func TestPaymentGuardPrecedesKeyBodyAndPath(t *testing.T) {
	router := NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), WithPayments(fakePayments{accessErr: auth.ErrForbidden}))
	for _, method := range []string{"GET", "POST"} {
		r := httptest.NewRequest(method, "/api/v1/sessions/bad/payments?unknown=1", strings.NewReader("invalid"))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal("guard must deny before input validation")
		}
	}
}

func TestPaymentErrorsAndDuplicateKeyHeaders(t *testing.T) {
	var logs bytes.Buffer
	router := NewRouter(nil, slog.New(slog.NewJSONHandler(&logs, nil)), WithPayments(fakePayments{}))
	payload := `{"method":"cash","pay_all":true}`
	r := httptest.NewRequest("POST", "/api/v1/sessions/id/payments", strings.NewReader(payload))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer private-token")
	r.Header.Add("Idempotency-Key", "private-key")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != 500 || strings.Contains(w.Body.String()+logs.String(), "private-secret") || strings.Contains(logs.String(), "private-token") || strings.Contains(logs.String(), "private-key") {
		t.Fatal("payment error leaked details")
	}
	r = httptest.NewRequest("POST", "/api/v1/sessions/id/payments", strings.NewReader(payload))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Add("Idempotency-Key", "first")
	r.Header.Add("Idempotency-Key", "second")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatal("duplicate idempotency headers accepted")
	}
}

func TestPaymentBodyLimitsAndMediaType(t *testing.T) {
	router := NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), WithPayments(fakePayments{}))
	for _, tt := range []struct {
		body, contentType string
		want              int
	}{
		{`{"method":"cash","pay_all":true}`, "text/plain", 415},
		{`{"method":"` + strings.Repeat("x", 9000) + `","pay_all":true}`, "application/json", 413},
		{`{"method":"cash","pay_all":true} {}`, "application/json", 400},
	} {
		r := httptest.NewRequest("POST", "/api/v1/sessions/id/payments", strings.NewReader(tt.body))
		r.Header.Set("Content-Type", tt.contentType)
		r.Header.Set("Idempotency-Key", "valid-key")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != tt.want {
			t.Fatalf("expected %d, got %d", tt.want, w.Code)
		}
	}
}
