package domain

import (
	"strings"
	"testing"
)

func TestTableNumberAndPatchValidation(t *testing.T) {
	number, err := NormalizeNumber("  Bàn 01  ")
	if err != nil || number != "Bàn 01" {
		t.Fatal("table label must trim whitespace without losing Unicode or leading zeroes")
	}
	for _, invalid := range []string{"", " \t ", "A\n1", "A\x00", strings.Repeat("a", 65)} {
		if _, err := NormalizeNumber(invalid); err == nil {
			t.Fatalf("invalid table label accepted: %q", invalid)
		}
	}
	if _, err := NormalizeNumber(strings.Repeat("ở", 64)); err != nil {
		t.Fatal("table label limit is Unicode characters, not bytes")
	}
	if _, err := (TablePatch{}).Normalize(); err == nil {
		t.Fatal("empty patch accepted")
	}
	disabled := false
	if _, err := (TablePatch{Active: &disabled}).Normalize(); err != nil {
		t.Fatal("explicit false must be accepted")
	}
}

func TestDiningFilterValidation(t *testing.T) {
	for _, filter := range []Filter{
		{Limit: 0}, {Limit: 101}, {Limit: 20, Offset: -1}, {Limit: 20, Offset: 10001},
		{Limit: 20, Active: "TRUE"}, {Limit: 20, Status: "open"},
	} {
		if _, err := filter.Normalize(); err == nil {
			t.Fatalf("invalid filter accepted: %+v", filter)
		}
	}
	filter, err := (Filter{Limit: 20, Status: "occupied"}).Normalize()
	if err != nil || filter.Active != "true" || filter.Administrative() {
		t.Fatal("unexpected default visibility")
	}
}
