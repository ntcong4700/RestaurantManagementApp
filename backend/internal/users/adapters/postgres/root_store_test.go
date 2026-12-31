package postgres

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"restaurant-management-app/internal/platform/migration"
	"restaurant-management-app/internal/testutil"
	"restaurant-management-app/internal/users/domain"
)

func setup(t *testing.T) (*pgxpool.Pool, *RootStore) {
	t.Helper()
	pool, dsn := testutil.Postgres(t)
	runner, err := migration.New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	return pool, NewRootStore(pool)
}

func TestBootstrapCreatesRootAndAuditAtomically(t *testing.T) {
	pool, store := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id, err := store.CreateRoot(ctx, "owner", "encoded-test-hash")
	if err != nil {
		t.Fatal(err)
	}
	var role, status, hash string
	var mustChange bool
	if err := pool.QueryRow(ctx, `SELECT role,status,password_hash,must_change_password FROM users WHERE id=$1`, id).
		Scan(&role, &status, &hash, &mustChange); err != nil {
		t.Fatal(err)
	}
	if role != "root" || status != "active" || hash != "encoded-test-hash" || mustChange {
		t.Fatal("incorrect bootstrap root state")
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE actor_id=$1
		AND entity_id=$1 AND action='root.bootstrap' AND metadata='{}'::jsonb`, id).Scan(&count); err != nil || count != 1 {
		t.Fatal("bootstrap must create exactly one audit event without credentials")
	}
	if _, err := store.CreateRoot(ctx, "different_owner", "replacement-hash"); !errors.Is(err, domain.ErrRootAlreadyExists) {
		t.Fatal("bootstrap must not replace an existing root")
	}
	if err := pool.QueryRow(ctx, "SELECT password_hash FROM users WHERE id=$1", id).Scan(&hash); err != nil || hash != "encoded-test-hash" {
		t.Fatal("second bootstrap altered existing credentials")
	}
}

func TestBootstrapRollsBackWhenAuditFails(t *testing.T) {
	pool, store := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := pool.Exec(ctx, `ALTER TABLE audit_logs ADD CONSTRAINT reject_bootstrap CHECK (action <> 'root.bootstrap')`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRoot(ctx, "owner", "encoded-test-hash"); err == nil {
		t.Fatal("expected failure when audit cannot be saved")
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM users").Scan(&count); err != nil || count != 0 {
		t.Fatal("failed audit left a root without audit history")
	}
}

func TestConcurrentBootstrapCreatesOnlyOneRoot(t *testing.T) {
	pool, store := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var workers sync.WaitGroup
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, username := range []string{"owner_one", "owner_two"} {
		workers.Go(func() {
			<-start
			_, err := store.CreateRoot(ctx, username, "encoded-test-hash")
			results <- err
		})
	}
	close(start)
	workers.Wait()
	close(results)
	success, conflict := 0, 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, domain.ErrRootAlreadyExists):
			conflict++
		default:
			t.Fatalf("unexpected bootstrap result: %v", err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("success=%d conflict=%d", success, conflict)
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE role='root'").Scan(&count); err != nil || count != 1 {
		t.Fatal("expected exactly one root")
	}
}

func TestBootstrapDoesNotOverwriteStaffUsername(t *testing.T) {
	pool, store := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id,username,password_hash,role)
		VALUES ($1,'existing_user','staff-hash','staff')`, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRoot(ctx, "EXISTING_USER", "root-hash"); !errors.Is(err, domain.ErrUsernameTaken) {
		t.Fatal("bootstrap must not overwrite an existing staff username")
	}
}
