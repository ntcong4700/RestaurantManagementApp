package migration

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	payment "restaurant-management-app/internal/payments/domain"
	"restaurant-management-app/internal/testutil"
	"restaurant-management-app/migrations"
)

func TestMigrationLifecycle(t *testing.T) {
	pool, dsn := testutil.Postgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runner, err := New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	// Simulate upgrading an existing version-1 installation with real data.
	if _, err := runner.provider.UpByOne(ctx); err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, username, password_hash, role)
		VALUES ($1, 'existing_staff', 'test-hash', 'staff')`, id); err != nil {
		t.Fatal(err)
	}
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if err := runner.Up(ctx); err != nil {
		t.Fatalf("second up must be a no-op: %v", err)
	}
	status, err := runner.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(status) != len(migrations.Versions()) {
		t.Fatalf("unexpected migration status: %+v", status)
	}
	for _, row := range status {
		if row.State != "applied" {
			t.Fatalf("migration not applied: %+v", row)
		}
	}
	var username string
	if err := pool.QueryRow(ctx, "SELECT username FROM users WHERE id=$1", id).Scan(&username); err != nil || username != "existing_staff" {
		t.Fatal("upgrade did not preserve existing data")
	}
	for range status {
		if err := runner.Down(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var table *string
	if err := pool.QueryRow(ctx, "SELECT to_regclass('users')::text").Scan(&table); err != nil || table != nil {
		t.Fatal("down did not remove the users table")
	}
	if err := runner.Up(ctx); err != nil {
		t.Fatalf("up after complete rollback: %v", err)
	}
}

func TestSchemaConstraints(t *testing.T) {
	pool, dsn := testutil.Postgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runner, err := New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	root, staff := uuid.NewString(), uuid.NewString()
	for _, row := range []struct{ id, username, role string }{{root, "owner", "root"}, {staff, "employee", "staff"}} {
		if _, err := pool.Exec(ctx, `INSERT INTO users (id, username, password_hash, role)
			VALUES ($1, $2, 'test-hash', $3)`, row.id, row.username, row.role); err != nil {
			t.Fatal(err)
		}
	}
	reject := func(name, code, sql string, args ...any) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			_, err := pool.Exec(ctx, sql, args...)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != code {
				t.Fatalf("expected PostgreSQL error %s, got %v", code, err)
			}
		})
	}
	reject("second root", "23505", `INSERT INTO users (id,username,password_hash,role) VALUES ($1,'other_owner','hash','root')`, uuid.NewString())
	reject("case insensitive username", "23505", `INSERT INTO users (id,username,password_hash,role) VALUES ($1,'EMPLOYEE','hash','staff')`, uuid.NewString())
	reject("invalid role", "23514", `INSERT INTO users (id,username,password_hash,role) VALUES ($1,'wrong_role','hash','admin')`, uuid.NewString())
	reject("blank username", "23514", `INSERT INTO users (id,username,password_hash,role) VALUES ($1,' ','hash','staff')`, uuid.NewString())
	reject("blank hash", "23514", `INSERT INTO users (id,username,password_hash,role) VALUES ($1,'blank_hash',' ','staff')`, uuid.NewString())
	reject("disabled without timestamp", "23514", `UPDATE users SET status='disabled' WHERE id=$1`, staff)
	reject("disable root", "23514", `UPDATE users SET status='disabled',disabled_at=now() WHERE id=$1`, root)
	if _, err := pool.Exec(ctx, `UPDATE users SET status='disabled',disabled_at=now() WHERE id=$1`, staff); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET status='active',disabled_at=NULL WHERE id=$1`, staff); err != nil {
		t.Fatal(err)
	}
	session := uuid.NewString()
	hash := []byte(strings.Repeat("x", 32))
	if _, err := pool.Exec(ctx, `INSERT INTO auth_sessions (id,user_id,refresh_token_hash,expires_at)
		VALUES ($1,$2,$3,now()+interval '1 hour')`, session, staff, hash); err != nil {
		t.Fatal(err)
	}
	reject("duplicate refresh hash", "23505", `INSERT INTO auth_sessions (id,user_id,refresh_token_hash,expires_at)
		VALUES ($1,$2,$3,now()+interval '1 hour')`, uuid.NewString(), staff, hash)
	reject("short refresh hash", "23514", `INSERT INTO auth_sessions (id,user_id,refresh_token_hash,expires_at)
		VALUES ($1,$2,$3,now()+interval '1 hour')`, uuid.NewString(), staff, []byte("short"))
	reject("invalid expiration", "23514", `INSERT INTO auth_sessions (id,user_id,refresh_token_hash,expires_at)
		VALUES ($1,$2,$3,now()-interval '1 hour')`, uuid.NewString(), staff, []byte(strings.Repeat("y", 32)))
	reject("session protects user history", "23503", `DELETE FROM users WHERE id=$1`, staff)
	if _, err := pool.Exec(ctx, `INSERT INTO audit_logs (id,actor_id,action,entity_type,entity_id)
		VALUES ($1,$2,'test.action','user',$2)`, uuid.NewString(), root); err != nil {
		t.Fatal(err)
	}
	reject("audit protects actor history", "23503", `DELETE FROM users WHERE id=$1`, root)
	reject("audit metadata must be object", "23514", `INSERT INTO audit_logs (id,actor_id,action,entity_type,metadata)
		VALUES ($1,$2,'test.action','user','[]')`, uuid.NewString(), root)
	reject("short access hash", "23514", `INSERT INTO auth_sessions
		(id,user_id,refresh_token_hash,access_token_hash,expires_at,access_expires_at)
		VALUES ($1,$2,$3,$4,now()+interval '1 day',now()+interval '1 hour')`,
		uuid.NewString(), staff, []byte(strings.Repeat("a", 32)), []byte("short"))
	reject("access expiry exceeds refresh", "23514", `INSERT INTO auth_sessions
		(id,user_id,refresh_token_hash,access_token_hash,expires_at,access_expires_at)
		VALUES ($1,$2,$3,$4,now()+interval '1 hour',now()+interval '1 day')`,
		uuid.NewString(), staff, []byte(strings.Repeat("b", 32)), []byte(strings.Repeat("c", 32)))
}

func TestAccessMigrationRevokesLegacySessions(t *testing.T) {
	pool, dsn := testutil.Postgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runner, err := New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	if _, err := runner.provider.UpTo(ctx, 2); err != nil {
		t.Fatal(err)
	}
	userID := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id,username,password_hash,role)
		VALUES ($1,'legacy_staff','test-hash','staff')`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO auth_sessions (id,user_id,refresh_token_hash,expires_at)
		VALUES ($1,$2,$3,now()+interval '1 day')`, uuid.NewString(), userID, []byte(strings.Repeat("x", 32))); err != nil {
		t.Fatal(err)
	}
	if _, err := runner.provider.UpTo(ctx, 3); err != nil {
		t.Fatal(err)
	}
	var revoked bool
	if err := pool.QueryRow(ctx, "SELECT revoked_at IS NOT NULL FROM auth_sessions WHERE user_id=$1", userID).Scan(&revoked); err != nil || !revoked {
		t.Fatal("legacy sessions must be revoked on upgrade")
	}
	if err := runner.Down(ctx); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT revoked_at IS NOT NULL FROM auth_sessions WHERE user_id=$1", userID).Scan(&revoked); err != nil || !revoked {
		t.Fatal("rollback must not reactivate old sessions")
	}
}

func TestMenuMigrationPreservesExistingAuthData(t *testing.T) {
	pool, dsn := testutil.Postgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runner, err := New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	if _, err := runner.provider.UpTo(ctx, 3); err != nil {
		t.Fatal(err)
	}
	userID, sessionID := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id,username,password_hash,role)
		VALUES ($1,'upgrade_staff','existing-hash','staff')`, userID); err != nil {
		t.Fatal(err)
	}
	digest := []byte(strings.Repeat("a", 32))
	if _, err := pool.Exec(ctx, `INSERT INTO auth_sessions
		(id,user_id,refresh_token_hash,access_token_hash,expires_at,access_expires_at)
		VALUES ($1,$2,$3,$3,now()+interval '1 day',now()+interval '15 minutes')`, sessionID, userID, digest); err != nil {
		t.Fatal(err)
	}
	if _, err := runner.provider.UpTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM auth_sessions s JOIN users u ON u.id=s.user_id
		WHERE s.id=$1 AND s.revoked_at IS NULL AND s.access_token_hash=$2 AND u.password_hash='existing-hash'`,
		sessionID, digest).Scan(&count); err != nil || count != 1 {
		t.Fatal("menu migration modified existing auth data")
	}
	if err := runner.Down(ctx); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM auth_sessions WHERE id=$1 AND revoked_at IS NULL", sessionID).Scan(&count); err != nil || count != 1 {
		t.Fatal("menu rollback modified existing auth data")
	}
}

func TestDiningMigrationPreservesMenuAndAuth(t *testing.T) {
	pool, dsn := testutil.Postgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runner, err := New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	if _, err := runner.provider.UpTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	userID, sessionID, categoryID, itemID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, "INSERT INTO users (id,username,password_hash,role) VALUES ($1,'upgrade_staff','existing-hash','staff')", userID); err != nil {
		t.Fatal(err)
	}
	digest := []byte(strings.Repeat("a", 32))
	if _, err := pool.Exec(ctx, `INSERT INTO auth_sessions
		(id,user_id,refresh_token_hash,access_token_hash,expires_at,access_expires_at)
		VALUES ($1,$2,$3,$3,now()+interval '1 day',now()+interval '15 minutes')`, sessionID, userID, digest); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO menu_categories (id,name) VALUES ($1,'Food')", categoryID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO menu_items (id,category_id,menu_number,name,price_cents) VALUES ($1,$2,'01','Existing item',1299)", itemID, categoryID); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM auth_sessions WHERE id=$1 AND revoked_at IS NULL", sessionID).Scan(&count); err != nil || count != 1 {
			t.Fatal("dining migration changed auth sessions")
		}
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM menu_items WHERE id=$1 AND menu_number='01' AND price_cents=1299", itemID).Scan(&count); err != nil || count != 1 {
			t.Fatal("dining migration changed existing menu data")
		}
	}
	if _, err := runner.provider.UpTo(ctx, 5); err != nil {
		t.Fatal(err)
	}
	check()
	if err := runner.Down(ctx); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestOrderMigrationPreservesDiningMenuAndAuth(t *testing.T) {
	pool, dsn := testutil.Postgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runner, err := New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	if _, err := runner.provider.UpTo(ctx, 5); err != nil {
		t.Fatal(err)
	}
	userID, tableID, sessionID, categoryID, itemID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, query := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO users (id,username,password_hash,role) VALUES ($1,'upgrade_staff','existing-hash','staff')`, []any{userID}},
		{`INSERT INTO menu_categories (id,name) VALUES ($1,'Food')`, []any{categoryID}},
		{`INSERT INTO menu_items (id,category_id,menu_number,name,price_cents) VALUES ($1,$2,'01','Existing item',1299)`, []any{itemID, categoryID}},
		{`INSERT INTO restaurant_tables (id,number) VALUES ($1,'Existing table')`, []any{tableID}},
		{`INSERT INTO dining_sessions (id,table_id,opened_by) VALUES ($1,$2,$3)`, []any{sessionID, tableID, userID}},
	} {
		if _, err := pool.Exec(ctx, query.sql, query.args...); err != nil {
			t.Fatal(err)
		}
	}
	check := func() {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM dining_sessions d JOIN users u ON u.id=d.opened_by
			JOIN restaurant_tables t ON t.id=d.table_id CROSS JOIN menu_items i
			WHERE d.id=$1 AND d.status='open' AND t.number='Existing table'
			AND u.password_hash='existing-hash' AND i.id=$2 AND i.price_cents=1299`, sessionID, itemID).Scan(&count); err != nil || count != 1 {
			t.Fatal("order migration changed existing dining/menu/auth data")
		}
	}
	if _, err := runner.provider.UpTo(ctx, 6); err != nil {
		t.Fatal(err)
	}
	check()
	if err := runner.Down(ctx); err != nil {
		t.Fatal(err)
	}
	check()
	if _, err := runner.provider.UpTo(ctx, 6); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestPaymentMigrationPreservesOrderAndLedger(t *testing.T) {
	pool, dsn := testutil.Postgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runner, err := New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	if _, err := runner.provider.UpTo(ctx, 6); err != nil {
		t.Fatal(err)
	}
	userID, tableID, sessionID, categoryID, itemID, lineID, paymentID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, query := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO users (id,username,password_hash,role) VALUES ($1,'existing_staff','existing-hash','staff')`, []any{userID}},
		{`INSERT INTO menu_categories (id,name) VALUES ($1,'Food')`, []any{categoryID}},
		{`INSERT INTO menu_items (id,category_id,menu_number,name,price_cents) VALUES ($1,$2,'01','Existing',1299)`, []any{itemID, categoryID}},
		{`INSERT INTO restaurant_tables (id,number) VALUES ($1,'T1')`, []any{tableID}},
		{`INSERT INTO dining_sessions (id,table_id,opened_by) VALUES ($1,$2,$3)`, []any{sessionID, tableID, userID}},
		{`INSERT INTO order_items (id,session_id,menu_item_id,menu_number_snapshot,name_snapshot,unit_price_cents,currency,ordered_qty,created_by)
			VALUES ($1,$2,$3,'01','Existing',1299,'EUR',3,$4)`, []any{lineID, sessionID, itemID, userID}},
		{`INSERT INTO payments (id,session_id,collected_by,method,amount_cents) VALUES ($1,$2,$3,'cash',1299)`, []any{paymentID, sessionID, userID}},
		{`INSERT INTO payment_allocations (id,payment_id,order_item_id,quantity,unit_price_cents,amount_cents) VALUES ($1,$2,$3,1,1299,1299)`, []any{uuid.NewString(), paymentID, lineID}},
	} {
		if _, err := tx.Exec(ctx, query.sql, query.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM payments p JOIN payment_allocations a ON a.payment_id=p.id
			JOIN order_items o ON o.id=a.order_item_id JOIN dining_sessions d ON d.id=o.session_id
			JOIN users u ON u.id=p.collected_by
			WHERE p.id=$1 AND p.amount_cents=1299 AND a.quantity=1 AND o.ordered_qty=3
			AND o.unit_price_cents=1299 AND d.status='open' AND u.password_hash='existing-hash'`, paymentID).Scan(&count); err != nil || count != 1 {
			t.Fatal("payment idempotency migration changed existing order/ledger/auth data")
		}
	}
	if _, err := runner.provider.UpTo(ctx, 7); err != nil {
		t.Fatal(err)
	}
	check()
	if err := runner.Down(ctx); err != nil {
		t.Fatal(err)
	}
	check()
	if _, err := runner.provider.UpTo(ctx, 7); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestRefundMigrationPreservesPaymentReceiptsAndLedger(t *testing.T) {
	pool, dsn := testutil.Postgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runner, err := New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	if _, err := runner.provider.UpTo(ctx, 7); err != nil {
		t.Fatal(err)
	}
	userID, tableID, sessionID, categoryID, itemID, lineID, paymentID, allocationID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	now := time.Now().UTC().Truncate(time.Microsecond)
	receipt := payment.Receipt{Payment: payment.Payment{ID: paymentID, SessionID: sessionID, CollectedBy: userID, Method: "cash",
		AmountCents: 1299, Currency: "EUR", CreatedAt: now, Allocations: []payment.Allocation{{ID: allocationID, OrderItemID: lineID, Quantity: 1, UnitPriceCents: 1299, AmountCents: 1299}}},
		Remaining: payment.Balance{Quantity: 2, AmountCents: 2598, Currency: "EUR", PaymentStatus: "partially_paid"}}
	body, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, query := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO users (id,username,password_hash,role) VALUES ($1,'existing_owner','existing-hash','root')`, []any{userID}},
		{`INSERT INTO menu_categories (id,name) VALUES ($1,'Food')`, []any{categoryID}},
		{`INSERT INTO menu_items (id,category_id,menu_number,name,price_cents) VALUES ($1,$2,'01','Existing',1299)`, []any{itemID, categoryID}},
		{`INSERT INTO restaurant_tables (id,number) VALUES ($1,'T1')`, []any{tableID}},
		{`INSERT INTO dining_sessions (id,table_id,opened_by) VALUES ($1,$2,$3)`, []any{sessionID, tableID, userID}},
		{`INSERT INTO order_items (id,session_id,menu_item_id,menu_number_snapshot,name_snapshot,unit_price_cents,currency,ordered_qty,created_by)
			VALUES ($1,$2,$3,'01','Existing',1299,'EUR',3,$4)`, []any{lineID, sessionID, itemID, userID}},
		{`INSERT INTO payments (id,session_id,collected_by,method,amount_cents) VALUES ($1,$2,$3,'cash',1299)`, []any{paymentID, sessionID, userID}},
		{`INSERT INTO payment_allocations (id,payment_id,order_item_id,quantity,unit_price_cents,amount_cents) VALUES ($1,$2,$3,1,1299,1299)`, []any{allocationID, paymentID, lineID}},
		{`INSERT INTO idempotency_keys (actor_id,endpoint,key,request_hash,payment_id,response_status,response_body,expires_at)
			VALUES ($1,'existing-endpoint','existing-key',$2,$3,201,$4::jsonb,clock_timestamp()+interval '168 hours')`, []any{userID, make([]byte, 32), paymentID, string(body)}},
	} {
		if _, err := tx.Exec(ctx, query.sql, query.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM idempotency_keys k JOIN payments p ON p.id=k.payment_id
			JOIN payment_allocations a ON a.payment_id=p.id JOIN order_items o ON o.id=a.order_item_id
			JOIN users u ON u.id=p.collected_by
			WHERE k.key='existing-key' AND k.response_body=$1::jsonb AND k.response_status=201
			AND p.amount_cents=1299 AND a.quantity=1 AND o.ordered_qty=3 AND u.password_hash='existing-hash'`,
			string(body)).Scan(&count); err != nil || count != 1 {
			t.Fatal("refund migration changed existing payment receipt/ledger/auth data")
		}
	}
	if _, err := runner.provider.UpTo(ctx, 8); err != nil {
		t.Fatal(err)
	}
	check()
	refundID := uuid.NewString()
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, query := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO refunds (id,payment_id,processed_by,reason,amount_cents) VALUES ($1,$2,$3,'Existing refund',1299)`, []any{refundID, paymentID, userID}},
		{`INSERT INTO refund_allocations (id,refund_id,payment_allocation_id,quantity,amount_cents) VALUES ($1,$2,$3,1,1299)`, []any{uuid.NewString(), refundID, allocationID}},
		{`INSERT INTO idempotency_keys (actor_id,endpoint,key,request_hash,refund_id,response_status,response_body,expires_at)
			VALUES ($1,'refund-endpoint','refund-key',$2,$3,201,'{}',clock_timestamp()+interval '168 hours')`, []any{userID, make([]byte, 32), refundID}},
	} {
		if _, err := tx.Exec(ctx, query.sql, query.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := runner.Down(ctx); err != nil {
		t.Fatal(err)
	}
	check()
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM idempotency_keys WHERE key='refund-key'").Scan(&count); err != nil || count != 0 {
		t.Fatal("refund rollback retained invalid refund cache")
	}
	if _, err := runner.provider.UpTo(ctx, 8); err != nil {
		t.Fatal(err)
	}
	check()
	t.Run("report index preserves financial history and receipts", func(t *testing.T) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		for _, query := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO refunds (id,payment_id,processed_by,reason,amount_cents) VALUES ($1,$2,$3,'Preserved refund',1299)`, []any{refundID, paymentID, userID}},
			{`INSERT INTO refund_allocations (id,refund_id,payment_allocation_id,quantity,amount_cents) VALUES ($1,$2,$3,1,1299)`, []any{uuid.NewString(), refundID, allocationID}},
			{`INSERT INTO idempotency_keys (actor_id,endpoint,key,request_hash,refund_id,response_status,response_body,expires_at)
				VALUES ($1,'refund-endpoint','refund-key',$2,$3,201,'{}',clock_timestamp()+interval '168 hours')`, []any{userID, make([]byte, 32), refundID}},
		} {
			if _, err := tx.Exec(ctx, query.sql, query.args...); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		checkRefund := func() {
			t.Helper()
			var count int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM idempotency_keys k JOIN payments p ON p.id=k.payment_id
				JOIN payment_allocations a ON a.payment_id=p.id
				WHERE k.key='existing-key' AND k.response_body=$1::jsonb AND k.response_status=201
				AND p.amount_cents=1299 AND a.quantity=1`, string(body)).Scan(&count); err != nil || count != 1 {
				t.Fatal("report index migration changed payment ledger/cache")
			}
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM refunds r JOIN refund_allocations a ON a.refund_id=r.id
				JOIN idempotency_keys k ON k.refund_id=r.id
				WHERE r.id=$1 AND r.amount_cents=1299 AND a.quantity=1 AND k.key='refund-key'
				AND k.response_status=201 AND k.response_body='{}'::jsonb`, refundID).Scan(&count); err != nil || count != 1 {
				t.Fatal("report index migration changed refund ledger/cache")
			}
		}
		if _, err := runner.provider.UpTo(ctx, 9); err != nil {
			t.Fatal(err)
		}
		checkRefund()
		if err := runner.Down(ctx); err != nil {
			t.Fatal(err)
		}
		checkRefund()
		var index *string
		if err := pool.QueryRow(ctx, "SELECT to_regclass('payments_created_report_idx')::text").Scan(&index); err != nil || index != nil {
			t.Fatal("report index rollback did not remove the index")
		}
		if _, err := runner.provider.UpTo(ctx, 9); err != nil {
			t.Fatal(err)
		}
		checkRefund()
	})
}

func TestFailedMigrationRollsBack(t *testing.T) {
	pool, dsn := testutil.Postgres(t)
	files := fstest.MapFS{}
	if err := fs.WalkDir(migrations.Files, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(migrations.Files, path)
		files[path] = &fstest.MapFile{Data: data}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	files["99999_failing.sql"] = &fstest.MapFile{Data: []byte(`-- +goose Up
CREATE TABLE should_rollback (id integer);
SELECT * FROM deliberately_missing_table;
-- +goose Down
DROP TABLE should_rollback;
`)}
	runner, err := newRunner(dsn, files)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := runner.Up(ctx); !errors.Is(err, ErrMigrationFailed) {
		t.Fatalf("expected sanitized migration error, got %v", err)
	}
	var table *string
	if err := pool.QueryRow(ctx, "SELECT to_regclass('should_rollback')::text").Scan(&table); err != nil || table != nil {
		t.Fatal("failed migration left partial schema changes")
	}
	var version int
	expected := migrations.Versions()
	if err := pool.QueryRow(ctx, "SELECT max(version_id) FROM goose_db_version").Scan(&version); err != nil || int64(version) != expected[len(expected)-1] {
		t.Fatal("failed migration advanced the database version")
	}
}

func TestConcurrentMigrators(t *testing.T) {
	_, dsn := testutil.Postgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	first, err := New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	start := make(chan struct{})
	results := make(chan error, 2)
	var workers sync.WaitGroup
	for _, runner := range []*Runner{first, second} {
		workers.Go(func() {
			<-start
			results <- runner.Up(ctx)
		})
	}
	close(start)
	workers.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatalf("concurrent migrator failed: %v", err)
		}
	}
	status, err := first.Status(ctx)
	if err != nil || len(status) != len(migrations.Versions()) {
		t.Fatalf("unexpected status: %+v, %v", status, err)
	}
}

func TestInvalidDatabaseURL(t *testing.T) {
	_, err := New("postgres://user:secret@localhost/db?sslmode=secret")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("invalid database URL must produce a sanitized error")
	}
}

func TestMenuSizesMigrationKeepsMenuAndBills(t *testing.T) {
	pool, dsn := testutil.Postgres(t)
	runner, err := New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := runner.provider.UpTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	user, table, session, item := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	order := `INSERT INTO order_items (id,session_id,menu_item_id,menu_number_snapshot,name_snapshot,unit_price_cents,currency,ordered_qty,created_by)
		VALUES (gen_random_uuid(),$1,$2,'01',$3,$4,'EUR',1,$5)`
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users (id,username,password_hash,role) VALUES ($1,'owner','hash','root')`, user)
	for _, name := range []string{"Getränke", "Nachtisch", "Hauptspeisen", "Vorspeisen"} {
		exec(`INSERT INTO menu_categories (id,name) VALUES (gen_random_uuid(),$1)`, name)
	}
	exec(`INSERT INTO menu_items (id,category_id,menu_number,name,price_cents) SELECT $1,id,'01','Existing',1299 FROM menu_categories WHERE name='Hauptspeisen'`, item)
	exec(`INSERT INTO restaurant_tables (id,number) VALUES ($1,'T1')`, table)
	exec(`INSERT INTO dining_sessions (id,table_id,opened_by) VALUES ($1,$2,$3)`, session, table, user)
	exec(order, session, item, "Existing", 1299, user)
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var names string
	if err := pool.QueryRow(ctx, "SELECT string_agg(name,',' ORDER BY position) FROM menu_categories").Scan(&names); err != nil ||
		names != "Vorspeisen,Hauptspeisen,Nachtisch,Getränke" {
		t.Fatalf("initial menu order: %q %v", names, err)
	}
	exec(order, session, item, "Existing", 1299, user)
	if _, err := runner.provider.DownTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	exec(order, session, item, "Existing", 1299, user)
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM order_items WHERE unit_price_cents=1299").Scan(&count); err != nil || count != 3 {
		t.Fatalf("bills changed: %d %v", count, err)
	}
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
}
