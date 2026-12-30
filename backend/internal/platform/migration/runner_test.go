package migration

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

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
	if len(status) != 2 || status[0].State != "applied" || status[1].State != "applied" {
		t.Fatalf("unexpected migration status: %+v", status)
	}
	var username string
	if err := pool.QueryRow(ctx, "SELECT username FROM users WHERE id=$1", id).Scan(&username); err != nil || username != "existing_staff" {
		t.Fatal("upgrade did not preserve existing data")
	}
	if err := runner.Down(ctx); err != nil {
		t.Fatal(err)
	}
	if err := runner.Down(ctx); err != nil {
		t.Fatal(err)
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
	files["00003_failing.sql"] = &fstest.MapFile{Data: []byte(`-- +goose Up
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
	if err := pool.QueryRow(ctx, "SELECT max(version_id) FROM goose_db_version").Scan(&version); err != nil || version != 2 {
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
	if err != nil || len(status) != 2 {
		t.Fatalf("unexpected status: %+v, %v", status, err)
	}
}

func TestInvalidDatabaseURL(t *testing.T) {
	_, err := New("postgres://user:secret@localhost/db?sslmode=secret")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("invalid database URL must produce a sanitized error")
	}
}
