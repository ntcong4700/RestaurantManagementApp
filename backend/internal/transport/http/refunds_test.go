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

type fakeRefundPayments struct{ fakePayments }

func (p fakeRefundPayments) CheckRefundAccess(context.Context, string) error { return p.accessErr }
func (fakeRefundPayments) CreateRefund(context.Context, string, string, string, domain.RefundInput) (domain.RefundReceipt, error) {
	return domain.RefundReceipt{}, errors.New("database password=private-secret")
}
func (fakeRefundPayments) ListRefunds(context.Context, string, string, domain.Filter) (domain.RefundPage, error) {
	return domain.RefundPage{}, errors.New("database password=private-secret")
}

func TestRefundGuardBeforeIDKeyAndBody(t *testing.T) {
	router := NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), WithPayments(fakeRefundPayments{fakePayments{accessErr: auth.ErrForbidden}}))
	for _, method := range []string{"GET", "POST"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, "/api/v1/payments/bad/refunds?bad=1", strings.NewReader("invalid json")))
		if w.Code != 403 {
			t.Fatal("root guard did not run first")
		}
	}
}

func TestRefundErrorsAndStrictBodyHeaders(t *testing.T) {
	var logs bytes.Buffer
	router := NewRouter(nil, slog.New(slog.NewJSONHandler(&logs, nil)), WithPayments(fakeRefundPayments{}))
	valid := `{"reason":"Reason","refund_all":true}`
	for _, tt := range []struct {
		body, contentType string
		keys              []string
		want              int
	}{
		{valid, "application/json", []string{"private-key"}, 500},
		{valid, "application/json", nil, 400},
		{valid, "application/json", []string{"first", "second"}, 400},
		{valid, "text/plain", []string{"valid"}, 415},
		{`{"reason":"` + strings.Repeat("x", 9000) + `","refund_all":true}`, "application/json", []string{"valid"}, 413},
		{valid + ` {}`, "application/json", []string{"valid"}, 400},
	} {
		r := httptest.NewRequest("POST", "/api/v1/payments/id/refunds", strings.NewReader(tt.body))
		r.Header.Set("Authorization", "Bearer private-token")
		r.Header.Set("Content-Type", tt.contentType)
		for _, key := range tt.keys {
			r.Header.Add("Idempotency-Key", key)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != tt.want {
			t.Fatalf("expected %d, got %d: %s", tt.want, w.Code, w.Body)
		}
		if strings.Contains(w.Body.String()+logs.String(), "private-secret") {
			t.Fatal("refund error leaked database details")
		}
	}
	for _, secret := range []string{"private-token", "private-key"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("refund logs leaked secret/key")
		}
	}
}
