package http

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"restaurant-management-app/internal/dining/domain"
	menu "restaurant-management-app/internal/menu/domain"
)

func menuNumbers(t *testing.T, items []menu.Item) []string {
	t.Helper()
	numbers := []string{}
	for _, item := range items {
		numbers = append(numbers, item.MenuNumber)
	}
	return numbers
}

func TestMenuFollowsCategoryOrderThenNaturalNumbers(t *testing.T) {
	f, service, root, _ := setupMenu(t)
	ctx := context.Background()
	names := func() []string {
		page, err := service.ListCategories(ctx, root.AccessToken, menu.Filter{Limit: 100, Active: "all"})
		if err != nil {
			t.Fatal(err)
		}
		result := []string{}
		for i, category := range page.Items {
			if category.Position != i+1 {
				t.Fatalf("positions have gaps: %+v", page.Items)
			}
			result = append(result, category.Name)
		}
		return result
	}
	ids := map[string]string{}
	for _, name := range []string{"Nachtisch", "Hauptspeisen", "Vorspeisen"} {
		category, err := service.CreateCategory(ctx, root.AccessToken, name)
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = category.ID
	}
	for _, move := range []struct {
		name     string
		position int
		want     []string
	}{
		{"Vorspeisen", 1, []string{"Vorspeisen", "Nachtisch", "Hauptspeisen"}},
		{"Nachtisch", 99, []string{"Vorspeisen", "Hauptspeisen", "Nachtisch"}},
	} {
		moved := decodeMenu[struct{ Position int }](t, staffRequest(t, f.handler, "PATCH", "/menu/categories/"+ids[move.name],
			root.AccessToken, map[string]int{"position": move.position}), 200)
		if got := names(); !reflect.DeepEqual(got, move.want) || move.want[moved.Position-1] != move.name {
			t.Fatalf("move %s to %d: %v", move.name, move.position, got)
		}
	}
	for _, position := range []any{0, -1, "1", nil} {
		if res := staffRequest(t, f.handler, "PATCH", "/menu/categories/"+ids["Nachtisch"], root.AccessToken, map[string]any{"position": position}); res.Code != 400 {
			t.Fatalf("invalid position accepted: %v", position)
		}
	}
	for number, category := range map[string]string{"1": "Nachtisch", "15A": "Hauptspeisen", "15": "Hauptspeisen", "101": "Hauptspeisen",
		"D10": "Vorspeisen", "D2": "Vorspeisen", "10": "Vorspeisen", "2": "Vorspeisen", "D": "Vorspeisen"} {
		if _, err := service.CreateItem(ctx, root.AccessToken, menu.NewItem{MenuNumber: number, Name: "Item", CategoryID: ids[category]}); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"2", "10", "D", "D2", "D10", "15", "15A", "101", "1"}
	got := []string{}
	for offset := 0; offset < len(want); offset += 4 {
		page, err := service.ListItems(ctx, root.AccessToken, menu.Filter{Limit: 4, Offset: offset})
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, menuNumbers(t, page.Items)...)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("menu order %v, want %v", got, want)
	}
}

func TestItemSizesAreOrderedAtTheirOwnPrice(t *testing.T) {
	o := setupOrder(t)
	ctx := context.Background()
	item, err := o.menu.CreateItem(ctx, o.root.AccessToken, menu.NewItem{MenuNumber: "15", Name: "Bún bò Huế", CategoryID: o.item.Category.ID,
		Sizes: []menu.Size{{Name: " Groß ", PriceCents: 1250}, {Name: "Klein", PriceCents: 950}}})
	if err != nil || item.PriceCents != 950 || item.Sizes[0].Name != "Groß" {
		t.Fatalf("sizes were not stored: %+v %v", item, err)
	}
	number := "15"
	order := func(size *string) (domain.OrderItem, error) {
		return o.dining.AddItem(ctx, o.staff.AccessToken, o.session.ID, domain.AddItemInput{MenuNumber: &number, Size: size, Quantity: 2})
	}
	small, large, unknown, plain := "Klein", "Groß", "Riesig", "A01"
	first, err := order(&small)
	if err != nil || first.NameSnapshot != "Bún bò Huế (Klein)" || first.UnitPriceCents != 950 {
		t.Fatalf("small size: %+v %v", first, err)
	}
	if line, err := order(&large); err != nil || line.UnitPriceCents != 1250 {
		t.Fatalf("large size: %+v %v", line, err)
	}
	if _, err := order(nil); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("ordered without choosing a size")
	}
	if _, err := order(&unknown); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("ordered an unknown size")
	}
	if _, err := o.dining.AddItem(ctx, o.staff.AccessToken, o.session.ID, domain.AddItemInput{MenuNumber: &plain, Size: &small, Quantity: 1}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("ordered a size of an item without sizes")
	}
	// The database refuses a snapshot whose name and price belong to different sizes.
	_, err = o.f.pool.Exec(ctx, `INSERT INTO order_items (id,session_id,menu_item_id,menu_number_snapshot,name_snapshot,unit_price_cents,currency,ordered_qty,created_by)
		VALUES (gen_random_uuid(),$1,$2,'15','Bún bò Huế (Groß)',950,'EUR',1,$3)`, o.session.ID, item.ID, o.root.User.ID)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatalf("mismatched size snapshot accepted: %v", err)
	}
	price := int64(1000)
	if _, err := o.menu.UpdateItem(ctx, o.root.AccessToken, item.ID, menu.ItemPatch{PriceCents: &price}); !errors.Is(err, menu.ErrInvalidInput) {
		t.Fatal("single price accepted for an item with sizes")
	}
	none := []menu.Size{}
	updated, err := o.menu.UpdateItem(ctx, o.root.AccessToken, item.ID, menu.ItemPatch{Sizes: &none, PriceCents: &price})
	if err != nil || len(updated.Sizes) != 0 || updated.PriceCents != 1000 {
		t.Fatalf("sizes were not removed: %+v %v", updated, err)
	}
	if _, err := order(&small); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("ordered a removed size")
	}
	detail, err := o.dining.GetSession(ctx, o.staff.AccessToken, o.session.ID)
	if err != nil || detail.Totals.OrderedCents != 2*950+2*1250 {
		t.Fatalf("menu change altered the bill: %+v %v", detail.Totals, err)
	}
	// The longest allowed names still fit on a bill.
	long, size := strings.Repeat("ở", 120), strings.Repeat("ß", 30)
	if _, err := o.menu.CreateItem(ctx, o.root.AccessToken, menu.NewItem{MenuNumber: "16", Name: long, CategoryID: o.item.Category.ID,
		Sizes: []menu.Size{{Name: size, PriceCents: 1}}}); err != nil {
		t.Fatal(err)
	}
	number = "16"
	if _, err := order(&size); err != nil {
		t.Fatal(err)
	}
}

func TestMenuImportCreatesUpdatesAndRollsBack(t *testing.T) {
	f, service, root, staff := setupMenu(t)
	ctx := context.Background()
	type object = map[string]any
	post := func(status int, categories ...object) map[string]int {
		t.Helper()
		res := staffRequest(t, f.handler, "POST", "/menu/import", root.AccessToken, object{"categories": categories})
		if status != 200 {
			if res.Code != status {
				t.Fatalf("status=%d want %d: %s", res.Code, status, res.Body)
			}
			return nil
		}
		return decodeMenu[map[string]int](t, res, 200)
	}
	group := func(name string, items ...object) object { return object{"name": name, "items": items} }
	roll := object{"menu_number": "1", "name": "Frühlingsrollen", "price_cents": 550}
	soup := object{"menu_number": "15", "name": "Bún bò Huế", "sizes": []object{{"name": "Klein", "price_cents": 950}, {"name": "Groß", "price_cents": 1250}}}
	want := func(got map[string]int, categories, created, updated, unchanged int) {
		t.Helper()
		if !reflect.DeepEqual(got, map[string]int{"categories_created": categories, "created": created, "updated": updated, "unchanged": unchanged}) {
			t.Fatalf("import result %v", got)
		}
	}
	want(post(200, group("Vorspeisen", roll), group("Hauptspeisen", soup)), 2, 2, 0, 0)
	want(post(200, group("vorspeisen", roll), group("Hauptspeisen", soup)), 0, 0, 0, 2)
	roll["price_cents"] = 600
	want(post(200, group("Vorspeisen", roll), group("Nachtisch", object{"menu_number": "90", "name": "Mochi", "price_cents": 400})), 1, 1, 1, 0)

	// One bad row anywhere rejects the whole file.
	fresh := object{"menu_number": "2", "name": "Fresh", "price_cents": 1}
	for _, bad := range []object{
		{"menu_number": "3", "name": "No price"}, {"menu_number": "2", "name": "Duplicate", "price_cents": 1},
		{"menu_number": "3", "name": "Both", "price_cents": 1, "sizes": soup["sizes"]},
		{"menu_number": "3", "name": "Size without price", "sizes": []object{{"name": "Klein"}}},
		{"menu_number": "3", "name": "Same size", "sizes": []object{{"name": "Klein", "price_cents": 1}, {"name": "KLEIN", "price_cents": 2}}},
		{"menu_number": "3", "name": "Unknown field", "price_cents": 1, "colour": "red"},
	} {
		post(400, group("New", fresh, bad))
	}
	post(400)
	off := false
	categories, err := service.ListCategories(ctx, root.AccessToken, menu.Filter{Limit: 20})
	if err != nil || categories.Total != 3 {
		t.Fatal("rejected import left a category")
	}
	if _, err := service.UpdateCategory(ctx, root.AccessToken, categories.Items[2].ID, menu.CategoryPatch{Active: &off}); err != nil {
		t.Fatal(err)
	}
	post(409, group("Other", fresh), group("Nachtisch", object{"menu_number": "91", "name": "Hidden", "price_cents": 1}))
	page, err := service.ListItems(ctx, root.AccessToken, menu.Filter{Limit: 20, Active: "all"})
	if err != nil || !reflect.DeepEqual(menuNumbers(t, page.Items), []string{"1", "15", "90"}) || page.Items[0].PriceCents != 600 || len(page.Items[1].Sizes) != 2 {
		t.Fatalf("failed imports changed the menu: %+v", page.Items)
	}
	for access, status := range map[string]int{"": 401, staff.AccessToken: 403} {
		if res := staffRequest(t, f.handler, "POST", "/menu/import", access, object{}); res.Code != status {
			t.Fatalf("import guard: %d", res.Code)
		}
	}
	// The largest allowed import fits the body and time limits.
	many := []object{}
	for i := range menu.MaxImportItems {
		many = append(many, object{"menu_number": fmt.Sprint(1000 + i), "name": "Item", "price_cents": 100})
	}
	want(post(200, group("Many", many...)), 1, menu.MaxImportItems, 0, 0)
	post(400, group("Many", append(many, fresh)...))
}

func TestDeletedItemLeavesTheMenuButNotTheBill(t *testing.T) {
	o := setupOrder(t)
	ctx := context.Background()
	o.add(t, 2)
	path := "/menu/items/" + o.item.ID
	router := NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), WithMenu(o.menu))
	for access, status := range map[string]int{"": 401, o.staff.AccessToken: 403} {
		if res := staffRequest(t, router, "DELETE", path, access, nil); res.Code != status {
			t.Fatalf("delete guard: %d want %d", res.Code, status)
		}
	}
	if res := staffRequest(t, router, "DELETE", "/menu/items/bad", o.root.AccessToken, nil); res.Code != 400 {
		t.Fatalf("bad id: %d", res.Code)
	}
	if res := staffRequest(t, router, "DELETE", path, o.root.AccessToken, nil); res.Code != 204 || res.Body.Len() != 0 {
		t.Fatalf("delete: %d %s", res.Code, res.Body)
	}
	if res := staffRequest(t, router, "DELETE", path, o.root.AccessToken, nil); res.Code != 404 {
		t.Fatalf("second delete: %d", res.Code)
	}
	on := true
	if _, err := o.menu.UpdateItem(ctx, o.root.AccessToken, o.item.ID, menu.ItemPatch{Active: &on}); !errors.Is(err, menu.ErrNotFound) {
		t.Fatal("deleted item could be edited")
	}
	page, err := o.menu.ListItems(ctx, o.root.AccessToken, menu.Filter{Limit: 20, Active: "all"})
	if err != nil || page.Total != 0 {
		t.Fatalf("deleted item is still listed: %+v %v", page, err)
	}
	number := "A01"
	for _, input := range []domain.AddItemInput{{MenuNumber: &number, Quantity: 1}, {MenuItemID: &o.item.ID, Quantity: 1}} {
		if _, err := o.dining.AddItem(ctx, o.staff.AccessToken, o.session.ID, input); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("ordered a deleted item: %v", err)
		}
	}
	// The number is free again, by hand or import, and means the new item only.
	result, err := o.menu.Import(ctx, o.root.AccessToken, []menu.ImportCategory{{Name: "Food", Items: []menu.NewItem{{MenuNumber: number, Name: "New", PriceCents: 500}}}})
	if err != nil || result.Created != 1 {
		t.Fatalf("number was not reusable: %+v %v", result, err)
	}
	if line := o.add(t, 1); line.NameSnapshot != "New" || line.UnitPriceCents != 500 {
		t.Fatalf("wrong item ordered: %+v", line)
	}
	detail, err := o.dining.GetSession(ctx, o.staff.AccessToken, o.session.ID)
	// Both lines share the fixed test clock, so their order is not defined.
	kept := slices.ContainsFunc(detail.Items, func(line domain.OrderItem) bool {
		return line.NameSnapshot == "Original" && line.UnitPriceCents == 1299 && line.OrderedQty == 2
	})
	if err != nil || !kept || detail.Totals.OrderedCents != 2*1299+500 {
		t.Fatalf("delete changed the bill: %+v %v", detail, err)
	}
	var audits int
	if err := o.f.pool.QueryRow(ctx, "SELECT count(*) FROM audit_logs WHERE action='menu.item_deleted' AND entity_id=$1", o.item.ID).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("audit events: %d %v", audits, err)
	}
}

func TestDeletedCategoryTakesItsItemsButNotTheBill(t *testing.T) {
	o := setupOrder(t)
	ctx := context.Background()
	o.add(t, 2)
	category := o.item.Category.ID
	path := "/menu/categories/" + category
	router := NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), WithMenu(o.menu))
	remove := func(path, access string, status int) {
		t.Helper()
		if res := staffRequest(t, router, "DELETE", path, access, nil); res.Code != status {
			t.Fatalf("DELETE %s: %d want %d", path, res.Code, status)
		}
	}
	remove(path+"?items=1", "", 401)
	remove(path+"?items=1", o.staff.AccessToken, 403)
	for _, query := range []string{"?items=", "?items=-1", "?items=x", "?items=1&items=1", "?other=1"} {
		remove(path+query, o.root.AccessToken, 400)
	}
	// Without the right item count nothing is deleted.
	remove(path, o.root.AccessToken, 409)
	remove(path+"?items=2", o.root.AccessToken, 409)
	if page, err := o.menu.ListItems(ctx, o.root.AccessToken, menu.Filter{Limit: 20}); err != nil || page.Total != 1 {
		t.Fatalf("refused delete changed the menu: %+v %v", page, err)
	}
	remove(path+"?items=1", o.root.AccessToken, 204)
	remove(path, o.root.AccessToken, 404)
	items, err := o.menu.ListItems(ctx, o.root.AccessToken, menu.Filter{Limit: 20, Active: "all"})
	if err != nil || items.Total != 0 {
		t.Fatalf("items survived: %+v %v", items, err)
	}
	categories, err := o.menu.ListCategories(ctx, o.root.AccessToken, menu.Filter{Limit: 20, Active: "all"})
	if err != nil || categories.Total != 0 {
		t.Fatalf("category survived: %+v %v", categories, err)
	}
	on := true
	if _, err := o.menu.UpdateCategory(ctx, o.root.AccessToken, category, menu.CategoryPatch{Active: &on}); !errors.Is(err, menu.ErrNotFound) {
		t.Fatal("deleted category could be edited")
	}
	if _, err := o.menu.CreateItem(ctx, o.root.AccessToken, menu.NewItem{MenuNumber: "B1", Name: "Item", CategoryID: category}); !errors.Is(err, menu.ErrNotFound) {
		t.Fatal("item added to a deleted category")
	}
	// Name and numbers are free again; an empty category needs no count.
	result, err := o.menu.Import(ctx, o.root.AccessToken, []menu.ImportCategory{{Name: "Food", Items: []menu.NewItem{{MenuNumber: "A01", Name: "New", PriceCents: 500}}}})
	if err != nil || result.CategoriesCreated != 1 || result.Created != 1 {
		t.Fatalf("import after delete: %+v %v", result, err)
	}
	empty, err := o.menu.CreateCategory(ctx, o.root.AccessToken, "Empty")
	if err != nil || empty.Position != 2 {
		t.Fatalf("position after delete: %+v %v", empty, err)
	}
	remove("/menu/categories/"+empty.ID, o.root.AccessToken, 204)
	detail, err := o.dining.GetSession(ctx, o.staff.AccessToken, o.session.ID)
	if err != nil || detail.Items[0].NameSnapshot != "Original" || detail.Totals.OrderedCents != 2*1299 {
		t.Fatalf("delete changed the bill: %+v %v", detail, err)
	}
	var audits int
	if err := o.f.pool.QueryRow(ctx, "SELECT count(*) FROM audit_logs WHERE action IN ('menu.item_deleted','menu.category_deleted')").Scan(&audits); err != nil || audits != 3 {
		t.Fatalf("audit events: %d %v", audits, err)
	}
}
