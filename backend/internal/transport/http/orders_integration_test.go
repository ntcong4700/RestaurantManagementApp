package http

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"restaurant-management-app/internal/auth/adapters/token"
	auth "restaurant-management-app/internal/auth/domain"
	diningapp "restaurant-management-app/internal/dining/application"
	"restaurant-management-app/internal/dining/domain"
	menupostgres "restaurant-management-app/internal/menu/adapters/postgres"
	menuapp "restaurant-management-app/internal/menu/application"
	menu "restaurant-management-app/internal/menu/domain"
)

type orderFixture struct {
	f       *fixture
	dining  *diningapp.Service
	menu    *menuapp.Service
	root    auth.Grant
	staff   auth.Grant
	session domain.Session
	item    menu.Item
}

func setupOrder(t *testing.T) *orderFixture {
	t.Helper()
	f, dining, root, staff := setupDining(t)
	ctx := context.Background()
	menuService := menuapp.NewService(f.service, token.Opaque{}, menupostgres.NewStore(f.pool), func() time.Time { return f.now })
	category, err := menuService.CreateCategory(ctx, root.AccessToken, "Food")
	if err != nil {
		t.Fatal(err)
	}
	item, err := menuService.CreateItem(ctx, root.AccessToken, menu.NewItem{MenuNumber: "A01", Name: "Original", CategoryID: category.ID, PriceCents: 1299})
	if err != nil {
		t.Fatal(err)
	}
	table, err := dining.CreateTable(ctx, root.AccessToken, "T1")
	if err != nil {
		t.Fatal(err)
	}
	session, err := dining.OpenSession(ctx, staff.AccessToken, table.ID)
	if err != nil {
		t.Fatal(err)
	}
	return &orderFixture{f: f, dining: dining, menu: menuService, root: root, staff: staff, session: session, item: item}
}

func (o *orderFixture) add(t *testing.T, quantity int64) domain.OrderItem {
	t.Helper()
	number := "a01"
	line, err := o.dining.AddItem(context.Background(), o.staff.AccessToken, o.session.ID, domain.AddItemInput{MenuNumber: &number, Quantity: quantity})
	if err != nil {
		t.Fatal(err)
	}
	return line
}

// Fixture-only settlement writes. The payment API will implement this same
// table -> session -> item locking protocol with idempotency in the next phase.
func (o *orderFixture) pay(t *testing.T, line domain.OrderItem, quantity int64) {
	t.Helper()
	if err := o.settle(line, quantity); err != nil {
		t.Fatal(err)
	}
}

func (o *orderFixture) settle(line domain.OrderItem, quantity int64) error {
	ctx := context.Background()
	tx, err := o.f.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id string
	if err := tx.QueryRow(ctx, "SELECT id FROM restaurant_tables WHERE id=$1 FOR UPDATE", o.session.Table.ID).Scan(&id); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, "SELECT id FROM dining_sessions WHERE id=$1 FOR UPDATE", line.SessionID).Scan(&id); err != nil {
		return err
	}
	amount, err := domain.CheckedMultiply(line.UnitPriceCents, quantity)
	if err != nil {
		return err
	}
	paymentID := uuid.NewString()
	if _, err := tx.Exec(ctx, `INSERT INTO payments (id,session_id,collected_by,method,amount_cents) VALUES ($1,$2,$3,'cash',$4)`,
		paymentID, line.SessionID, o.root.User.ID, amount); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO payment_allocations (id,payment_id,order_item_id,quantity,unit_price_cents,amount_cents)
		VALUES ($1,$2,$3,$4,$5,$6)`, uuid.NewString(), paymentID, line.ID, quantity, line.UnitPriceCents, amount); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func TestConcurrentOrderCancellationAndSettlement(t *testing.T) {
	o := setupOrder(t)
	line := o.add(t, 1)
	start := make(chan struct{})
	results := make(chan error, 2)
	var workers sync.WaitGroup
	workers.Go(func() {
		<-start
		results <- o.settle(line, 1)
	})
	workers.Go(func() {
		<-start
		_, err := o.dining.CancelItem(context.Background(), o.root.AccessToken, o.session.ID, line.ID, domain.CancelInput{Quantity: 1, Reason: "Concurrent settlement"})
		results <- err
	})
	close(start)
	workers.Wait()
	close(results)
	success, conflict := 0, 0
	for err := range results {
		var pgErr *pgconn.PgError
		switch {
		case err == nil:
			success++
		case errors.Is(err, domain.ErrConflict):
			conflict++
		case errors.As(err, &pgErr) && pgErr.Code == "23514":
			conflict++
		default:
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatal("cancel and pay both claimed the final unit")
	}
	detail, err := o.dining.GetSession(context.Background(), o.staff.AccessToken, o.session.ID)
	if err != nil || detail.Totals.RemainingQty != 0 || detail.Totals.PaidQty+detail.Totals.CancelledQty != 1 {
		t.Fatal("settlement/cancellation race corrupted quantities")
	}
	if _, err := o.dining.CloseSession(context.Background(), o.staff.AccessToken, o.session.ID); err != nil {
		t.Fatal(err)
	}
}

func TestOrderSnapshotsAndInactiveMenuRevalidation(t *testing.T) {
	o := setupOrder(t)
	ctx := context.Background()
	res := staffRequest(t, o.f.handler, "POST", "/sessions/"+o.session.ID+"/items", o.staff.AccessToken, map[string]any{"menu_number": "a01", "quantity": 3})
	body := decodeMenu[map[string]json.RawMessage](t, res, 201)
	var firstID string
	if err := json.Unmarshal(body["id"], &firstID); err != nil {
		t.Fatal(err)
	}
	name, price := "Changed", int64(2599)
	if _, err := o.menu.UpdateItem(ctx, o.root.AccessToken, o.item.ID, menu.ItemPatch{Name: &name, PriceCents: &price}); err != nil {
		t.Fatal(err)
	}
	second, err := o.dining.AddItem(ctx, o.staff.AccessToken, o.session.ID, domain.AddItemInput{MenuItemID: &o.item.ID, Quantity: 1})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := o.dining.GetSession(ctx, o.staff.AccessToken, o.session.ID)
	if err != nil || len(detail.Items) != 2 || detail.Totals.OrderedCents != 6496 {
		t.Fatal("order total/snapshots incorrect")
	}
	for _, line := range detail.Items {
		if line.ID == firstID && (line.NameSnapshot != "Original" || line.UnitPriceCents != 1299 || line.MenuNumberSnapshot != "A01") {
			t.Fatal("menu edit rewrote old order")
		}
		if line.ID == second.ID && (line.NameSnapshot != "Changed" || line.UnitPriceCents != 2599) {
			t.Fatal("new order did not snapshot current price")
		}
	}
	disabled := false
	if _, err := o.menu.UpdateItem(ctx, o.root.AccessToken, o.item.ID, menu.ItemPatch{Active: &disabled}); err != nil {
		t.Fatal(err)
	}
	number := "A01"
	if _, err := o.dining.AddItem(ctx, o.staff.AccessToken, o.session.ID, domain.AddItemInput{MenuNumber: &number, Quantity: 1}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("stale search allowed inactive item")
	}
	if _, err := o.dining.CloseSession(ctx, o.staff.AccessToken, o.session.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("closed unpaid order")
	}
	var pgErr *pgconn.PgError
	_, err = o.f.pool.Exec(ctx, "UPDATE order_items SET name_snapshot='tampered' WHERE id=$1", firstID)
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatal("database snapshot not immutable")
	}
}

func TestOrderCancellationPaidQuantityAndExplicitClose(t *testing.T) {
	o := setupOrder(t)
	ctx := context.Background()
	line := o.add(t, 3)
	o.pay(t, line, 1)
	if _, err := o.dining.CancelItem(ctx, o.staff.AccessToken, o.session.ID, line.ID, domain.CancelInput{Quantity: 1, Reason: "No"}); !errors.Is(err, auth.ErrForbidden) {
		t.Fatal("staff cancelled order")
	}
	if _, err := o.dining.CancelItem(ctx, o.root.AccessToken, o.session.ID, line.ID, domain.CancelInput{Quantity: 3, Reason: "Too much"}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("cancelled paid quantity")
	}
	result, err := o.dining.CancelItem(ctx, o.root.AccessToken, o.session.ID, line.ID, domain.CancelInput{Quantity: 2, Reason: "  Customer changed order  "})
	if err != nil || result.Item.PaidQty != 1 || result.Item.CancelledQty != 2 || result.Cancellation.Reason != "Customer changed order" {
		t.Fatal("partial cancellation incorrect")
	}
	detail, err := o.dining.GetSession(ctx, o.staff.AccessToken, o.session.ID)
	if err != nil || detail.Status != "open" || detail.Totals.RemainingQty != 0 || detail.Totals.PaidCents != 1299 || detail.Totals.CancelledCents != 2598 {
		t.Fatal("allocation/cancellation totals or auto-close incorrect")
	}
	number := "A01"
	if _, err := o.dining.AddItem(ctx, o.staff.AccessToken, o.session.ID, domain.AddItemInput{MenuNumber: &number, Quantity: 1}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("added after fully paid")
	}
	closed := decodeMenu[diningSessionDTO](t, staffRequest(t, o.f.handler, "POST", "/sessions/"+o.session.ID+"/close", o.staff.AccessToken, map[string]any{}), 200)
	if closed.Status != "closed" || closed.Table.Status != "available" {
		t.Fatal("close did not release table")
	}
	if _, err := o.dining.CloseSession(ctx, o.root.AccessToken, o.session.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("closed twice")
	}
	if _, err := o.dining.CancelItem(ctx, o.root.AccessToken, o.session.ID, line.ID, domain.CancelInput{Quantity: 1, Reason: "Closed"}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("mutated closed order")
	}
	next, err := o.dining.OpenSession(ctx, o.staff.AccessToken, o.session.Table.ID)
	if err != nil || next.ID == o.session.ID {
		t.Fatal("table could not start a fresh session")
	}
}

func TestOrderFreeUnitsAndAllCancelled(t *testing.T) {
	o := setupOrder(t)
	ctx := context.Background()
	zero := int64(0)
	if _, err := o.menu.UpdateItem(ctx, o.root.AccessToken, o.item.ID, menu.ItemPatch{PriceCents: &zero}); err != nil {
		t.Fatal(err)
	}
	line := o.add(t, 1)
	detail, err := o.dining.GetSession(ctx, o.staff.AccessToken, o.session.ID)
	if err != nil || detail.Totals.RemainingCents != 0 || detail.Totals.RemainingQty != 1 {
		t.Fatal("free unit state incorrect")
	}
	if _, err := o.dining.CloseSession(ctx, o.staff.AccessToken, o.session.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("free unallocated unit bypassed close")
	}
	if _, err := o.dining.CancelItem(ctx, o.root.AccessToken, o.session.ID, line.ID, domain.CancelInput{Quantity: 1, Reason: "Cancelled"}); err != nil {
		t.Fatal(err)
	}
	closed, err := o.dining.CloseSession(ctx, o.staff.AccessToken, o.session.ID)
	if err != nil || closed.Totals.PaymentStatus != "unpaid" || closed.Status != "closed" {
		t.Fatal("all-cancelled order must close without pretending a payment")
	}
}

func TestOrderInputValidationMissingAndCrossSession(t *testing.T) {
	o := setupOrder(t)
	path := "/sessions/" + o.session.ID + "/items"
	for _, body := range []map[string]any{
		{"quantity": 1}, {"menu_number": "A01", "menu_item_id": o.item.ID, "quantity": 1},
		{"menu_number": "", "menu_item_id": o.item.ID, "quantity": 1}, {"menu_number": nil, "menu_item_id": o.item.ID, "quantity": 1},
		{"menu_number": "A01", "quantity": 0}, {"menu_number": "A01", "quantity": -1}, {"menu_number": "A01", "quantity": 1000001},
		{"menu_number": "A01", "quantity": json.RawMessage("1.0")}, {"menu_number": "A01", "quantity": 1, "price_cents": 1},
	} {
		if res := staffRequest(t, o.f.handler, "POST", path, o.staff.AccessToken, body); res.Code != 400 {
			t.Fatalf("invalid input accepted: %d %s", res.Code, res.Body)
		}
	}
	if res := staffRequest(t, o.f.handler, "POST", path, o.staff.AccessToken, map[string]any{"menu_number": "MISSING", "quantity": 1}); res.Code != 404 {
		t.Fatal("missing menu must return 404")
	}
	line := o.add(t, 1)
	table, err := o.dining.CreateTable(context.Background(), o.root.AccessToken, "T2")
	if err != nil {
		t.Fatal(err)
	}
	other, err := o.dining.OpenSession(context.Background(), o.staff.AccessToken, table.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.dining.CancelItem(context.Background(), o.root.AccessToken, other.ID, line.ID, domain.CancelInput{Quantity: 1, Reason: "Wrong session"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("cancelled another session's item")
	}
	for _, reason := range []string{"", " ", strings.Repeat("x", 501), "bad\nreason"} {
		if res := staffRequest(t, o.f.handler, "POST", "/sessions/"+o.session.ID+"/items/"+line.ID+"/cancellations", o.root.AccessToken,
			map[string]any{"quantity": 1, "reason": reason}); res.Code != 400 {
			t.Fatal("invalid cancellation reason accepted")
		}
	}
	if res := staffRequest(t, o.f.handler, "POST", "/sessions/bad/items/bad/cancellations", o.staff.AccessToken, map[string]any{"unexpected": 1}); res.Code != 403 {
		t.Fatal("cancellation guard did not run first")
	}
}

func TestOrderOverflowAndPartialPaymentAdd(t *testing.T) {
	o := setupOrder(t)
	ctx := context.Background()
	line := o.add(t, 3)
	o.pay(t, line, 1)
	o.add(t, 1) // Adding after a partial payment remains allowed.
	max := int64(math.MaxInt64)
	if _, err := o.menu.UpdateItem(ctx, o.root.AccessToken, o.item.ID, menu.ItemPatch{PriceCents: &max}); err != nil {
		t.Fatal(err)
	}
	number := "A01"
	for _, quantity := range []int64{1, 2} {
		if _, err := o.dining.AddItem(ctx, o.staff.AccessToken, o.session.ID, domain.AddItemInput{MenuNumber: &number, Quantity: quantity}); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatal("line/aggregate money overflow accepted")
		}
	}
	detail, err := o.dining.GetSession(ctx, o.staff.AccessToken, o.session.ID)
	if err != nil || len(detail.Items) != 2 || detail.Totals.RemainingCents != 3897 {
		t.Fatal("overflow attempt mutated order or old snapshots")
	}
}

func TestOrderAuditRollback(t *testing.T) {
	o := setupOrder(t)
	ctx := context.Background()
	line := o.add(t, 1)
	if _, err := o.f.pool.Exec(ctx, `ALTER TABLE audit_logs ADD CONSTRAINT reject_order_audit
		CHECK (action NOT IN ('dining.order_item_added','dining.order_item_cancelled','dining.session_closed')) NOT VALID`); err != nil {
		t.Fatal(err)
	}
	number := "A01"
	if _, err := o.dining.AddItem(ctx, o.staff.AccessToken, o.session.ID, domain.AddItemInput{MenuNumber: &number, Quantity: 1}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("add ignored audit failure")
	}
	if _, err := o.dining.CancelItem(ctx, o.root.AccessToken, o.session.ID, line.ID, domain.CancelInput{Quantity: 1, Reason: "No"}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("cancel ignored audit failure")
	}
	o.pay(t, line, 1)
	if _, err := o.dining.CloseSession(ctx, o.staff.AccessToken, o.session.ID); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("close ignored audit failure")
	}
	detail, err := o.dining.GetSession(ctx, o.staff.AccessToken, o.session.ID)
	if err != nil || detail.Status != "open" || len(detail.Items) != 1 || detail.Items[0].CancelledQty != 0 {
		t.Fatal("audit rollback left partial changes")
	}
	var count int
	if err := o.f.pool.QueryRow(ctx, "SELECT count(*) FROM order_item_cancellations").Scan(&count); err != nil || count != 0 {
		t.Fatal("failed cancellation left an event")
	}
}

func TestOrderDatabaseLedgerConstraints(t *testing.T) {
	o := setupOrder(t)
	ctx := context.Background()
	line := o.add(t, 2)
	reject := func(sql string, args ...any) {
		t.Helper()
		_, err := o.f.pool.Exec(ctx, sql, args...)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("expected constraint rejection, got %v", err)
		}
	}
	reject("UPDATE dining_sessions SET status='closed',closed_at=now() WHERE id=$1", o.session.ID)
	reject("UPDATE order_items SET cancelled_qty=1 WHERE id=$1", line.ID)
	reject(`INSERT INTO order_item_cancellations (id,order_item_id,quantity,reason,cancelled_by) VALUES ($1,$2,1,'orphan event',$3)`,
		uuid.NewString(), line.ID, o.root.User.ID)
	reject(`INSERT INTO payments (id,session_id,collected_by,method,amount_cents) VALUES ($1,$2,$3,'cash',1299)`,
		uuid.NewString(), o.session.ID, o.root.User.ID)
	o.pay(t, line, 1)
	reject("DELETE FROM order_items WHERE id=$1", line.ID)
	reject("UPDATE payment_allocations SET quantity=2 WHERE order_item_id=$1", line.ID)
	reject("DELETE FROM payments WHERE session_id=$1", o.session.ID)
	detail, err := o.dining.GetSession(ctx, o.staff.AccessToken, o.session.ID)
	if err != nil || detail.Items[0].CancelledQty != 0 || detail.Items[0].PaidQty != 1 || detail.Status != "open" {
		t.Fatal("invalid raw SQL left inconsistent order")
	}
}

func TestOrderCategoryRevalidationAndLineCap(t *testing.T) {
	o := setupOrder(t)
	ctx := context.Background()
	disabled, enabled := false, true
	if _, err := o.menu.UpdateCategory(ctx, o.root.AccessToken, o.item.Category.ID, menu.CategoryPatch{Active: &disabled}); err != nil {
		t.Fatal(err)
	}
	number := "A01"
	if _, err := o.dining.AddItem(ctx, o.staff.AccessToken, o.session.ID, domain.AddItemInput{MenuNumber: &number, Quantity: 1}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("inactive parent category accepted an order")
	}
	if _, err := o.menu.UpdateCategory(ctx, o.root.AccessToken, o.item.Category.ID, menu.CategoryPatch{Active: &enabled}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.f.pool.Exec(ctx, `INSERT INTO order_items
		(id,session_id,menu_item_id,menu_number_snapshot,name_snapshot,unit_price_cents,currency,ordered_qty,created_by)
		SELECT gen_random_uuid(),$1,$2,'A01','Original',1299,'EUR',1,$3 FROM generate_series(1,1000)`,
		o.session.ID, o.item.ID, o.root.User.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := o.dining.AddItem(ctx, o.staff.AccessToken, o.session.ID, domain.AddItemInput{MenuNumber: &number, Quantity: 1}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("session exceeded 1000-line cap")
	}
	detail, err := o.dining.GetSession(ctx, o.staff.AccessToken, o.session.ID)
	if err != nil || len(detail.Items) != 1000 || detail.Totals.OrderedCents != 1299000 {
		t.Fatal("capped session could not be read correctly")
	}
}

func TestConcurrentOrderCancellationAndCloseAdd(t *testing.T) {
	o := setupOrder(t)
	ctx := context.Background()
	line := o.add(t, 3)
	start := make(chan struct{})
	results := make(chan error, 2)
	var workers sync.WaitGroup
	for range 2 {
		workers.Go(func() {
			<-start
			_, err := o.dining.CancelItem(ctx, o.root.AccessToken, o.session.ID, line.ID, domain.CancelInput{Quantity: 2, Reason: "Concurrent"})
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
		t.Fatal("concurrent cancellation exceeded remaining quantity")
	}
	table, err := o.dining.CreateTable(ctx, o.root.AccessToken, "Race")
	if err != nil {
		t.Fatal(err)
	}
	session, err := o.dining.OpenSession(ctx, o.staff.AccessToken, table.ID)
	if err != nil {
		t.Fatal(err)
	}
	start = make(chan struct{})
	results = make(chan error, 2)
	workers.Go(func() {
		<-start
		number := "A01"
		_, err := o.dining.AddItem(ctx, o.staff.AccessToken, session.ID, domain.AddItemInput{MenuNumber: &number, Quantity: 1})
		results <- err
	})
	workers.Go(func() { <-start; _, err := o.dining.CloseSession(ctx, o.root.AccessToken, session.ID); results <- err })
	close(start)
	workers.Wait()
	close(results)
	success, conflict = 0, 0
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
		t.Fatal("close/add race did not serialize")
	}
}
