package migrations

import (
	"io/fs"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestVersionsMatchEmbeddedSQL(t *testing.T) {
	entries, err := fs.ReadDir(Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	var versions []int64
	for _, entry := range entries {
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			t.Fatalf("invalid migration filename: %s", entry.Name())
		}
		version, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil || version < 1 {
			t.Fatalf("invalid migration version: %s", entry.Name())
		}
		versions = append(versions, version)
	}
	slices.Sort(versions)
	if !reflect.DeepEqual(versions, Versions()) {
		t.Fatalf("embedded migrations %v do not match readiness history %v", versions, Versions())
	}
}
