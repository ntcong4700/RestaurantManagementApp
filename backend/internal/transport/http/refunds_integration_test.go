package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

func refundPath(paymentID string) string { return "/payments/" + paymentID + "/refunds" }
func createRefund(t *testing.T, o *paymentFixture, paymentID, key string, input domain.RefundInput) domain.RefundReceipt {
	t.Helper()
	receipt, err := o.payments.CreateRefund(context.Background(), o.root.AccessToken, paymentID, key, input)
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}

func TestRefundPartialFullHistoryAndNoReopenedDebt(t *testing.T) {
	o := setupPayment(t)
	ctx := context.Background()
	o.add(t, 3)
	originalPayment := o.create(t, "payment", domain.Input{Method: "cash", PayAll: true})
	p := originalPayment.Payment
	payload := map[string]any{"reason": "  Customer changed order  ", "items": []map[string]any{{"payment_allocation_id": p.Allocations[0].ID, "quantity": 1}}}
	firstResponse := paymentRequest(t, o.f.handler, "POST", refundPath(p.ID), o.root.AccessToken, "refund-first", payload)
	first := decodeMenu[domain.RefundReceipt](t, firstResponse, 201)
	if first.Refund.AmountCents != 1299 || first.Refund.CollectedBy != o.staff.User.ID || first.Refund.ProcessedBy != o.root.User.ID ||
		first.Refund.Reason != "Customer changed order" || first.Refundable.Quantity != 2 || first.Refundable.AmountCents != 2598 {
		t.Fatal("partial refund incorrect")
	}
	replay := paymentRequest(t, o.f.handler, "POST", refundPath(p.ID), o.root.AccessToken, "refund-first", payload)
	decodeMenu[domain.RefundReceipt](t, replay, 201)
	if !bytes.Equal(firstResponse.Body.Bytes(), replay.Body.Bytes()) || firstResponse.Header().Get("X-Request-ID") == replay.Header().Get("X-Request-ID") {
		t.Fatal("replay body or request ID incorrect")
	}
	detail, err := o.dining.GetSession(ctx, o.root.AccessToken, o.session.ID)
	if err != nil || detail.Status != "open" || detail.Totals.PaidQty != 3 || detail.Totals.RemainingQty != 0 || detail.Totals.PaidCents != 3897 {
		t.Fatal("refund reopened dining debt")
	}
	if _, err := o.dining.CancelItem(ctx, o.root.AccessToken, o.session.ID, p.Allocations[0].OrderItemID, dining.CancelInput{Quantity: 1, Reason: "Refunded"}); !errors.Is(err, dining.ErrConflict) {
		t.Fatal("refunded paid unit became cancellable")
	}
	if _, err := o.dining.AddItem(ctx, o.staff.AccessToken, o.session.ID, dining.AddItemInput{MenuItemID: &o.item.ID, Quantity: 1}); !errors.Is(err, dining.ErrConflict) {
		t.Fatal("refund made fully-paid session accept more order")
	}
	if _, err := o.dining.CloseSession(ctx, o.staff.AccessToken, o.session.ID); err != nil {
		t.Fatal(err)
	}
	next, err := o.dining.OpenSession(ctx, o.root.AccessToken, o.session.Table.ID)
	if err != nil {
		t.Fatal(err)
	}
	price := int64(2599)
	if _, err := o.menu.UpdateItem(ctx, o.root.AccessToken, o.item.ID, menu.ItemPatch{PriceCents: &price}); err != nil {
		t.Fatal(err)
	}
	// A disabled original collector does not prevent root refunding the record.
	if _, err := o.f.pool.Exec(ctx, "UPDATE users SET status='disabled',disabled_at=now() WHERE id=$1", o.staff.User.ID); err != nil {
		t.Fatal(err)
	}
	last := createRefund(t, o, p.ID, "refund-rest", domain.RefundInput{Reason: "Rest", RefundAll: true})
	if last.Refund.AmountCents != 2598 || last.Refundable.Quantity != 0 || last.Refundable.AmountCents != 0 || last.Refund.Allocations[0].UnitPriceCents != 1299 {
		t.Fatal("full refund did not use original snapshot")
	}
	old, err := o.dining.GetSession(ctx, o.root.AccessToken, o.session.ID)
	if err != nil || old.Status != "closed" || old.Table.Status != "occupied" || old.Table.CurrentSessionID == nil || *old.Table.CurrentSessionID != next.ID {
		t.Fatal("refund changed closed session or new serving session")
	}
	page := decodeMenu[domain.RefundPage](t, paymentRequest(t, o.f.handler, "GET", refundPath(p.ID)+"?limit=1&offset=1", o.root.AccessToken, "", nil), 200)
	if page.Total != 2 || len(page.Items) != 1 || page.Refundable.Quantity != 0 {
		t.Fatal("history pagination/capacity incorrect")
	}
	empty := decodeMenu[domain.RefundPage](t, paymentRequest(t, o.f.handler, "GET", refundPath(p.ID)+"?offset=100", o.root.AccessToken, "", nil), 200)
	if empty.Total != 2 || empty.Items == nil || len(empty.Items) != 0 {
		t.Fatal("empty history page lost total")
	}
	laterReplay := paymentRequest(t, o.f.handler, "POST", refundPath(p.ID), o.root.AccessToken, "refund-first", payload)
	decodeMenu[domain.RefundReceipt](t, laterReplay, 201)
	if !bytes.Equal(firstResponse.Body.Bytes(), laterReplay.Body.Bytes()) {
		t.Fatal("replay recalculated refundable snapshot")
	}
	if _, err := o.payments.CreateRefund(ctx, o.root.AccessToken, p.ID, "refund-too-late", domain.RefundInput{Reason: "Again", RefundAll: true}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("fully refunded payment refunded again")
	}
	// Original payment receipt and immutable ledger are not rewritten.
	var amount, qty int64
	if err := o.f.pool.QueryRow(ctx, `SELECT p.amount_cents,a.quantity FROM payments p JOIN payment_allocations a ON a.payment_id=p.id WHERE p.id=$1`, p.ID).Scan(&amount, &qty); err != nil || amount != 3897 || qty != 3 {
		t.Fatal("refund rewrote original payment")
	}
	for _, secret := range []string{"refund-first", o.root.AccessToken, o.staff.AccessToken, "Customer changed order"} {
		if strings.Contains(o.f.logs.String(), secret) {
			t.Fatal("refund logs leaked key/token/reason")
		}
	}
}

func TestRefundRootOnlyValidationMissingAndCrossPayment(t *testing.T) {
	o := setupPayment(t)
	o.add(t, 3)
	p := o.create(t, "pay-one", domain.Input{Method: "cash", Items: []domain.Selection{{OrderItemID: o.sessionItemID(t), Quantity: 1}}}).Payment
	for _, method := range []string{"GET", "POST"} {
		if res := paymentRequest(t, o.f.handler, method, "/payments/bad/refunds?unknown=1", o.staff.AccessToken, "", nil); res.Code != 403 {
			t.Fatal("staff reached refund validation")
		}
		if res := paymentRequest(t, o.f.handler, method, "/payments/bad/refunds", "", "", nil); res.Code != 401 {
			t.Fatal("refund endpoint public")
		}
	}
	selection := map[string]any{"payment_allocation_id": p.Allocations[0].ID, "quantity": 1}
	for _, body := range []any{
		map[string]any{"refund_all": true}, map[string]any{"reason": " ", "refund_all": true},
		map[string]any{"reason": "bad\nreason", "refund_all": true}, map[string]any{"reason": strings.Repeat("x", 501), "refund_all": true},
		map[string]any{"reason": "R"}, map[string]any{"reason": "R", "refund_all": false},
		map[string]any{"reason": "R", "refund_all": nil}, map[string]any{"reason": "R", "items": nil},
		map[string]any{"reason": "R", "items": []any{}}, map[string]any{"reason": "R", "refund_all": true, "items": []any{}},
		map[string]any{"reason": "R", "items": []any{selection, selection}},
		map[string]any{"reason": "R", "items": []any{map[string]any{"payment_allocation_id": p.Allocations[0].ID, "quantity": 1, "amount_cents": 1}}},
		map[string]any{"reason": "R", "items": []any{map[string]any{"payment_allocation_id": p.Allocations[0].ID, "quantity": json.RawMessage("1.0")}}},
		map[string]any{"reason": "R", "refund_all": true, "amount_cents": 1},
	} {
		if res := paymentRequest(t, o.f.handler, "POST", refundPath(p.ID), o.root.AccessToken, "valid-refund", body); res.Code != 400 {
			t.Fatalf("invalid input accepted: %d %s", res.Code, res.Body)
		}
	}
	for _, query := range []string{"?limit=0", "?limit=101", "?offset=-1", "?offset=10001", "?limit=1&limit=2", "?unknown=1"} {
		if res := paymentRequest(t, o.f.handler, "GET", refundPath(p.ID)+query, o.root.AccessToken, "", nil); res.Code != 400 {
			t.Fatal("bad refund filter accepted")
		}
	}
	if _, err := o.payments.CreateRefund(context.Background(), o.root.AccessToken, uuid.NewString(), "missing", domain.RefundInput{Reason: "R", RefundAll: true}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("missing payment must be 404")
	}
	excess := domain.RefundInput{Reason: "Excess", Items: []domain.RefundSelection{{PaymentAllocationID: p.Allocations[0].ID, Quantity: 2}}}
	if _, err := o.payments.CreateRefund(context.Background(), o.root.AccessToken, p.ID, "excess", excess); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("over-refund accepted")
	}
	other := o.create(t, "pay-rest", domain.Input{Method: "cash", PayAll: true}).Payment
	cross := domain.RefundInput{Reason: "Cross", Items: []domain.RefundSelection{{PaymentAllocationID: other.Allocations[0].ID, Quantity: 1}}}
	if _, err := o.payments.CreateRefund(context.Background(), o.root.AccessToken, p.ID, "cross", cross); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("refund used another payment allocation")
	}
	createRefund(t, o, p.ID, "valid-refund", domain.RefundInput{Reason: "Valid", RefundAll: true})
}

func (o *paymentFixture) sessionItemID(t *testing.T) string {
	t.Helper()
	s, err := o.dining.GetSession(context.Background(), o.root.AccessToken, o.session.ID)
	if err != nil || len(s.Items) != 1 {
		t.Fatal("expected one fixture line")
	}
	return s.Items[0].ID
}

func TestRefundCanonicalIdempotencyRestartExpiryAndPaymentScope(t *testing.T) {
	o := setupPayment(t)
	o.add(t, 3)
	o.add(t, 3)
	original, err := o.payments.Create(context.Background(), o.root.AccessToken, o.session.ID, "shared-key", domain.Input{Method: "cash", PayAll: true})
	if err != nil {
		t.Fatal(err)
	}
	p := original.Payment
	input := domain.RefundInput{Reason: "  Refund reason  ", Items: []domain.RefundSelection{
		{PaymentAllocationID: p.Allocations[1].ID, Quantity: 1}, {PaymentAllocationID: strings.ToUpper(p.Allocations[0].ID), Quantity: 1}}}
	first := createRefund(t, o, p.ID, "shared-key", input) // Same key as payment, different concrete endpoint.
	paymentReplay, err := o.payments.Create(context.Background(), o.root.AccessToken, o.session.ID, "shared-key", domain.Input{Method: "cash", PayAll: true})
	if err != nil || paymentReplay.Payment.ID != p.ID || paymentReplay.Remaining.Quantity != 0 {
		t.Fatal("refund changed original payment cache")
	}
	input.Reason = "Refund reason"
	input.Items[0], input.Items[1] = input.Items[1], input.Items[0]
	service, err := paymentapp.NewService(o.f.service, token.Opaque{}, paymentpostgres.NewStore(o.f.pool), func() time.Time { return o.f.now }, 168*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := service.CreateRefund(context.Background(), o.root.AccessToken, p.ID, "shared-key", input)
	if err != nil || replay.Refund.ID != first.Refund.ID {
		t.Fatal("replay depended on order, reason whitespace, or process memory")
	}
	input.Reason = "Different"
	if _, err := service.CreateRefund(context.Background(), o.root.AccessToken, p.ID, "shared-key", input); !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatal("changed reason did not conflict")
	}
	if _, err := o.f.pool.Exec(context.Background(), `UPDATE idempotency_keys SET created_at=created_at-interval '8 days',expires_at=expires_at-interval '8 days' WHERE refund_id=$1`, first.Refund.ID); err != nil {
		t.Fatal(err)
	}
	second := createRefund(t, o, p.ID, "shared-key", input)
	if second.Refund.ID == first.Refund.ID {
		t.Fatal("expired refund key did not allow a new operation")
	}
	if err := o.f.service.Logout(context.Background(), o.root.AccessToken); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateRefund(context.Background(), o.root.AccessToken, p.ID, "shared-key", input); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("revoked root replayed refund")
	}
}

func TestRefundFreeUnitsAndSameTimeActorAuthorization(t *testing.T) {
	o := setupPayment(t)
	ctx := context.Background()
	zero := int64(0)
	if _, err := o.menu.UpdateItem(ctx, o.root.AccessToken, o.item.ID, menu.ItemPatch{PriceCents: &zero}); err != nil {
		t.Fatal(err)
	}
	o.add(t, 1)
	p := o.create(t, "free", domain.Input{Method: "cash", PayAll: true}).Payment
	r := createRefund(t, o, p.ID, "free-refund", domain.RefundInput{Reason: "Free unit", RefundAll: true})
	if r.Refund.AmountCents != 0 || r.Refund.Allocations[0].Quantity != 1 || r.Refundable.Quantity != 0 {
		t.Fatal("zero-price refund mishandled units")
	}
	if _, err := o.dining.CloseSession(ctx, o.root.AccessToken, o.session.ID); err != nil {
		t.Fatal("refunded free unit blocked closing")
	}
	if _, err := o.f.pool.Exec(ctx, "UPDATE users SET must_change_password=true WHERE id=$1", o.root.User.ID); err != nil {
		t.Fatal(err)
	}
	if res := paymentRequest(t, o.f.handler, "POST", "/payments/bad/refunds", o.root.AccessToken, "", nil); res.Code != 403 {
		t.Fatal("forced password change bypassed refund guard")
	}
}

func TestRefundAdapterRechecksRootActor(t *testing.T) {
	o := setupPayment(t)
	ctx := context.Background()
	principal, err := o.f.service.Authenticate(ctx, o.staff.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := (token.Opaque{}).Digest(o.staff.AccessToken, "a")
	if err != nil {
		t.Fatal(err)
	}
	actor := auth.Actor{UserID: principal.User.ID, SessionID: principal.SessionID, AccessHash: hash}
	store := paymentpostgres.NewStore(o.f.pool)
	if _, err := store.CreateRefund(ctx, actor, uuid.NewString(), "valid", domain.RefundInput{}, o.f.now, 168*time.Hour); !errors.Is(err, auth.ErrForbidden) {
		t.Fatal("adapter allowed staff through root-only transaction")
	}
	if _, err := store.ListRefunds(ctx, actor, uuid.NewString(), domain.Filter{Limit: 20}, o.f.now); !errors.Is(err, auth.ErrForbidden) {
		t.Fatal("adapter allowed staff to read refund history")
	}
}

func TestRefundRollbackAfterAuditOrDeferredCommitFailure(t *testing.T) {
	for _, mode := range []string{"audit", "commit"} {
		t.Run(mode, func(t *testing.T) {
			o := setupPayment(t)
			o.add(t, 1)
			p := o.create(t, "pay", domain.Input{Method: "cash", PayAll: true}).Payment
			ctx := context.Background()
			sql := `ALTER TABLE audit_logs ADD CONSTRAINT reject_refund CHECK (action<>'refund.created') NOT VALID`
			if mode == "commit" {
				sql = `CREATE FUNCTION reject_refund_commit() RETURNS trigger LANGUAGE plpgsql AS $$
				BEGIN RAISE EXCEPTION 'fixture-only failure' USING ERRCODE='23514'; END; $$;
				CREATE CONSTRAINT TRIGGER reject_refund_commit AFTER INSERT ON refunds
				DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_refund_commit()`
			}
			if _, err := o.f.pool.Exec(ctx, sql); err != nil {
				t.Fatal(err)
			}
			input := domain.RefundInput{Reason: "Rollback", RefundAll: true}
			if _, err := o.payments.CreateRefund(ctx, o.root.AccessToken, p.ID, "retry-refund", input); !errors.Is(err, domain.ErrUnavailable) {
				t.Fatal("refund ignored failure")
			}
			for _, table := range []string{"refunds", "refund_allocations"} {
				var count int
				if err := o.f.pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
					t.Fatal("rollback left partial refund")
				}
			}
			var count int
			if err := o.f.pool.QueryRow(ctx, "SELECT count(*) FROM idempotency_keys WHERE key='retry-refund'").Scan(&count); err != nil || count != 0 {
				t.Fatal("failed refund consumed key")
			}
			if err := o.f.pool.QueryRow(ctx, "SELECT count(*) FROM audit_logs WHERE action='refund.created'").Scan(&count); err != nil || count != 0 {
				t.Fatal("failed refund left audit")
			}
			drop := `ALTER TABLE audit_logs DROP CONSTRAINT reject_refund`
			if mode == "commit" {
				drop = `DROP TRIGGER reject_refund_commit ON refunds`
			}
			if _, err := o.f.pool.Exec(ctx, drop); err != nil {
				t.Fatal(err)
			}
			createRefund(t, o, p.ID, "retry-refund", input)
		})
	}
}

func TestConcurrentRefundsIdempotencyAndFinalUnit(t *testing.T) {
	for _, mode := range []string{"same-key", "different-keys", "changed-reason"} {
		t.Run(mode, func(t *testing.T) {
			o := setupPayment(t)
			o.add(t, 1)
			p := o.create(t, "payment", domain.Input{Method: "cash", PayAll: true}).Payment
			start := make(chan struct{})
			type outcome struct {
				r   domain.RefundReceipt
				err error
			}
			results := make(chan outcome, 2)
			var workers sync.WaitGroup
			for n := range 2 {
				workers.Go(func() {
					<-start
					key := "refund-race"
					input := domain.RefundInput{Reason: "Race", RefundAll: true}
					if mode == "different-keys" {
						key += string(rune('a' + n))
					}
					if mode == "changed-reason" && n == 1 {
						input.Reason = "Changed"
					}
					r, err := o.payments.CreateRefund(context.Background(), o.root.AccessToken, p.ID, key, input)
					results <- outcome{r, err}
				})
			}
			close(start)
			workers.Wait()
			close(results)
			success, conflict := 0, 0
			refundID := ""
			for result := range results {
				if result.err == nil {
					success++
					if refundID != "" && refundID != result.r.Refund.ID {
						t.Fatal("created duplicate refund")
					}
					refundID = result.r.Refund.ID
				} else if errors.Is(result.err, domain.ErrConflict) || errors.Is(result.err, domain.ErrIdempotencyConflict) {
					conflict++
				} else {
					t.Fatal(result.err)
				}
			}
			if mode == "same-key" {
				if success != 2 || conflict != 0 {
					t.Fatal("concurrent same key did not replay")
				}
			} else if success != 1 || conflict != 1 {
				t.Fatal("refund final unit had multiple winners")
			}
			for _, table := range []string{"refunds", "refund_allocations"} {
				var count int
				if err := o.f.pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 1 {
					t.Fatal("concurrency duplicated refund ledger")
				}
			}
			var count int
			if err := o.f.pool.QueryRow(context.Background(), "SELECT count(*) FROM audit_logs WHERE action='refund.created'").Scan(&count); err != nil || count != 1 {
				t.Fatal("replay duplicated refund audit")
			}
		})
	}
}

func TestRefundPaymentCancellationAndCloseRaces(t *testing.T) {
	for _, mode := range []string{"pay", "cancel", "close"} {
		t.Run(mode, func(t *testing.T) {
			o := setupPayment(t)
			quantity := int64(2)
			if mode == "close" {
				quantity = 1
			}
			line := o.add(t, quantity)
			p := o.create(t, "one", domain.Input{Method: "cash", Items: []domain.Selection{{OrderItemID: line.ID, Quantity: 1}}}).Payment
			start := make(chan struct{})
			results := make(chan error, 2)
			var workers sync.WaitGroup
			workers.Go(func() {
				<-start
				_, err := o.payments.CreateRefund(context.Background(), o.root.AccessToken, p.ID, "refund", domain.RefundInput{Reason: "Race", RefundAll: true})
				results <- err
			})
			workers.Go(func() {
				<-start
				var err error
				switch mode {
				case "pay":
					_, err = o.payments.Create(context.Background(), o.staff.AccessToken, o.session.ID, "rest", domain.Input{Method: "card", PayAll: true})
				case "cancel":
					_, err = o.dining.CancelItem(context.Background(), o.root.AccessToken, o.session.ID, line.ID, dining.CancelInput{Quantity: 1, Reason: "Remaining"})
				case "close":
					_, err = o.dining.CloseSession(context.Background(), o.staff.AccessToken, o.session.ID)
				}
				results <- err
			})
			close(start)
			workers.Wait()
			close(results)
			for err := range results {
				if err != nil {
					t.Fatal(err)
				}
			}
			detail, err := o.dining.GetSession(context.Background(), o.root.AccessToken, o.session.ID)
			if err != nil || detail.Totals.RemainingQty != 0 || detail.Totals.PaidQty < 1 {
				t.Fatal("refund race changed dining quantities")
			}
			if mode == "close" && detail.Status != "closed" {
				t.Fatal("refund blocked valid closing")
			}
		})
	}
}

func TestRefundDatabaseConstraintsAndHistory(t *testing.T) {
	o := setupPayment(t)
	o.add(t, 2)
	ctx := context.Background()
	p := o.create(t, "payment", domain.Input{Method: "cash", PayAll: true}).Payment
	reject := func(amount, quantity, allocationAmount int64) {
		t.Helper()
		tx, err := o.f.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		refundID := uuid.NewString()
		_, err = tx.Exec(ctx, `INSERT INTO refunds (id,payment_id,processed_by,reason,amount_cents) VALUES ($1,$2,$3,'Fixture',$4)`, refundID, p.ID, o.root.User.ID, amount)
		if err == nil && quantity != 0 {
			_, err = tx.Exec(ctx, `INSERT INTO refund_allocations (id,refund_id,payment_allocation_id,quantity,amount_cents)
				VALUES ($1,$2,$3,$4,$5)`, uuid.NewString(), refundID, p.Allocations[0].ID, quantity, allocationAmount)
		}
		if err == nil {
			err = tx.Commit(ctx)
		}
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("expected DB constraint rejection, got %v", err)
		}
	}
	reject(0, 0, 0)       // Header cannot commit without entries.
	reject(100, 1, 100)   // Client price must not replace original allocation price.
	reject(1299, 3, 3897) // Too many units.
	reject(1, 1, 1299)    // Header must match allocation sum at commit.
	r := createRefund(t, o, p.ID, "real-refund", domain.RefundInput{Reason: "Refund", RefundAll: true})
	for _, sql := range []string{"DELETE FROM refunds WHERE id=$1", "UPDATE refunds SET reason='Changed' WHERE id=$1"} {
		_, err := o.f.pool.Exec(ctx, sql, r.Refund.ID)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatal("refund history mutable")
		}
	}
	_, err := o.f.pool.Exec(ctx, "DELETE FROM refund_allocations WHERE refund_id=$1", r.Refund.ID)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatal("refund allocation history mutable")
	}
}
