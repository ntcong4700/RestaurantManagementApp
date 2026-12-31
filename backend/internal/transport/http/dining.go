package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/dining/domain"
)

type DiningUseCases interface {
	CheckAccess(context.Context, string, bool) error
	CreateTable(context.Context, string, string) (domain.Table, error)
	UpdateTable(context.Context, string, string, domain.TablePatch) (domain.Table, error)
	ListTables(context.Context, string, domain.Filter) (domain.TablePage, error)
	OpenSession(context.Context, string, string) (domain.Session, error)
	GetSession(context.Context, string, string) (domain.Session, error)
	AddItem(context.Context, string, string, domain.AddItemInput) (domain.OrderItem, error)
	CancelItem(context.Context, string, string, string, domain.CancelInput) (domain.CancellationResult, error)
	MoveSession(context.Context, string, string, string) (domain.Session, error)
	CloseSession(context.Context, string, string) (domain.Session, error)
}

func WithDining(dining DiningUseCases) Option {
	h := &diningHandler{dining: dining}
	return func(r *chi.Mux) {
		r.With(h.guard(false)).Get("/api/v1/tables", h.tables)
		r.With(h.guard(true)).Post("/api/v1/tables", h.createTable)
		r.With(h.guard(true)).Patch("/api/v1/tables/{id}", h.updateTable)
		r.With(h.guard(false)).Post("/api/v1/tables/{id}/sessions", h.openSession)
		r.With(h.guard(false)).Get("/api/v1/sessions/{id}", h.getSession)
		r.With(h.guard(false)).Post("/api/v1/sessions/{id}/items", h.addItem)
		r.With(h.guard(true)).Post("/api/v1/sessions/{id}/items/{itemId}/cancellations", h.cancelItem)
		r.With(h.guard(false)).Post("/api/v1/sessions/{id}/move", h.moveSession)
		r.With(h.guard(false)).Post("/api/v1/sessions/{id}/close", h.closeSession)
	}
}

type diningHandler struct{ dining DiningUseCases }

func (h *diningHandler) guard(rootOnly bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()
			r = r.WithContext(ctx)
			if err := h.dining.CheckAccess(ctx, bearer(r), rootOnly); err != nil {
				diningError(w, r, err)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func diningError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrUnauthorized):
		authError(w, r, auth.ErrUnauthorized)
	case errors.Is(err, auth.ErrForbidden):
		writeError(w, r, http.StatusForbidden, "forbidden", "Insufficient permission for this dining operation")
	case errors.Is(err, auth.ErrPasswordChangeRequired):
		writeError(w, r, http.StatusForbidden, "password_change_required", "Change password before using dining operations")
	case errors.Is(err, domain.ErrInvalidInput):
		writeError(w, r, http.StatusBadRequest, "bad_request", "Invalid dining input")
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "Dining resource not found")
	case errors.Is(err, domain.ErrConflict):
		writeError(w, r, http.StatusConflict, "conflict", "Operation conflicts with current dining state")
	default:
		writeError(w, r, http.StatusInternalServerError, "internal_error", "Internal server error")
	}
}

func tableResponse(t domain.Table) map[string]any {
	return map[string]any{
		"id": t.ID, "number": t.Number, "active": t.Active, "status": t.Status,
		"current_session_id": t.CurrentSessionID, "created_at": t.CreatedAt,
	}
}

func diningFilter(raw string) (domain.Filter, error) {
	filter := domain.Filter{Limit: 20, Active: "true"}
	query, err := url.ParseQuery(raw)
	if err != nil {
		return filter, domain.ErrInvalidInput
	}
	for key, values := range query {
		if len(values) != 1 || values[0] == "" {
			return filter, domain.ErrInvalidInput
		}
		switch key {
		case "limit":
			filter.Limit, err = strconv.Atoi(values[0])
		case "offset":
			filter.Offset, err = strconv.Atoi(values[0])
		case "active":
			filter.Active = values[0]
		case "status":
			filter.Status = values[0]
		default:
			return filter, domain.ErrInvalidInput
		}
		if err != nil {
			return filter, domain.ErrInvalidInput
		}
	}
	return filter, nil
}

func (h *diningHandler) tables(w http.ResponseWriter, r *http.Request) {
	filter, err := diningFilter(r.URL.RawQuery)
	if err != nil {
		diningError(w, r, err)
		return
	}
	page, err := h.dining.ListTables(r.Context(), bearer(r), filter)
	if err != nil {
		diningError(w, r, err)
		return
	}
	items := make([]map[string]any, 0, len(page.Items))
	for _, table := range page.Items {
		items = append(items, tableResponse(table))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": page.Total, "limit": page.Limit, "offset": page.Offset})
}

func (h *diningHandler) createTable(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Number string `json:"number"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	table, err := h.dining.CreateTable(r.Context(), bearer(r), body.Number)
	if err != nil {
		diningError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, tableResponse(table))
}

func (h *diningHandler) updateTable(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Number json.RawMessage `json:"number"`
		Active json.RawMessage `json:"active"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	number, err1 := optionalJSONField[string](body.Number)
	active, err2 := optionalJSONField[bool](body.Active)
	if err1 != nil || err2 != nil {
		diningError(w, r, domain.ErrInvalidInput)
		return
	}
	table, err := h.dining.UpdateTable(r.Context(), bearer(r), chi.URLParam(r, "id"), domain.TablePatch{Number: number, Active: active})
	if err != nil {
		diningError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, tableResponse(table))
}

func (h *diningHandler) openSession(w http.ResponseWriter, r *http.Request) {
	var body *struct{}
	if !decodeAuth(w, r, &body) {
		return
	}
	if body == nil {
		diningError(w, r, domain.ErrInvalidInput)
		return
	}
	session, err := h.dining.OpenSession(r.Context(), bearer(r), chi.URLParam(r, "id"))
	if err != nil {
		diningError(w, r, err)
		return
	}
	writeDiningSession(w, r, http.StatusCreated, session)
}

func (h *diningHandler) getSession(w http.ResponseWriter, r *http.Request) {
	session, err := h.dining.GetSession(r.Context(), bearer(r), chi.URLParam(r, "id"))
	if err != nil {
		diningError(w, r, err)
		return
	}
	writeDiningSession(w, r, http.StatusOK, session)
}
