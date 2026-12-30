package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"restaurant-management-app/internal/platform/migration"
	"restaurant-management-app/internal/testutil"
)

func TestInvalidArgumentsDoNotPrompt(t *testing.T) {
	for _, args := range [][]string{
		nil, {"bootstrap-root"}, {"bootstrap-root", "--username", "bad user"},
		{"bootstrap-root", "--username", "owner", "--password", "do-not-accept"},
	} {
		err := run(context.Background(), args, func(string) string { return "" }, func(string) ([]byte, error) {
			t.Fatal("invalid arguments must not prompt for credentials")
			return nil, nil
		}, &bytes.Buffer{})
		if err == nil {
			t.Fatalf("expected error for args %v", args)
		}
	}
}

func TestAdminBootstrapIntegration(t *testing.T) {
	pool, dsn := testutil.Postgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	getenv := func(key string) string {
		if key == "DATABASE_URL" {
			return dsn
		}
		return ""
	}
	args := []string{"bootstrap-root", "--username", "owner"}
	if err := run(ctx, args, getenv, func(string) ([]byte, error) {
		t.Fatal("unmigrated database must fail before asking for password")
		return nil, nil
	}, &bytes.Buffer{}); err == nil {
		t.Fatal("bootstrap must require schema readiness")
	}
	runner, err := migration.New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	secrets := [][]byte{[]byte("long-enough-password"), []byte("different-confirmation")}
	index := 0
	readSecret := func(string) ([]byte, error) {
		value := secrets[index]
		index++
		return value, nil
	}
	if err := run(ctx, args, getenv, readSecret, &bytes.Buffer{}); err == nil {
		t.Fatal("mismatched confirmation must fail")
	}
	for _, secret := range secrets {
		if !bytes.Equal(secret, make([]byte, len(secret))) {
			t.Fatal("password buffers were not cleared")
		}
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM users").Scan(&count); err != nil || count != 0 {
		t.Fatal("mismatched confirmation must not create root")
	}
	var out bytes.Buffer
	if err := run(ctx, args, getenv, func(string) ([]byte, error) {
		return []byte("long-enough-password"), nil
	}, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "password") || strings.Contains(out.String(), "argon2") {
		t.Fatal("command output must not contain credentials")
	}
	var response map[string]string
	if err := json.Unmarshal(out.Bytes(), &response); err != nil || response["role"] != "root" || response["id"] == "" {
		t.Fatal("expected root identity as JSON")
	}
	var hash string
	if err := pool.QueryRow(ctx, "SELECT password_hash FROM users WHERE id=$1", response["id"]).Scan(&hash); err != nil || !strings.HasPrefix(hash, "$argon2id$") {
		t.Fatal("root password must be stored as Argon2id")
	}
}
