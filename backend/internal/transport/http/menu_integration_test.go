package http

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"restaurant-management-app/internal/auth/adapters/token"
	auth "restaurant-management-app/internal/auth/domain"
	menupostgres "restaurant-management-app/internal/menu/adapters/postgres"
	menuapp "restaurant-management-app/internal/menu/application"
	"restaurant-management-app/internal/menu/domain"
)

func setupMenu(t *testing.T) (*fixture, *menuapp.Service, auth.Grant, auth.Grant) {
	t.Helper()
	f := setupAuth(t)
	ctx := context.Background()
	// Fixture only: seed a staff member who already completed password change.
	if _, err := f.pool.Exec(ctx, "UPDATE users SET must_change_password=false WHERE username='employee'"); err != nil {
		t.Fatal(err)
	}
	service := menuapp.NewService(f.service, token.Opaque{}, menupostgres.NewStore(f.pool), func() time.Time { return f.now })
	f.handler = NewRouter(nil, slog.New(slog.NewJSONHandler(&f.logs, nil)), WithMenu(service))
	root, err := f.service.Login(ctx, "owner", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	staff, err := f.service.Login(ctx, "employee", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	return f, service, root, staff
}

type categoryDTO struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

type itemDTO struct {
	ID         string      `json:"id"`
	MenuNumber string      `json:"menu_number"`
	Name       string      `json:"name"`
	PriceCents int64       `json:"price_cents"`
	Currency   string      `json:"currency"`
	Active     bool        `json:"active"`
	Category   categoryDTO `json:"category"`
}

type itemPageDTO struct {
	Items []itemDTO `json:"items"`
	Total int       `json:"total"`
}

type categoryPageDTO struct {
	Items []categoryDTO `json:"items"`
	Total int           `json:"total"`
}

func decodeMenu[T any](t *testing.T, res *httptest.ResponseRecorder, status int) T {
	t.Helper()
	if res.Code != status {
		t.Fatalf("status=%d want %d: %s", res.Code, status, res.Body)
	}
	var result T
	if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestMenuLifecycleAndPermanentNumbers(t *testing.T) {
	f, _, root, staff := setupMenu(t)
	cat := decodeMenu[categoryDTO](t, staffRequest(t, f.handler, "POST", "/menu/categories", root.AccessToken, map[string]string{"name": "  Soups  "}), 201)
	if cat.Name != "Soups" || !cat.Active {
		t.Fatal("category normalization/initial state incorrect")
	}
	create := func(number string) *httptest.ResponseRecorder {
		return staffRequest(t, f.handler, "POST", "/menu/items", root.AccessToken,
			map[string]any{"menu_number": number, "name": "Phở bò", "category_id": cat.ID, "price_cents": 1250})
	}
	first := decodeMenu[itemDTO](t, create("ab01"), 201)
	second := decodeMenu[itemDTO](t, create("01"), 201)
	if first.MenuNumber != "AB01" || first.Currency != "EUR" || first.PriceCents != 1250 || first.Category.ID != cat.ID || first.ID == second.ID {
		t.Fatal("item normalization, cents or duplicate-name behavior incorrect")
	}
	updated := decodeMenu[itemDTO](t, staffRequest(t, f.handler, "PATCH", "/menu/items/"+first.ID, root.AccessToken,
		map[string]any{"name": "New soup", "price_cents": 0, "active": false}), 200)
	if updated.MenuNumber != "AB01" || updated.PriceCents != 0 || updated.Active {
		t.Fatal("item patch must preserve number and accept zero cents")
	}
	if res := create("AB01"); res.Code != 409 {
		t.Fatal("inactive item number was reused")
	}
	active := decodeMenu[itemPageDTO](t, staffRequest(t, f.handler, "GET", "/menu/items?number=ab01", staff.AccessToken, nil), 200)
	if active.Total != 0 || len(active.Items) != 0 {
		t.Fatal("staff saw inactive item")
	}
	admin := decodeMenu[itemPageDTO](t, staffRequest(t, f.handler, "GET", "/menu/items?number=ab01&active=false", root.AccessToken, nil), 200)
	if admin.Total != 1 || admin.Items[0].ID != first.ID {
		t.Fatal("root could not inspect inactive item")
	}
	decodeMenu[categoryDTO](t, staffRequest(t, f.handler, "PATCH", "/menu/categories/"+cat.ID, root.AccessToken, map[string]bool{"active": false}), 200)
	hidden := decodeMenu[itemPageDTO](t, staffRequest(t, f.handler, "GET", "/menu/items?number=01", staff.AccessToken, nil), 200)
	if hidden.Total != 0 {
		t.Fatal("inactive category did not hide active children")
	}
	all := decodeMenu[itemPageDTO](t, staffRequest(t, f.handler, "GET", "/menu/items?active=all", root.AccessToken, nil), 200)
	if all.Total != 2 || !all.Items[0].Active || all.Items[0].Category.Active {
		t.Fatal("category deactivation must preserve child active flags")
	}
	if res := create("NEW"); res.Code != 409 {
		t.Fatal("created active item in inactive category")
	}
	if res := staffRequest(t, f.handler, "PATCH", "/menu/items/"+first.ID, root.AccessToken, map[string]bool{"active": true}); res.Code != 409 {
		t.Fatal("enabled item in inactive category")
	}
	decodeMenu[categoryDTO](t, staffRequest(t, f.handler, "PATCH", "/menu/categories/"+cat.ID, root.AccessToken, map[string]bool{"active": true}), 200)
	back := decodeMenu[itemPageDTO](t, staffRequest(t, f.handler, "GET", "/menu/items?number=01", staff.AccessToken, nil), 200)
	if back.Total != 1 || back.Items[0].ID != second.ID {
		t.Fatal("category enable did not restore still-active children")
	}
}

func TestMenuSearchPriorityUnicodeLiteralAndPagination(t *testing.T) {
	f, service, root, staff := setupMenu(t)
	ctx := context.Background()
	cat, err := service.CreateCategory(ctx, root.AccessToken, "Food")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ number, name string }{
		{"01", "Special 12"}, {"12", "Phở bò"}, {"1", "Other 12"}, {"a2", "100% spice_under"}, {"99", "Phở bò"},
	} {
		if _, err := service.CreateItem(ctx, root.AccessToken, domain.NewItem{MenuNumber: row.number, Name: row.name, CategoryID: cat.ID, PriceCents: 1599}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		query string
		want  []string
	}{
		{"q=12", []string{"12", "01", "1"}},
		{"number=01", []string{"01"}}, {"number=1", []string{"1"}}, {"number=a2", []string{"A2"}},
		{"q=" + url.QueryEscape("PHỞ"), []string{"12", "99"}},
		{"q=pho", []string{}}, {"q=%25", []string{"A2"}}, {"q=_", []string{"A2"}},
		{"q=" + url.QueryEscape("' OR 1=1 --"), []string{}},
		{"category_id=" + uuid.NewString(), []string{}},
	} {
		page := decodeMenu[itemPageDTO](t, staffRequest(t, f.handler, "GET", "/menu/items?"+tt.query, staff.AccessToken, nil), 200)
		numbers := make([]string, 0, len(page.Items))
		for _, item := range page.Items {
			numbers = append(numbers, item.MenuNumber)
		}
		if !reflect.DeepEqual(numbers, tt.want) || page.Total != len(tt.want) {
			t.Fatalf("query %s: got %v total=%d want %v", tt.query, numbers, page.Total, tt.want)
		}
	}
	first := staffRequest(t, f.handler, "GET", "/menu/items?limit=1&offset=0", staff.AccessToken, nil)
	again := staffRequest(t, f.handler, "GET", "/menu/items?limit=1&offset=0", staff.AccessToken, nil)
	if first.Code != 200 || first.Body.String() != again.Body.String() {
		t.Fatal("item pagination is not stable")
	}
	far := decodeMenu[itemPageDTO](t, staffRequest(t, f.handler, "GET", "/menu/items?offset=10000", staff.AccessToken, nil), 200)
	if far.Total != 5 || far.Items == nil || len(far.Items) != 0 {
		t.Fatal("empty far page lost total or returned null items")
	}
	for _, raw := range []string{"q=12&number=12", "q=&number=12", "q=", "number=", "limit=0", "limit=101",
		"offset=-1", "offset=10001", "active=no", "active=", "unknown=x", "q=a&q=b", "category_id=bad",
		"q=" + strings.Repeat("x", 101), "number=" + strings.Repeat("1", 13)} {
		if res := staffRequest(t, f.handler, "GET", "/menu/items?"+raw, staff.AccessToken, nil); res.Code != 400 {
			t.Fatalf("invalid query accepted: %s => %d", raw, res.Code)
		}
	}
}

func TestMenuRBACAndLiveActorRevalidation(t *testing.T) {
	f, _, root, staff := setupMenu(t)
	ctx := context.Background()
	for _, route := range []struct{ method, path string }{
		{"POST", "/menu/categories"}, {"PATCH", "/menu/categories/not-an-id"},
		{"POST", "/menu/items"}, {"PATCH", "/menu/items/not-an-id"},
	} {
		for _, pair := range []struct {
			access string
			want   int
		}{{"", 401}, {staff.AccessToken, 403}} {
			res := staffRequest(t, f.handler, route.method, route.path, pair.access, map[string]string{"unexpected": "field"})
			if res.Code != pair.want {
				t.Fatalf("guard must deny before parsing: %s %s => %d", route.method, route.path, res.Code)
			}
		}
	}
	for _, path := range []string{"/menu/items?active=false", "/menu/items?active=all", "/menu/categories?active=false", "/menu/categories?active=all"} {
		if res := staffRequest(t, f.handler, "GET", path, staff.AccessToken, nil); res.Code != 403 {
			t.Fatal("staff accessed administrative inactive view")
		}
	}
	principal, err := f.service.Authenticate(ctx, staff.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	digest, _ := (token.Opaque{}).Digest(staff.AccessToken, "a")
	actor := auth.Actor{UserID: staff.User.ID, SessionID: principal.SessionID, AccessHash: digest}
	store := menupostgres.NewStore(f.pool)
	if _, err := store.ListItems(ctx, actor, domain.Filter{Limit: 20, Active: "all"}, f.now); !errors.Is(err, auth.ErrForbidden) {
		t.Fatal("direct store call bypassed root-only view")
	}
	if _, err := f.pool.Exec(ctx, "UPDATE users SET must_change_password=true WHERE id=$1", staff.User.ID); err != nil {
		t.Fatal(err)
	}
	if res := staffRequest(t, f.handler, "GET", "/menu/items", staff.AccessToken, nil); res.Code != 403 || !strings.Contains(res.Body.String(), "password_change_required") {
		t.Fatal("forced-password-change staff used business menu")
	}
	if _, err := store.ListItems(ctx, actor, domain.Filter{Limit: 20, Active: "true"}, f.now); !errors.Is(err, auth.ErrPasswordChangeRequired) {
		t.Fatal("store did not revalidate forced password change")
	}
	principal, err = f.service.Authenticate(ctx, root.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	digest, _ = (token.Opaque{}).Digest(root.AccessToken, "a")
	rootActor := auth.Actor{UserID: root.User.ID, SessionID: principal.SessionID, AccessHash: digest}
	if err := f.service.Logout(ctx, root.AccessToken); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateCategory(ctx, rootActor, "Must not exist", f.now); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("store trusted a revoked root session")
	}
}

func TestMenuValidationAndDatabaseInvariants(t *testing.T) {
	f, service, root, _ := setupMenu(t)
	ctx := context.Background()
	cat, err := service.CreateCategory(ctx, root.AccessToken, "Food")
	if err != nil {
		t.Fatal(err)
	}
	item, err := service.CreateItem(ctx, root.AccessToken, domain.NewItem{MenuNumber: "A1", Name: "Item", CategoryID: cat.ID, PriceCents: math.MaxInt64})
	if err != nil {
		t.Fatal(err)
	}
	page := decodeMenu[itemPageDTO](t, staffRequest(t, f.handler, "GET", "/menu/items?number=a1", root.AccessToken, nil), 200)
	if page.Items[0].PriceCents != math.MaxInt64 {
		t.Fatal("BIGINT cents lost precision")
	}
	for _, body := range []map[string]any{
		{"menu_number": "B1", "name": "Item", "category_id": cat.ID},
		{"menu_number": "B1", "name": "Item", "category_id": cat.ID, "price_cents": nil},
		{"menu_number": "B1", "name": "Item", "category_id": cat.ID, "price_cents": -1},
		{"menu_number": "B1", "name": "Item", "category_id": cat.ID, "price_cents": json.RawMessage("1.0")},
		{"menu_number": "B1", "name": "Item", "category_id": cat.ID, "price_cents": json.RawMessage("9223372036854775808")},
		{"menu_number": "B1", "name": "Item", "category_id": cat.ID, "price_cents": 10, "currency": "USD"},
		{"menu_number": "bad-1", "name": "Item", "category_id": cat.ID, "price_cents": 10},
	} {
		if res := staffRequest(t, f.handler, "POST", "/menu/items", root.AccessToken, body); res.Code != 400 {
			t.Fatalf("invalid item input accepted: %d %s", res.Code, res.Body)
		}
	}
	for _, patch := range []map[string]any{
		{}, {"menu_number": "B1"}, {"currency": "USD"}, {"name": nil, "active": false},
		{"active": nil}, {"price_cents": "12"}, {"price_cents": -1}, {"category_id": "bad-id"},
	} {
		if res := staffRequest(t, f.handler, "PATCH", "/menu/items/"+item.ID, root.AccessToken, patch); res.Code != 400 {
			t.Fatalf("invalid patch accepted: %d %s", res.Code, res.Body)
		}
	}
	if res := staffRequest(t, f.handler, "PATCH", "/menu/items/"+uuid.NewString(), root.AccessToken, map[string]bool{"active": false}); res.Code != 404 {
		t.Fatal("missing item must return 404")
	}
	if _, err := service.CreateItem(ctx, root.AccessToken, domain.NewItem{MenuNumber: "B1", Name: "Item", CategoryID: uuid.NewString()}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("missing category must return 404")
	}
	for _, query := range []string{
		"UPDATE menu_items SET menu_number='CHANGED' WHERE id=$1",
		"UPDATE menu_items SET price_cents=-1 WHERE id=$1",
		"UPDATE menu_items SET currency='USD' WHERE id=$1",
		"DELETE FROM menu_items WHERE id=$1",
	} {
		_, err := f.pool.Exec(ctx, query, item.ID)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("database invariant was not enforced: %v", err)
		}
	}
	if _, err := f.pool.Exec(ctx, "DELETE FROM menu_categories WHERE id=$1", cat.ID); err == nil {
		t.Fatal("category history could be physically deleted")
	}
}

func TestMenuAuditFailureRollsBackMutations(t *testing.T) {
	f, service, root, _ := setupMenu(t)
	ctx := context.Background()
	cat, err := service.CreateCategory(ctx, root.AccessToken, "Food")
	if err != nil {
		t.Fatal(err)
	}
	item, err := service.CreateItem(ctx, root.AccessToken, domain.NewItem{MenuNumber: "01", Name: "Original", CategoryID: cat.ID, PriceCents: 1234})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `ALTER TABLE audit_logs ADD CONSTRAINT reject_menu_audit CHECK (action NOT LIKE 'menu.%') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	name := "Changed"
	price := int64(999)
	if _, err := service.CreateCategory(ctx, root.AccessToken, "Must rollback"); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("category create ignored audit failure")
	}
	if _, err := service.UpdateCategory(ctx, root.AccessToken, cat.ID, domain.CategoryPatch{Name: &name}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("category update ignored audit failure")
	}
	if _, err := service.CreateItem(ctx, root.AccessToken, domain.NewItem{MenuNumber: "02", Name: "Must rollback", CategoryID: cat.ID}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("item create ignored audit failure")
	}
	if _, err := service.UpdateItem(ctx, root.AccessToken, item.ID, domain.ItemPatch{PriceCents: &price}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("item update ignored audit failure")
	}
	page, err := service.ListItems(ctx, root.AccessToken, domain.Filter{Limit: 20, Active: "all"})
	if err != nil || page.Total != 1 || page.Items[0].PriceCents != 1234 || page.Items[0].Category.Name != "Food" {
		t.Fatal("audit rollback left partial menu data")
	}
	categories, err := service.ListCategories(ctx, root.AccessToken, domain.Filter{Limit: 20, Active: "all"})
	if err != nil || categories.Total != 1 {
		t.Fatal("failed category create persisted")
	}
}

func TestMenuCategoryMoveAndCategoryPagination(t *testing.T) {
	f, service, root, staff := setupMenu(t)
	ctx := context.Background()
	first, err := service.CreateCategory(ctx, root.AccessToken, "A")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.CreateCategory(ctx, root.AccessToken, "B")
	if err != nil {
		t.Fatal(err)
	}
	disabled := false
	if _, err := service.UpdateCategory(ctx, root.AccessToken, second.ID, domain.CategoryPatch{Active: &disabled}); err != nil {
		t.Fatal(err)
	}
	item, err := service.CreateItem(ctx, root.AccessToken, domain.NewItem{MenuNumber: "01", Name: "Item", CategoryID: first.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateItem(ctx, root.AccessToken, item.ID, domain.ItemPatch{CategoryID: &second.ID}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("moved active item into inactive category")
	}
	moved, err := service.UpdateItem(ctx, root.AccessToken, item.ID, domain.ItemPatch{CategoryID: &second.ID, Active: &disabled})
	if err != nil || moved.Category.ID != second.ID || moved.Active {
		t.Fatal("inactive item should be administrable in inactive category")
	}
	for _, patch := range []map[string]any{{}, {"active": nil}, {"name": nil, "active": false}, {"name": ""}} {
		if res := staffRequest(t, f.handler, "PATCH", "/menu/categories/"+first.ID, root.AccessToken, patch); res.Code != 400 {
			t.Fatal("invalid category patch accepted")
		}
	}
	body := decodeMenu[categoryPageDTO](t, staffRequest(t, f.handler, "GET", "/menu/categories", staff.AccessToken, nil), 200)
	if body.Total != 1 || body.Items[0].ID != first.ID {
		t.Fatal("staff category list exposed inactive categories")
	}
	far := decodeMenu[categoryPageDTO](t, staffRequest(t, f.handler, "GET", "/menu/categories?active=all&offset=10000", root.AccessToken, nil), 200)
	if far.Total != 2 || far.Items == nil || len(far.Items) != 0 {
		t.Fatal("far category page lost total or returned null")
	}
}

func TestConcurrentMenuNumbersAndIndependentPatches(t *testing.T) {
	f, service, root, _ := setupMenu(t)
	ctx := context.Background()
	cat, err := service.CreateCategory(ctx, root.AccessToken, "Food")
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var workers sync.WaitGroup
	for _, number := range []string{"a1", "A1"} {
		workers.Go(func() {
			<-start
			_, err := service.CreateItem(ctx, root.AccessToken, domain.NewItem{MenuNumber: number, Name: "Item", CategoryID: cat.ID})
			results <- err
		})
	}
	close(start)
	workers.Wait()
	close(results)
	success, conflict := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, domain.ErrConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatal("duplicate concurrent number was not rejected")
	}
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM audit_logs WHERE action='menu.item_created'").Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate creation left extra audit events")
	}
	page, err := service.ListItems(ctx, root.AccessToken, domain.Filter{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	id := page.Items[0].ID
	name, price := "Updated", int64(999)
	results = make(chan error, 2)
	for _, patch := range []domain.ItemPatch{{Name: &name}, {PriceCents: &price}} {
		workers.Go(func() {
			_, err := service.UpdateItem(ctx, root.AccessToken, id, patch)
			results <- err
		})
	}
	workers.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	page, err = service.ListItems(ctx, root.AccessToken, domain.Filter{Limit: 20})
	if err != nil || page.Items[0].Name != name || page.Items[0].PriceCents != price {
		t.Fatal("independent concurrent patches lost an update")
	}
}
