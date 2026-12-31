package http

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"restaurant-management-app/internal/dining/domain"
)

func orderItemResponse(i domain.OrderItem) (map[string]any, error) {
	total, err := domain.CalculateTotals([]domain.OrderItem{i})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"id": i.ID, "session_id": i.SessionID, "menu_item_id": i.MenuItemID,
		"menu_number_snapshot": i.MenuNumberSnapshot, "name_snapshot": i.NameSnapshot,
		"unit_price_cents": i.UnitPriceCents, "currency": i.Currency,
		"ordered_qty": i.OrderedQty, "cancelled_qty": i.CancelledQty, "paid_qty": i.PaidQty,
		"remaining_qty": total.RemainingQty, "ordered_cents": total.OrderedCents, "remaining_cents": total.RemainingCents,
		"note": i.Note, "created_by": i.CreatedBy, "created_at": i.CreatedAt,
	}, nil
}

func writeDiningSession(w http.ResponseWriter, r *http.Request, status int, s domain.Session) {
	items := make([]map[string]any, 0, len(s.Items))
	for _, line := range s.Items {
		item, err := orderItemResponse(line)
		if err != nil {
			diningError(w, r, domain.ErrUnavailable)
			return
		}
		items = append(items, item)
	}
	t := s.Totals
	writeJSON(w, status, map[string]any{
		"id": s.ID, "table": tableResponse(s.Table), "status": s.Status,
		"opened_by": s.OpenedBy, "opened_at": s.OpenedAt, "closed_at": s.ClosedAt, "items": items,
		"can_close": s.Status == "open" && t.RemainingQty == 0,
		"totals": map[string]any{
			"ordered_qty": t.OrderedQty, "cancelled_qty": t.CancelledQty, "paid_qty": t.PaidQty, "remaining_qty": t.RemainingQty,
			"ordered_cents": t.OrderedCents, "cancelled_cents": t.CancelledCents, "paid_cents": t.PaidCents,
			"remaining_cents": t.RemainingCents, "currency": "EUR", "payment_status": t.PaymentStatus,
		},
	})
}

func (h *diningHandler) addItem(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MenuNumber json.RawMessage `json:"menu_number"`
		MenuItemID json.RawMessage `json:"menu_item_id"`
		Size       json.RawMessage `json:"size"`
		Quantity   *int64          `json:"quantity"`
		Note       string          `json:"note"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	number, err1 := optionalJSONField[string](body.MenuNumber)
	id, err2 := optionalJSONField[string](body.MenuItemID)
	size, err3 := optionalJSONField[string](body.Size)
	if err1 != nil || err2 != nil || err3 != nil || body.Quantity == nil {
		diningError(w, r, domain.ErrInvalidInput)
		return
	}
	item, err := h.dining.AddItem(r.Context(), bearer(r), chi.URLParam(r, "id"),
		domain.AddItemInput{MenuNumber: number, MenuItemID: id, Size: size, Quantity: *body.Quantity, Note: body.Note})
	if err != nil {
		diningError(w, r, err)
		return
	}
	response, err := orderItemResponse(item)
	if err != nil {
		diningError(w, r, domain.ErrUnavailable)
		return
	}
	writeJSON(w, http.StatusCreated, response)
}

func (h *diningHandler) cancelItem(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Quantity int64  `json:"quantity"`
		Reason   string `json:"reason"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	result, err := h.dining.CancelItem(r.Context(), bearer(r), chi.URLParam(r, "id"), chi.URLParam(r, "itemId"),
		domain.CancelInput{Quantity: body.Quantity, Reason: body.Reason})
	if err != nil {
		diningError(w, r, err)
		return
	}
	item, err := orderItemResponse(result.Item)
	if err != nil {
		diningError(w, r, domain.ErrUnavailable)
		return
	}
	event := result.Cancellation
	writeJSON(w, http.StatusCreated, map[string]any{"item": item, "cancellation": map[string]any{
		"id": event.ID, "order_item_id": event.OrderItemID, "quantity": event.Quantity,
		"reason": event.Reason, "cancelled_by": event.CancelledBy, "created_at": event.CreatedAt,
	}})
}

func (h *diningHandler) closeSession(w http.ResponseWriter, r *http.Request) {
	var body *struct{}
	if !decodeAuth(w, r, &body) {
		return
	}
	if body == nil {
		diningError(w, r, domain.ErrInvalidInput)
		return
	}
	session, err := h.dining.CloseSession(r.Context(), bearer(r), chi.URLParam(r, "id"))
	if err != nil {
		diningError(w, r, err)
		return
	}
	writeDiningSession(w, r, http.StatusOK, session)
}

func (h *diningHandler) moveSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TableID string `json:"table_id"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	session, err := h.dining.MoveSession(r.Context(), bearer(r), chi.URLParam(r, "id"), body.TableID)
	if err != nil {
		diningError(w, r, err)
		return
	}
	writeDiningSession(w, r, http.StatusOK, session)
}
