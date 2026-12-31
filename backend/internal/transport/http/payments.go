package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/payments/domain"
)

type PaymentUseCases interface {
	CheckAccess(context.Context, string) error
	Create(context.Context, string, string, string, domain.Input) (domain.Receipt, error)
	List(context.Context, string, string, domain.Filter) (domain.Page, error)
	CheckRefundAccess(context.Context, string) error
	CreateRefund(context.Context, string, string, string, domain.RefundInput) (domain.RefundReceipt, error)
	ListRefunds(context.Context, string, string, domain.Filter) (domain.RefundPage, error)
}

func WithPayments(payments PaymentUseCases) Option {
	h := &paymentHandler{payments: payments}
	return func(r *chi.Mux) {
		r.With(h.guard).Post("/api/v1/sessions/{id}/payments", h.create)
		r.With(h.guard).Get("/api/v1/sessions/{id}/payments", h.list)
		r.With(h.refundGuard).Post("/api/v1/payments/{id}/refunds", h.createRefund)
		r.With(h.refundGuard).Get("/api/v1/payments/{id}/refunds", h.listRefunds)
	}
}

type paymentHandler struct{ payments PaymentUseCases }

func (h *paymentHandler) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		r = r.WithContext(ctx)
		if err := h.payments.CheckAccess(ctx, bearer(r)); err != nil {
			paymentError(w, r, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func paymentError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrUnauthorized):
		authError(w, r, auth.ErrUnauthorized)
	case errors.Is(err, auth.ErrForbidden):
		writeError(w, r, http.StatusForbidden, "forbidden", "Operation not permitted")
	case errors.Is(err, auth.ErrPasswordChangeRequired):
		writeError(w, r, http.StatusForbidden, "password_change_required", "Password change required")
	case errors.Is(err, domain.ErrInvalidInput):
		writeError(w, r, http.StatusBadRequest, "bad_request", "Invalid payment input")
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "Payment resource not found")
	case errors.Is(err, domain.ErrIdempotencyConflict):
		writeError(w, r, http.StatusConflict, "idempotency_conflict", "Idempotency key already used with a different payload")
	case errors.Is(err, domain.ErrConflict):
		writeError(w, r, http.StatusConflict, "conflict", "Operation conflicts with current payment state")
	default:
		writeError(w, r, http.StatusInternalServerError, "internal_error", "Internal server error")
	}
}

func (h *paymentHandler) create(w http.ResponseWriter, r *http.Request) {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !domain.ValidKey(keys[0]) || r.URL.RawQuery != "" {
		paymentError(w, r, domain.ErrInvalidInput)
		return
	}
	var body struct {
		Method string          `json:"method"`
		PayAll json.RawMessage `json:"pay_all"`
		Items  json.RawMessage `json:"items"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	all, err1 := optionalJSONField[bool](body.PayAll)
	items, err2 := optionalJSONField[[]domain.Selection](body.Items)
	if items != nil {
		decoder := json.NewDecoder(bytes.NewReader(body.Items))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(items); err != nil {
			err2 = err
		}
	}
	if err1 != nil || err2 != nil || (all == nil) == (items == nil) || (all != nil && !*all) {
		paymentError(w, r, domain.ErrInvalidInput)
		return
	}
	input := domain.Input{Method: body.Method}
	if all != nil {
		input.PayAll = *all
	} else {
		input.Items = *items
	}
	receipt, err := h.payments.Create(r.Context(), bearer(r), chi.URLParam(r, "id"), keys[0], input)
	if err != nil {
		paymentError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, receipt)
}

func paymentFilter(raw string) (domain.Filter, error) {
	filter := domain.Filter{Limit: 20}
	query, err := url.ParseQuery(raw)
	if err != nil {
		return filter, domain.ErrInvalidInput
	}
	for key, values := range query {
		if len(values) != 1 || values[0] == "" {
			return filter, domain.ErrInvalidInput
		}
		switch key {
		case "limit", "offset":
			value, err := strconv.Atoi(values[0])
			if err != nil {
				return filter, domain.ErrInvalidInput
			}
			if key == "limit" {
				filter.Limit = value
			} else {
				filter.Offset = value
			}
		default:
			return filter, domain.ErrInvalidInput
		}
	}
	if !filter.Valid() {
		return filter, domain.ErrInvalidInput
	}
	return filter, nil
}

func (h *paymentHandler) list(w http.ResponseWriter, r *http.Request) {
	filter, err := paymentFilter(r.URL.RawQuery)
	if err != nil {
		paymentError(w, r, err)
		return
	}
	page, err := h.payments.List(r.Context(), bearer(r), chi.URLParam(r, "id"), filter)
	if err != nil {
		paymentError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}
