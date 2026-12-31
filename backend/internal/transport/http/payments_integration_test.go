package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"restaurant-management-app/internal/auth/adapters/token"
	auth "restaurant-management-app/internal/auth/domain"
	dining "restaurant-management-app/internal/dining/domain"
	menu "restaurant-management-app/internal/menu/domain"
	paymentpostgres "restaurant-management-app/internal/payments/adapters/postgres"
	paymentapp "restaurant-management-app/internal/payments/application"
	"restaurant-management-app/internal/payments/domain"
)

type paymentFixture struct {
	*orderFixture
	payments *paymentapp.Service
}

func setupPayment(t *testing.T) *paymentFixture {
	t.Helper()
	o := setupOrder(t)
	service, err := paymentapp.NewService(o.f.service, token.Opaque{}, paymentpostgres.NewStore(o.f.pool), func() time.Time { return o.f.now }, 168*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	o.f.handler = NewRouter(nil, slog.New(slog.NewJSONHandler(&o.f.logs, nil)), WithDining(o.dining), WithPayments(service))
	return &paymentFixture{o, service}
}

func paymentRequest(t *testing.T, handler http.Handler, method, path, access, key string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	var err error
	if body != nil {
		raw, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	r := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	if access != "" {
		r.Header.Set("Authorization", "Bearer "+access)
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Header().Get("X-Request-ID") == "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing response security headers")
	}
	return w
}

func (o *paymentFixture) path() string { return "/sessions/" + o.session.ID + "/payments" }
func (o *paymentFixture) create(t *testing.T, key string, input domain.Input) domain.Receipt {
	t.Helper()
	receipt, err := o.payments.Create(context.Background(), o.staff.AccessToken, o.session.ID, key, input)
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}

func TestPaymentSplitSnapshotAddPayAllCloseAndReplay(t *testing.T) {
	o := setupPayment(t)
	ctx := context.Background()
	line := o.add(t, 3)
	payload := map[string]any{"method": "cash", "items": []map[string]any{{"order_item_id": line.ID, "quantity": 1}}}
	firstResponse := paymentRequest(t, o.f.handler, "POST", o.path(), o.staff.AccessToken, "split-1", payload)
	first := decodeMenu[domain.Receipt](t, firstResponse, 201)
	if first.Payment.AmountCents != 1299 || first.Payment.CollectedBy != o.staff.User.ID || first.Remaining.Quantity != 2 ||
		first.Remaining.PaymentStatus != "partially_paid" || first.Remaining.CanClose {
		t.Fatal("first split incorrect")
	}
	replayResponse := paymentRequest(t, o.f.handler, "POST", o.path(), o.staff.AccessToken, "split-1", payload)
	decodeMenu[domain.Receipt](t, replayResponse, 201)
	if !bytes.Equal(firstResponse.Body.Bytes(), replayResponse.Body.Bytes()) {
		t.Fatal("replay body changed")
	}
	if firstResponse.Header().Get("X-Request-ID") == replayResponse.Header().Get("X-Request-ID") {
		t.Fatal("request ID must not be cached")
	}
	newPrice := int64(2599)
	if _, err := o.menu.UpdateItem(ctx, o.root.AccessToken, o.item.ID, menu.ItemPatch{PriceCents: &newPrice}); err != nil {
		t.Fatal(err)
	}
	secondLine := o.add(t, 1)
	if secondLine.UnitPriceCents != 2599 {
		t.Fatal("new line price incorrect")
	}
	last := decodeMenu[domain.Receipt](t, paymentRequest(t, o.f.handler, "POST", o.path(), o.root.AccessToken, "finish",
		map[string]any{"method": "card", "pay_all": true}), 201)
	if last.Payment.AmountCents != 5197 || len(last.Payment.Allocations) != 2 || last.Remaining.Quantity != 0 ||
		last.Remaining.PaymentStatus != "paid" || !last.Remaining.CanClose {
		t.Fatal("pay-all did not use snapshots")
	}
	detail, err := o.dining.GetSession(ctx, o.staff.AccessToken, o.session.ID)
	if err != nil || detail.Status != "open" || detail.Totals.PaidCents != 6496 {
		t.Fatal("payment auto-closed or miscounted order")
	}
	page := decodeMenu[domain.Page](t, paymentRequest(t, o.f.handler, "GET", o.path()+"?limit=1&offset=1", o.staff.AccessToken, "", nil), 200)
	if page.Total != 2 || len(page.Items) != 1 || len(page.Items[0].Allocations) == 0 {
		t.Fatal("payment pagination incorrect")
	}
	empty := decodeMenu[domain.Page](t, paymentRequest(t, o.f.handler, "GET", o.path()+"?offset=100", o.staff.AccessToken, "", nil), 200)
	if empty.Total != 2 || empty.Items == nil || len(empty.Items) != 0 {
		t.Fatal("empty payment page lost total")
	}
	if _, err := o.dining.CloseSession(ctx, o.staff.AccessToken, o.session.ID); err != nil {
		t.Fatal(err)
	}
	afterClose := paymentRequest(t, o.f.handler, "POST", o.path(), o.staff.AccessToken, "split-1", payload)
	decodeMenu[domain.Receipt](t, afterClose, 201)
	if !bytes.Equal(afterClose.Body.Bytes(), firstResponse.Body.Bytes()) {
		t.Fatal("closed-session replay changed historical remaining snapshot")
	}
	if res := paymentRequest(t, o.f.handler, "POST", o.path(), o.staff.AccessToken, "new-after-close", payload); res.Code != 409 {
		t.Fatal("new payment accepted on closed session")
	}
	payload["method"] = "card"
	if res := paymentRequest(t, o.f.handler, "POST", o.path(), o.staff.AccessToken, "split-1", payload); res.Code != 409 || !strings.Contains(res.Body.String(), "idempotency_conflict") {
		t.Fatal("changed payload did not conflict before closed-session check")
	}
	if err := o.f.service.Logout(ctx, o.staff.AccessToken); err != nil {
		t.Fatal(err)
	}
	if res := paymentRequest(t, o.f.handler, "POST", o.path(), o.staff.AccessToken, "split-1", payload); res.Code != 401 {
		t.Fatal("revoked actor replayed payment")
	}
	for _, secret := range []string{o.staff.AccessToken, o.root.AccessToken, "split-1", originalPassword} {
		if strings.Contains(o.f.logs.String(), secret) {
			t.Fatal("payment logs leaked secret/key")
		}
	}
}

func TestPaymentIdempotencySemanticPayloadAndScopes(t *testing.T) {
	o := setupPayment(t)
	a, b := o.add(t, 3), o.add(t, 3)
	ctx := context.Background()
	input := domain.Input{Method: "cash", Items: []domain.Selection{{OrderItemID: a.ID, Quantity: 1}, {OrderItemID: b.ID, Quantity: 1}}}
	first := o.create(t, "same-key", input)
	input.Items = []domain.Selection{{OrderItemID: strings.ToUpper(b.ID), Quantity: 1}, {OrderItemID: strings.ToUpper(a.ID), Quantity: 1}}
	replay := o.create(t, "same-key", input)
	if replay.Payment.ID != first.Payment.ID {
		t.Fatal("reordered normalized selection was not replayed")
	}
	otherActor, err := o.payments.Create(ctx, o.root.AccessToken, o.session.ID, "same-key", input)
	if err != nil || otherActor.Payment.ID == first.Payment.ID || otherActor.Payment.CollectedBy != o.root.User.ID {
		t.Fatal("idempotency was not scoped to actor")
	}
	table, err := o.dining.CreateTable(ctx, o.root.AccessToken, "Other")
	if err != nil {
		t.Fatal(err)
	}
	session, err := o.dining.OpenSession(ctx, o.staff.AccessToken, table.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = o.dining.AddItem(ctx, o.staff.AccessToken, session.ID, dining.AddItemInput{MenuItemID: &o.item.ID, Quantity: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.payments.Create(ctx, o.staff.AccessToken, session.ID, "same-key", domain.Input{Method: "cash", PayAll: true}); err != nil {
		t.Fatal("key must be scoped to concrete session endpoint")
	}
	// A new application instance recovers the committed original response.
	service, err := paymentapp.NewService(o.f.service, token.Opaque{}, paymentpostgres.NewStore(o.f.pool), time.Now, 168*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := service.Create(ctx, o.staff.AccessToken, o.session.ID, "same-key", input)
	if err != nil || restarted.Payment.ID != first.Payment.ID {
		t.Fatal("replay depended on process memory")
	}
}

func TestPaymentInvalidInputAndCrossSession(t *testing.T) {
	o := setupPayment(t)
	line := o.add(t, 3)
	base := map[string]any{"order_item_id": line.ID, "quantity": 1}
	for _, body := range []any{
		map[string]any{"method": "cash"}, map[string]any{"method": "card", "pay_all": false},
		map[string]any{"method": "cash", "items": []any{}}, map[string]any{"method": "cash", "items": nil},
		map[string]any{"method": "cash", "pay_all": nil}, map[string]any{"method": "other", "pay_all": true},
		map[string]any{"method": "cash", "pay_all": true, "items": []any{}},
		map[string]any{"method": "cash", "items": []any{base}, "amount_cents": 1},
		map[string]any{"method": "cash", "items": []any{map[string]any{"order_item_id": line.ID, "quantity": 1, "price": 1}}},
		map[string]any{"method": "cash", "items": []any{base, base}},
		map[string]any{"method": "cash", "items": []any{map[string]any{"order_item_id": line.ID, "quantity": 0}}},
		map[string]any{"method": "cash", "items": []any{map[string]any{"order_item_id": line.ID, "quantity": -1}}},
		map[string]any{"method": "cash", "items": []any{map[string]any{"order_item_id": line.ID, "quantity": 1.5}}},
		map[string]any{"method": "cash", "items": []any{map[string]any{"order_item_id": "bad", "quantity": 1}}},
	} {
		if res := paymentRequest(t, o.f.handler, "POST", o.path(), o.staff.AccessToken, "valid-key", body); res.Code != 400 {
			t.Fatalf("invalid input returned %d: %s", res.Code, res.Body)
		}
	}
	for _, key := range []string{"", "has space", "has,comma", strings.Repeat("x", 129)} {
		if res := paymentRequest(t, o.f.handler, "POST", o.path(), o.staff.AccessToken, key, map[string]any{"method": "cash", "pay_all": true}); res.Code != 400 {
			t.Fatal("invalid key accepted")
		}
	}
	for _, query := range []string{"?limit=0", "?limit=101", "?offset=-1", "?offset=10001", "?offset=", "?limit=1&limit=2", "?unknown=1"} {
		if res := paymentRequest(t, o.f.handler, "GET", o.path()+query, o.staff.AccessToken, "", nil); res.Code != 400 {
			t.Fatal("invalid history filter accepted")
		}
	}
	missing := domain.Input{Method: "cash", Items: []domain.Selection{{OrderItemID: uuid.NewString(), Quantity: 1}}}
	if _, err := o.payments.Create(context.Background(), o.staff.AccessToken, o.session.ID, "missing", missing); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("missing order item must return 404")
	}
	excess := domain.Input{Method: "cash", Items: []domain.Selection{{OrderItemID: line.ID, Quantity: 4}}}
	if _, err := o.payments.Create(context.Background(), o.staff.AccessToken, o.session.ID, "excess", excess); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("overpayment accepted")
	}
	table, err := o.dining.CreateTable(context.Background(), o.root.AccessToken, "T2")
	if err != nil {
		t.Fatal(err)
	}
	other, err := o.dining.OpenSession(context.Background(), o.staff.AccessToken, table.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.payments.Create(context.Background(), o.staff.AccessToken, other.ID, "cross-session",
		domain.Input{Method: "card", Items: []domain.Selection{{OrderItemID: line.ID, Quantity: 1}}}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("paid another session's item")
	}
	o.create(t, "valid-key", domain.Input{Method: "cash", PayAll: true}) // Validation failures must not consume this key.
}

func TestPaymentFreeCancelledAndEmptySessions(t *testing.T) {
	o := setupPayment(t)
	ctx := context.Background()
	if _, err := o.payments.Create(ctx, o.staff.AccessToken, o.session.ID, "empty", domain.Input{Method: "cash", PayAll: true}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("empty payment accepted")
	}
	zero := int64(0)
	if _, err := o.menu.UpdateItem(ctx, o.root.AccessToken, o.item.ID, menu.ItemPatch{PriceCents: &zero}); err != nil {
		t.Fatal(err)
	}
	free := o.add(t, 2)
	if _, err := o.dining.CancelItem(ctx, o.root.AccessToken, o.session.ID, free.ID, dining.CancelInput{Quantity: 1, Reason: "Cancel one"}); err != nil {
		t.Fatal(err)
	}
	receipt := o.create(t, "free", domain.Input{Method: "card", PayAll: true})
	if receipt.Payment.AmountCents != 0 || receipt.Payment.Allocations[0].Quantity != 1 || !receipt.Remaining.CanClose {
		t.Fatal("zero total did not settle free units correctly")
	}
	if _, err := o.payments.Create(ctx, o.staff.AccessToken, o.session.ID, "free-new", domain.Input{Method: "card", PayAll: true}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("already settled session accepted empty payment")
	}
	if _, err := o.dining.CloseSession(ctx, o.staff.AccessToken, o.session.ID); err != nil {
		t.Fatal(err)
	}
}

func TestPaymentAtomicRollbackAndKeyRetry(t *testing.T) {
	o := setupPayment(t)
	o.add(t, 3)
	ctx := context.Background()
	if _, err := o.f.pool.Exec(ctx, `ALTER TABLE audit_logs ADD CONSTRAINT reject_payment CHECK (action<>'payment.created') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	input := domain.Input{Method: "cash", PayAll: true}
	if _, err := o.payments.Create(ctx, o.staff.AccessToken, o.session.ID, "retry-after-error", input); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("ignored failed audit")
	}
	for _, table := range []string{"payments", "payment_allocations", "idempotency_keys"} {
		var count int
		if err := o.f.pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
			t.Fatal("rollback left partial payment/key")
		}
	}
	detail, err := o.dining.GetSession(ctx, o.staff.AccessToken, o.session.ID)
	if err != nil || detail.Totals.PaidQty != 0 || detail.Totals.RemainingQty != 3 {
		t.Fatal("failed payment changed paid units")
	}
	if _, err := o.f.pool.Exec(ctx, `ALTER TABLE audit_logs DROP CONSTRAINT reject_payment`); err != nil {
		t.Fatal(err)
	}
	o.create(t, "retry-after-error", input)
}

func TestConcurrentPaymentsAndIdempotency(t *testing.T) {
	for _, mode := range []string{"same-key", "different-keys", "changed-payload"} {
		t.Run(mode, func(t *testing.T) {
			o := setupPayment(t)
			line := o.add(t, 1)
			start := make(chan struct{})
			type outcome struct {
				receipt domain.Receipt
				err     error
			}
			results := make(chan outcome, 2)
			var workers sync.WaitGroup
			for n := range 2 {
				workers.Go(func() {
					<-start
					key := "concurrent"
					input := domain.Input{Method: "cash", Items: []domain.Selection{{OrderItemID: line.ID, Quantity: 1}}}
					if mode == "different-keys" {
						key += string(rune('a' + n))
					}
					if mode == "changed-payload" && n == 1 {
						input.Method = "card"
					}
					r, err := o.payments.Create(context.Background(), o.staff.AccessToken, o.session.ID, key, input)
					results <- outcome{r, err}
				})
			}
			close(start)
			workers.Wait()
			close(results)
			success, conflicts := 0, 0
			paymentID := ""
			for result := range results {
				if result.err == nil {
					success++
					if paymentID != "" && paymentID != result.receipt.Payment.ID {
						t.Fatal("created duplicate payment")
					}
					paymentID = result.receipt.Payment.ID
				} else if errors.Is(result.err, domain.ErrConflict) || errors.Is(result.err, domain.ErrIdempotencyConflict) {
					conflicts++
				} else {
					t.Fatal(result.err)
				}
			}
			if mode == "same-key" {
				if success != 2 || conflicts != 0 {
					t.Fatal("same key did not replay concurrent result")
				}
			} else if success != 1 || conflicts != 1 {
				t.Fatal("final unit had multiple winners")
			}
			for _, table := range []string{"payments", "payment_allocations", "idempotency_keys"} {
				var count int
				if err := o.f.pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 1 {
					t.Fatal("concurrency produced duplicate ledger/key")
				}
			}
			var audits int
			if err := o.f.pool.QueryRow(context.Background(), "SELECT count(*) FROM audit_logs WHERE action='payment.created'").Scan(&audits); err != nil || audits != 1 {
				t.Fatal("replay duplicated audit")
			}
		})
	}
}

func TestPaymentDeferredCommitFailureRollsBackReceiptAndLedger(t *testing.T) {
	o := setupPayment(t)
	o.add(t, 1)
	ctx := context.Background()
	if _, err := o.f.pool.Exec(ctx, `CREATE FUNCTION reject_payment_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'fixture-only failure' USING ERRCODE='23514'; END; $$;
		CREATE CONSTRAINT TRIGGER reject_payment_commit AFTER INSERT ON payments
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_payment_commit()`); err != nil {
		t.Fatal(err)
	}
	input := domain.Input{Method: "cash", PayAll: true}
	if _, err := o.payments.Create(ctx, o.staff.AccessToken, o.session.ID, "retry-commit", input); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("commit failure returned success")
	}
	for _, table := range []string{"payments", "payment_allocations", "idempotency_keys"} {
		var count int
		if err := o.f.pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
			t.Fatal("commit failure left persisted state")
		}
	}
	var audits int
	if err := o.f.pool.QueryRow(ctx, "SELECT count(*) FROM audit_logs WHERE action='payment.created'").Scan(&audits); err != nil || audits != 0 {
		t.Fatal("commit failure left audit")
	}
	if _, err := o.f.pool.Exec(ctx, "DROP TRIGGER reject_payment_commit ON payments"); err != nil {
		t.Fatal(err)
	}
	o.create(t, "retry-commit", input)
}

func TestPaymentCancellationAndCloseRaces(t *testing.T) {
	for _, mode := range []string{"cancel", "close"} {
		t.Run(mode, func(t *testing.T) {
			o := setupPayment(t)
			line := o.add(t, 1)
			start := make(chan struct{})
			results := make(chan error, 2)
			var workers sync.WaitGroup
			workers.Go(func() {
				<-start
				_, err := o.payments.Create(context.Background(), o.staff.AccessToken, o.session.ID, "race", domain.Input{Method: "cash", PayAll: true})
				results <- err
			})
			workers.Go(func() {
				<-start
				var err error
				if mode == "cancel" {
					_, err = o.dining.CancelItem(context.Background(), o.root.AccessToken, o.session.ID, line.ID, dining.CancelInput{Quantity: 1, Reason: "Concurrent"})
				} else {
					_, err = o.dining.CloseSession(context.Background(), o.root.AccessToken, o.session.ID)
				}
				results <- err
			})
			close(start)
			workers.Wait()
			close(results)
			success := 0
			for err := range results {
				if err == nil {
					success++
				} else if !errors.Is(err, domain.ErrConflict) && !errors.Is(err, dining.ErrConflict) {
					t.Fatal(err)
				}
			}
			if mode == "cancel" && success != 1 {
				t.Fatal("cancel and pay both claimed unit")
			}
			if mode == "close" && success < 1 {
				t.Fatal("payment/close made no progress")
			}
			detail, err := o.dining.GetSession(context.Background(), o.staff.AccessToken, o.session.ID)
			if err != nil || detail.Totals.RemainingQty != 0 || detail.Totals.PaidQty+detail.Totals.CancelledQty != 1 {
				t.Fatal("race corrupted quantities")
			}
		})
	}
}

func TestPaymentRetentionExpiryAndIncompleteReservation(t *testing.T) {
	o := setupPayment(t)
	line := o.add(t, 3)
	ctx := context.Background()
	input := domain.Input{Method: "cash", Items: []domain.Selection{{OrderItemID: line.ID, Quantity: 1}}}
	first := o.create(t, "expires", input)
	var valid bool
	if err := o.f.pool.QueryRow(ctx, `SELECT expires_at>=created_at+interval '168 hours' FROM idempotency_keys WHERE key='expires'`).Scan(&valid); err != nil || !valid {
		t.Fatal("retention too short")
	}
	// Fixture-only advancing both timestamps preserves the minimum retention CHECK.
	if _, err := o.f.pool.Exec(ctx, `UPDATE idempotency_keys SET created_at=created_at-interval '8 days',expires_at=expires_at-interval '8 days' WHERE key='expires'`); err != nil {
		t.Fatal(err)
	}
	second := o.create(t, "expires", input)
	if first.Payment.ID == second.Payment.ID {
		t.Fatal("expired key did not allow a new operation")
	}
	_, err := o.f.pool.Exec(ctx, `INSERT INTO idempotency_keys (actor_id,endpoint,key,request_hash,expires_at)
		VALUES ($1,'test','incomplete',$2,clock_timestamp()+interval '24 hours')`, o.root.User.ID, make([]byte, 32))
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatal("committed incomplete idempotency reservation")
	}
}

func TestPaymentAuthBeforeKeyBodyAndHistory(t *testing.T) {
	o := setupPayment(t)
	if res := paymentRequest(t, o.f.handler, "POST", "/sessions/bad/payments", "", "", map[string]any{"bad": 1}); res.Code != 401 {
		t.Fatal("input validation ran before auth")
	}
	if _, err := o.f.pool.Exec(context.Background(), "UPDATE users SET must_change_password=true WHERE id=$1", o.staff.User.ID); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"POST", "GET"} {
		if res := paymentRequest(t, o.f.handler, method, "/sessions/bad/payments", o.staff.AccessToken, "", nil); res.Code != 403 {
			t.Fatal("forced password change bypass")
		}
	}
	if _, err := o.payments.Create(context.Background(), o.staff.AccessToken, "bad", "", domain.Input{}); !errors.Is(err, auth.ErrPasswordChangeRequired) {
		t.Fatal("application did not enforce password change")
	}
}
