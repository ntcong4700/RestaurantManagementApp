package postgres

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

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
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run the PostgreSQL integration test")
	}
	pool, err := NewPool(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	router := transport.NewRouter(pool.Ping, slog.New(slog.NewJSONHandler(io.Discard, nil)))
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
	check(200)
	pool.Close()
	check(503)
}
