package domain

import (
	"strings"
	"testing"
)

func TestMenuNumberNormalization(t *testing.T) {
	for _, tt := range []struct{ input, want string }{{"ab01", "AB01"}, {"01", "01"}, {"1", "1"}, {"A12345678901", "A12345678901"}} {
		got, err := NormalizeNumber(tt.input)
		if err != nil || got != tt.want {
			t.Fatalf("normalize %q: %q, %v", tt.input, got, err)
		}
	}
	for _, invalid := range []string{"", " 12", "12 ", "A-1", "１２", "ß", strings.Repeat("a", 13), "a\n"} {
		if _, err := NormalizeNumber(invalid); err == nil {
			t.Fatalf("accepted invalid number %q", invalid)
		}
	}
}

func TestMenuNameAndPatchValidation(t *testing.T) {
	if name, err := NormalizeName("  Phở bò  "); err != nil || name != "Phở bò" {
		t.Fatal("name should preserve Unicode and trim surrounding whitespace")
	}
	if _, err := NormalizeName(strings.Repeat("ở", 120)); err != nil {
		t.Fatal("name bound is characters, not UTF-8 bytes")
	}
	for _, name := range []string{"", " \t ", "Pho\nbo", "a\x00b", strings.Repeat("ở", 121)} {
		if _, err := NormalizeName(name); err == nil {
			t.Fatal("invalid name accepted")
		}
	}
	if _, err := (ItemPatch{}).Normalize(); err == nil {
		t.Fatal("empty patch accepted")
	}
	zero := int64(0)
	if _, err := (ItemPatch{PriceCents: &zero}).Normalize(); err != nil {
		t.Fatal("zero price is allowed")
	}
	negative := int64(-1)
	if _, err := (ItemPatch{PriceCents: &negative}).Normalize(); err == nil {
		t.Fatal("negative price accepted")
	}
}

func TestMenuFilterValidation(t *testing.T) {
	for _, filter := range []Filter{
		{Limit: 0}, {Limit: 101}, {Limit: 20, Offset: -1}, {Limit: 20, Offset: 10001},
		{Limit: 20, Query: "12", Number: "12"}, {Limit: 20, Query: " "},
		{Limit: 20, Query: strings.Repeat("q", 101)}, {Limit: 20, Number: "A-1"},
		{Limit: 20, Active: "TRUE"}, {Limit: 20, CategoryID: "bad-id"},
	} {
		if _, err := filter.Normalize(false); err == nil {
			t.Fatalf("invalid filter accepted: %+v", filter)
		}
	}
	filter, err := (Filter{Limit: 20, Query: " Phở "}).Normalize(false)
	if err != nil || filter.Query != "Phở" || filter.Active != "true" {
		t.Fatal("unexpected filter defaults/normalization")
	}
}
