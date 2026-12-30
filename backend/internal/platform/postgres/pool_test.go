package postgres

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"restaurant-management-app/internal/platform/migration"
	"restaurant-management-app/internal/testutil"
	transport "restaurant-management-app/internal/transport/http"
)

func TestInvalidDatabaseURLDoesNotLeakSecrets(t *testing.T) {
	_, err := NewPool(context.Background(), "postgres://user:secret@localhost/db?sslmode=secret")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("expected a sanitized configuration error")
	}
}

// CI always supplies TEST_DATABASE_URL using a dedicated PostgreSQL service.
// Locally this test is opt-in and must never target a production database.
func TestPostgresReadiness(t *testing.T) {
	_, dsn := testutil.Postgres(t)
	pool, err := NewPool(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	router := transport.NewRouter(func(ctx context.Context) error {
		return CheckReady(ctx, pool)
	}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	check := func(want int) {
		t.Helper()
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest("GET", "/api/v1/health/ready", nil))
		if res.Code != want {
			t.Fatalf("readiness = %d, want %d", res.Code, want)
		}
		var body map[string]any
		if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
	}
	check(503)
	var versionTable *string
	if err := pool.QueryRow(context.Background(), "SELECT to_regclass('goose_db_version')::text").Scan(&versionTable); err != nil || versionTable != nil {
		t.Fatal("readiness probe must not create migration metadata")
	}
	runner, err := migration.New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	if err := runner.Up(context.Background()); err != nil {
		t.Fatal(err)
	}
	check(200)
	if err := runner.Down(context.Background()); err != nil {
		t.Fatal(err)
	}
	check(503)
	if err := runner.Up(context.Background()); err != nil {
		t.Fatal(err)
	}
	check(200)
	// A future schema is not automatically considered compatible with this binary.
	if _, err := pool.Exec(context.Background(), "INSERT INTO goose_db_version (version_id,is_applied) VALUES (999,true)"); err != nil {
		t.Fatal(err)
	}
	check(503)
	if _, err := pool.Exec(context.Background(), "DELETE FROM goose_db_version WHERE version_id=999"); err != nil {
		t.Fatal(err)
	}
	// Missing an earlier migration must fail even when the maximum version matches.
	if _, err := pool.Exec(context.Background(), "DELETE FROM goose_db_version WHERE version_id=1"); err != nil {
		t.Fatal(err)
	}
	check(503)
	pool.Close()
	check(503)
}
