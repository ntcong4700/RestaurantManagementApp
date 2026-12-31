package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		fail bool
	}{
		{"defaults", map[string]string{"DATABASE_URL": "postgres://localhost/restaurant"}, false},
		{"explicit", map[string]string{"DATABASE_URL": "postgres://localhost/restaurant", "HTTP_ADDR": "127.0.0.1:9090", "LOG_LEVEL": "debug"}, false},
		{"missing database", nil, true},
		{"blank database", map[string]string{"DATABASE_URL": "   "}, true},
		{"invalid log level", map[string]string{"DATABASE_URL": "postgres://user:secret@localhost/db", "LOG_LEVEL": "secret"}, true},
		{"invalid address", map[string]string{"DATABASE_URL": "postgres://localhost/db", "HTTP_ADDR": "localhost"}, true},
		{"invalid port", map[string]string{"DATABASE_URL": "postgres://localhost/db", "HTTP_ADDR": ":99999"}, true},
		{"short retention", map[string]string{"DATABASE_URL": "postgres://localhost/db", "IDEMPOTENCY_RETENTION_HOURS": "23"}, true},
		{"large retention", map[string]string{"DATABASE_URL": "postgres://localhost/db", "IDEMPOTENCY_RETENTION_HOURS": "8761"}, true},
		{"invalid retention", map[string]string{"DATABASE_URL": "postgres://localhost/db", "IDEMPOTENCY_RETENTION_HOURS": "secret"}, true},
		{"retention minimum", map[string]string{"DATABASE_URL": "postgres://localhost/db", "IDEMPOTENCY_RETENTION_HOURS": "24"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(func(key string) string { return tt.env[key] })
			if (err != nil) != tt.fail {
				t.Fatalf("Load error = %v, want failure %v", err, tt.fail)
			}
			if err != nil {
				if strings.Contains(err.Error(), "secret") {
					t.Fatal("configuration error leaks an environment value")
				}
				return
			}
			if got.DatabaseURL != tt.env["DATABASE_URL"] {
				t.Fatal("database URL changed")
			}
			wantRetention := 168 * time.Hour
			if tt.env["IDEMPOTENCY_RETENTION_HOURS"] == "24" {
				wantRetention = 24 * time.Hour
			}
			if got.IdempotencyRetention != wantRetention {
				t.Fatal("unexpected idempotency retention")
			}
			want := tt.env["HTTP_ADDR"]
			if want == "" {
				want = ":8080"
			}
			if got.HTTPAddr != want {
				t.Fatalf("address = %q, want %q", got.HTTPAddr, want)
			}
		})
	}
}
