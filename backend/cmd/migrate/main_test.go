package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"restaurant-management-app/internal/platform/migration"
	"restaurant-management-app/internal/testutil"
	"restaurant-management-app/migrations"
)

func TestInvalidCommandsDoNotConnect(t *testing.T) {
	for _, args := range [][]string{
		nil, {"unknown"}, {"up", "unexpected"}, {"status", "unexpected"},
		{"down"}, {"down", "--wrong"}, {"down", "--allow-destructive", "unexpected"},
	} {
		err := run(context.Background(), args, func(string) string {
			t.Fatal("invalid command must not read configuration or access database")
			return ""
		}, &bytes.Buffer{})
		if err == nil {
			t.Fatalf("expected error for %v", args)
		}
	}
}

func TestMissingDatabaseURL(t *testing.T) {
	err := run(context.Background(), []string{"up"}, func(string) string { return "" }, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatal("missing DATABASE_URL must fail")
	}
}

func TestCLIIntegration(t *testing.T) {
	_, dsn := testutil.Postgres(t)
	for _, args := range [][]string{{"status"}, {"up"}, {"up"}, {"status"}, {"down", "--allow-destructive"}} {
		var out bytes.Buffer
		if err := run(context.Background(), args, func(string) string { return dsn }, &out); err != nil {
			t.Fatalf("command %v: %v", args, err)
		}
		var status []migration.Status
		if err := json.Unmarshal(out.Bytes(), &status); err != nil || len(status) != len(migrations.Versions()) {
			t.Fatalf("command %v returned invalid status: %s", args, &out)
		}
	}
}
