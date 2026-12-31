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
	"restaurant-management-app/internal/menu/domain"
)

type MenuUseCases interface {
	CheckAccess(context.Context, string, bool) error
	CreateCategory(context.Context, string, string) (domain.Category, error)
	UpdateCategory(context.Context, string, string, domain.CategoryPatch) (domain.Category, error)
	DeleteCategory(context.Context, string, string, int) error
	ListCategories(context.Context, string, domain.Filter) (domain.CategoryPage, error)
	CreateItem(context.Context, string, domain.NewItem) (domain.Item, error)
	UpdateItem(context.Context, string, string, domain.ItemPatch) (domain.Item, error)
	DeleteItem(context.Context, string, string) error
	ListItems(context.Context, string, domain.Filter) (domain.ItemPage, error)
	Import(context.Context, string, []domain.ImportCategory) (domain.ImportResult, error)
}

func WithMenu(menu MenuUseCases) Option {
	h := &menuHandler{menu: menu}
	return func(r *chi.Mux) {
		r.With(h.guard(false)).Get("/api/v1/menu/categories", h.categories)
		r.With(h.guard(false)).Get("/api/v1/menu/items", h.items)
		r.With(h.guard(true)).Post("/api/v1/menu/categories", h.createCategory)
		r.With(h.guard(true)).Patch("/api/v1/menu/categories/{id}", h.updateCategory)
		r.With(h.guard(true)).Delete("/api/v1/menu/categories/{id}", h.deleteCategory)
		r.With(h.guard(true)).Post("/api/v1/menu/items", h.createItem)
		r.With(h.guard(true)).Patch("/api/v1/menu/items/{id}", h.updateItem)
		r.With(h.guard(true)).Delete("/api/v1/menu/items/{id}", h.deleteItem)
		r.With(h.guard(true)).Post("/api/v1/menu/import", h.importMenu)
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
		writeError(w, r, http.StatusConflict, "conflict", "Menu number already reserved, category inactive or its items changed")
	default:
		writeError(w, r, http.StatusInternalServerError, "internal_error", "Internal server error")
	}
}

func categoryResponse(c domain.Category) map[string]any {
	return map[string]any{"id": c.ID, "name": c.Name, "active": c.Active, "position": c.Position, "created_at": c.CreatedAt}
}

func menuItemResponse(i domain.Item) map[string]any {
	return map[string]any{
		"id": i.ID, "menu_number": i.MenuNumber, "name": i.Name, "price_cents": i.PriceCents,
		"sizes": i.Sizes, "currency": i.Currency, "active": i.Active, "category": categoryResponse(i.Category), "created_at": i.CreatedAt,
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

func (h *menuHandler) updateCategory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     json.RawMessage `json:"name"`
		Active   json.RawMessage `json:"active"`
		Position json.RawMessage `json:"position"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	name, err1 := optionalJSONField[string](body.Name)
	active, err2 := optionalJSONField[bool](body.Active)
	position, err3 := optionalJSONField[int](body.Position)
	if err1 != nil || err2 != nil || err3 != nil {
		menuError(w, r, domain.ErrInvalidInput)
		return
	}
	category, err := h.menu.UpdateCategory(r.Context(), bearer(r), chi.URLParam(r, "id"), domain.CategoryPatch{Name: name, Active: active, Position: position})
	if err != nil {
		menuError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, categoryResponse(category))
}

type itemContent struct {
	MenuNumber string      `json:"menu_number"`
	Name       string      `json:"name"`
	PriceCents *int64      `json:"price_cents"`
	Sizes      []sizeInput `json:"sizes"`
}

type sizeInput struct {
	Name       string `json:"name"`
	PriceCents *int64 `json:"price_cents"`
}

func menuSizes(input []sizeInput) ([]domain.Size, error) {
	sizes := make([]domain.Size, 0, len(input))
	for _, size := range input {
		if size.PriceCents == nil {
			return nil, domain.ErrInvalidInput
		}
		sizes = append(sizes, domain.Size{Name: size.Name, PriceCents: *size.PriceCents})
	}
	return sizes, nil
}

// newItem requires either one price or sizes, never both.
func (c itemContent) newItem() (domain.NewItem, error) {
	item := domain.NewItem{MenuNumber: c.MenuNumber, Name: c.Name}
	if (c.PriceCents == nil) == (len(c.Sizes) == 0) {
		return item, domain.ErrInvalidInput
	}
	if c.PriceCents != nil {
		item.PriceCents = *c.PriceCents
	}
	var err error
	item.Sizes, err = menuSizes(c.Sizes)
	return item, err
}

func (h *menuHandler) importMenu(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Categories []struct {
			Name  string        `json:"name"`
			Items []itemContent `json:"items"`
		} `json:"categories"`
	}
	if !decodeJSON(w, r, &body, 1024) {
		return
	}
	categories := make([]domain.ImportCategory, 0, len(body.Categories))
	for _, group := range body.Categories {
		category := domain.ImportCategory{Name: group.Name}
		for _, content := range group.Items {
			item, err := content.newItem()
			if err != nil {
				menuError(w, r, err)
				return
			}
			category.Items = append(category.Items, item)
		}
		categories = append(categories, category)
	}
	result, err := h.menu.Import(r.Context(), bearer(r), categories)
	if err != nil {
		menuError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"categories_created": result.CategoriesCreated,
		"created": result.Created, "updated": result.Updated, "unchanged": result.Unchanged})
}

func (h *menuHandler) createItem(w http.ResponseWriter, r *http.Request) {
	var body struct {
		itemContent
		CategoryID string `json:"category_id"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	input, err := body.newItem()
	if err != nil {
		menuError(w, r, err)
		return
	}
	input.CategoryID = body.CategoryID
	item, err := h.menu.CreateItem(r.Context(), bearer(r), input)
	if err != nil {
		menuError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, menuItemResponse(item))
}

// deleteCategory takes ?items=N, the number of items deleted with it; default 0.
func (h *menuHandler) deleteCategory(w http.ResponseWriter, r *http.Request) {
	items := 0
	if r.URL.RawQuery != "" {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err == nil && (len(query) != 1 || len(query["items"]) != 1) {
			err = domain.ErrInvalidInput
		}
		if err == nil {
			items, err = strconv.Atoi(query.Get("items"))
		}
		if err != nil || items < 0 {
			menuError(w, r, domain.ErrInvalidInput)
			return
		}
	}
	if err := h.menu.DeleteCategory(r.Context(), bearer(r), chi.URLParam(r, "id"), items); err != nil {
		menuError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *menuHandler) deleteItem(w http.ResponseWriter, r *http.Request) {
	if err := h.menu.DeleteItem(r.Context(), bearer(r), chi.URLParam(r, "id")); err != nil {
		menuError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *menuHandler) updateItem(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name       json.RawMessage `json:"name"`
		PriceCents json.RawMessage `json:"price_cents"`
		Sizes      json.RawMessage `json:"sizes"`
		CategoryID json.RawMessage `json:"category_id"`
		Active     json.RawMessage `json:"active"`
	}
	if !decodeAuth(w, r, &body) {
		return
	}
	name, err1 := optionalJSONField[string](body.Name)
	price, err2 := optionalJSONField[int64](body.PriceCents)
	category, err3 := optionalJSONField[string](body.CategoryID)
	active, err4 := optionalJSONField[bool](body.Active)
	sizeInputs, err5 := optionalJSONField[[]sizeInput](body.Sizes)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil || err5 != nil {
		menuError(w, r, domain.ErrInvalidInput)
		return
	}
	var sizes *[]domain.Size
	if sizeInputs != nil {
		list, err := menuSizes(*sizeInputs)
		if err != nil {
			menuError(w, r, err)
			return
		}
		sizes = &list
	}
	item, err := h.menu.UpdateItem(r.Context(), bearer(r), chi.URLParam(r, "id"),
		domain.ItemPatch{Name: name, PriceCents: price, Sizes: sizes, CategoryID: category, Active: active})
	if err != nil {
		menuError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, menuItemResponse(item))
}
