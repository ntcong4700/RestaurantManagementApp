package http

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"restaurant-management-app/internal/payments/domain"
)

func (h *paymentHandler) refundGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		r = r.WithContext(ctx)
		if err := h.payments.CheckRefundAccess(ctx, bearer(r)); err != nil {
			paymentError(w, r, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *paymentHandler) createRefund(w http.ResponseWriter, r *http.Request) {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !domain.ValidKey(keys[0]) || r.URL.RawQuery != "" {
		paymentError(w, r, domain.ErrInvalidInput)
		return
	}
	var body struct {
		Reason    string          `json:"reason"`
		RefundAll json.RawMessage `json:"refund_all"`
		Items     json.RawMessage `json:"items"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	all, err1 := optionalJSONField[bool](body.RefundAll)
	items, err2 := optionalJSONField[[]domain.RefundSelection](body.Items)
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
	input := domain.RefundInput{Reason: body.Reason}
	if all != nil {
		input.RefundAll = *all
	} else {
		input.Items = *items
	}
	receipt, err := h.payments.CreateRefund(r.Context(), bearer(r), chi.URLParam(r, "id"), keys[0], input)
	if err != nil {
		paymentError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, receipt)
}

func (h *paymentHandler) listRefunds(w http.ResponseWriter, r *http.Request) {
	filter, err := paymentFilter(r.URL.RawQuery)
	if err != nil {
		paymentError(w, r, err)
		return
	}
	page, err := h.payments.ListRefunds(r.Context(), bearer(r), chi.URLParam(r, "id"), filter)
	if err != nil {
		paymentError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}
