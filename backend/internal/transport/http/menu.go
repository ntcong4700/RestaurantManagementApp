package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/menu/domain"
)

type MenuUseCases interface {
	CheckAccess(context.Context, string, bool) error
	CreateCategory(context.Context, string, string) (domain.Category, error)
	UpdateCategory(context.Context, string, string, domain.CategoryPatch) (domain.Category, error)
	ListCategories(context.Context, string, domain.Filter) (domain.CategoryPage, error)
	CreateItem(context.Context, string, domain.NewItem) (domain.Item, error)
	UpdateItem(context.Context, string, string, domain.ItemPatch) (domain.Item, error)
	ListItems(context.Context, string, domain.Filter) (domain.ItemPage, error)
}

func WithMenu(menu MenuUseCases) Option {
	h := &menuHandler{menu: menu}
	return func(r *chi.Mux) {
		r.With(h.guard(false)).Get("/api/v1/menu/categories", h.categories)
		r.With(h.guard(false)).Get("/api/v1/menu/items", h.items)
		r.With(h.guard(true)).Post("/api/v1/menu/categories", h.createCategory)
		r.With(h.guard(true)).Patch("/api/v1/menu/categories/{id}", h.updateCategory)
		r.With(h.guard(true)).Post("/api/v1/menu/items", h.createItem)
		r.With(h.guard(true)).Patch("/api/v1/menu/items/{id}", h.updateItem)
	}
}

type menuHandler struct{ menu MenuUseCases }

func (h *menuHandler) guard(rootOnly bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()
			r = r.WithContext(ctx)
			if err := h.menu.CheckAccess(ctx, bearer(r), rootOnly); err != nil {
				menuError(w, r, err)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func menuError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrUnauthorized):
		authError(w, r, auth.ErrUnauthorized)
	case errors.Is(err, auth.ErrForbidden):
		writeError(w, r, http.StatusForbidden, "forbidden", "Insufficient permission for this menu operation")
	case errors.Is(err, auth.ErrPasswordChangeRequired):
		writeError(w, r, http.StatusForbidden, "password_change_required", "Change password before using the menu")
	case errors.Is(err, domain.ErrInvalidInput):
		writeError(w, r, http.StatusBadRequest, "bad_request", "Invalid menu input")
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "Menu resource not found")
	case errors.Is(err, domain.ErrConflict):
		writeError(w, r, http.StatusConflict, "conflict", "Menu number already reserved or category inactive")
	default:
		writeError(w, r, http.StatusInternalServerError, "internal_error", "Internal server error")
	}
}

func categoryResponse(c domain.Category) map[string]any {
	return map[string]any{"id": c.ID, "name": c.Name, "active": c.Active, "created_at": c.CreatedAt}
}

func menuItemResponse(i domain.Item) map[string]any {
	return map[string]any{
		"id": i.ID, "menu_number": i.MenuNumber, "name": i.Name, "price_cents": i.PriceCents,
		"currency": i.Currency, "active": i.Active, "category": categoryResponse(i.Category), "created_at": i.CreatedAt,
	}
}

func menuFilter(raw string, categories bool) (domain.Filter, error) {
	filter := domain.Filter{Limit: 20, Active: "true"}
	query, err := url.ParseQuery(raw)
	if err != nil {
		return filter, domain.ErrInvalidInput
	}
	_, hasQuery := query["q"]
	_, hasNumber := query["number"]
	if hasQuery && hasNumber {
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
		case "q":
			filter.Query = values[0]
		case "number":
			filter.Number = values[0]
		case "category_id":
			filter.CategoryID = values[0]
		default:
			return filter, domain.ErrInvalidInput
		}
		if err != nil || (categories && (key == "q" || key == "number" || key == "category_id")) {
			return filter, domain.ErrInvalidInput
		}
	}
	// Normalize/validate in the use case, after enforcing root-only admin views.
	return filter, nil
}

func (h *menuHandler) categories(w http.ResponseWriter, r *http.Request) {
	filter, err := menuFilter(r.URL.RawQuery, true)
	if err != nil {
		menuError(w, r, err)
		return
	}
	page, err := h.menu.ListCategories(r.Context(), bearer(r), filter)
	if err != nil {
		menuError(w, r, err)
		return
	}
	items := make([]map[string]any, 0, len(page.Items))
	for _, category := range page.Items {
		items = append(items, categoryResponse(category))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": page.Total, "limit": page.Limit, "offset": page.Offset})
}

func (h *menuHandler) items(w http.ResponseWriter, r *http.Request) {
	filter, err := menuFilter(r.URL.RawQuery, false)
	if err != nil {
		menuError(w, r, err)
		return
	}
	page, err := h.menu.ListItems(r.Context(), bearer(r), filter)
	if err != nil {
		menuError(w, r, err)
		return
	}
	items := make([]map[string]any, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, menuItemResponse(item))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": page.Total, "limit": page.Limit, "offset": page.Offset})
}

func (h *menuHandler) createCategory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	category, err := h.menu.CreateCategory(r.Context(), bearer(r), body.Name)
	if err != nil {
		menuError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, categoryResponse(category))
}

func optionalMenuField[T any](raw json.RawMessage) (*T, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if strings.TrimSpace(string(raw)) == "null" {
		return nil, domain.ErrInvalidInput
	}
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, domain.ErrInvalidInput
	}
	return &value, nil
}

func (h *menuHandler) updateCategory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name   json.RawMessage `json:"name"`
		Active json.RawMessage `json:"active"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	name, err1 := optionalMenuField[string](body.Name)
	active, err2 := optionalMenuField[bool](body.Active)
	if err1 != nil || err2 != nil {
		menuError(w, r, domain.ErrInvalidInput)
		return
	}
	category, err := h.menu.UpdateCategory(r.Context(), bearer(r), chi.URLParam(r, "id"), domain.CategoryPatch{Name: name, Active: active})
	if err != nil {
		menuError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, categoryResponse(category))
}

func (h *menuHandler) createItem(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MenuNumber string `json:"menu_number"`
		Name       string `json:"name"`
		CategoryID string `json:"category_id"`
		PriceCents *int64 `json:"price_cents"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	if body.PriceCents == nil {
		menuError(w, r, domain.ErrInvalidInput)
		return
	}
	item, err := h.menu.CreateItem(r.Context(), bearer(r), domain.NewItem{
		MenuNumber: body.MenuNumber, Name: body.Name, CategoryID: body.CategoryID, PriceCents: *body.PriceCents,
	})
	if err != nil {
		menuError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, menuItemResponse(item))
}

func (h *menuHandler) updateItem(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name       json.RawMessage `json:"name"`
		PriceCents json.RawMessage `json:"price_cents"`
		CategoryID json.RawMessage `json:"category_id"`
		Active     json.RawMessage `json:"active"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	name, err1 := optionalMenuField[string](body.Name)
	price, err2 := optionalMenuField[int64](body.PriceCents)
	category, err3 := optionalMenuField[string](body.CategoryID)
	active, err4 := optionalMenuField[bool](body.Active)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
		menuError(w, r, domain.ErrInvalidInput)
		return
	}
	item, err := h.menu.UpdateItem(r.Context(), bearer(r), chi.URLParam(r, "id"),
		domain.ItemPatch{Name: name, PriceCents: price, CategoryID: category, Active: active})
	if err != nil {
		menuError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, menuItemResponse(item))
}
