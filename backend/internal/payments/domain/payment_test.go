package domain

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"

	dining "restaurant-management-app/internal/dining/domain"
)

const firstID = "12345678-1234-1234-1234-123456789abc"
const secondID = "22345678-1234-1234-1234-123456789abc"

func TestNormalizationAndFingerprint(t *testing.T) {
	a := Input{Method: "cash", Items: []Selection{{secondID, 2}, {strings.ToUpper(firstID), 1}}}
	b := Input{Method: "cash", Items: []Selection{{firstID, 1}, {secondID, 2}}}
	ha, err := a.Fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	hb, err := b.Fingerprint()
	if err != nil || !bytes.Equal(ha, hb) {
		t.Fatal("equivalent payloads must fingerprint equally")
	}
	if a.Items[0].OrderItemID != secondID {
		t.Fatal("normalization mutated caller's selection")
	}
	b.Method = "card"
	hb, _ = b.Fingerprint()
	if bytes.Equal(ha, hb) {
		t.Fatal("method change must alter fingerprint")
	}
	for _, input := range []Input{
		{Method: "cash"}, {Method: "other", PayAll: true}, {Method: "cash", PayAll: true, Items: []Selection{}},
		{Method: "cash", Items: []Selection{{firstID, 0}}}, {Method: "cash", Items: []Selection{{firstID, -1}}},
		{Method: "cash", Items: []Selection{{firstID, 1000001}}}, {Method: "cash", Items: []Selection{{"bad", 1}}},
		{Method: "cash", Items: []Selection{{firstID, 1}, {strings.ToUpper(firstID), 1}}},
		{Method: "cash", Items: make([]Selection, 101)},
	} {
		if _, err := input.Normalize(); !errors.Is(err, ErrInvalidInput) {
			t.Fatal("invalid selection accepted")
		}
	}
	for _, key := range []string{"", "with space", "bad,duplicate", "bad\n", strings.Repeat("a", 129)} {
		if ValidKey(key) {
			t.Fatal("invalid key accepted")
		}
	}
	if !ValidKey("checkout-01:A_b.c") {
		t.Fatal("valid key rejected")
	}
}

func TestAllocationUsesSnapshotAndRemainingQuantities(t *testing.T) {
	lines := []dining.OrderItem{
		{ID: firstID, OrderedQty: 3, PaidQty: 1, CancelledQty: 1, UnitPriceCents: 1299},
		{ID: secondID, OrderedQty: 1, UnitPriceCents: 0},
	}
	all, total, err := Allocate(lines, Input{Method: "cash", PayAll: true})
	if err != nil || total != 1299 || len(all) != 2 || all[0].Quantity != 1 || all[1].AmountCents != 0 {
		t.Fatal("pay-all must include free units but exclude settled units")
	}
	for _, test := range []struct {
		selection Selection
		want      error
	}{
		{Selection{firstID, 2}, ErrConflict}, {Selection{"32345678-1234-1234-1234-123456789abc", 1}, ErrNotFound},
	} {
		if _, _, err := Allocate(lines, Input{Method: "card", Items: []Selection{test.selection}}); !errors.Is(err, test.want) {
			t.Fatal(err)
		}
	}
	lines[0].PaidQty = 2
	lines[1].CancelledQty = 1
	if _, _, err := Allocate(lines, Input{Method: "cash", PayAll: true}); !errors.Is(err, ErrConflict) {
		t.Fatal("empty settlement accepted")
	}
	lines[0] = dining.OrderItem{ID: firstID, OrderedQty: 2, UnitPriceCents: math.MaxInt64}
	if _, _, err := Allocate(lines, Input{Method: "cash", PayAll: true}); !errors.Is(err, ErrInvalidInput) {
		t.Fatal("overflow accepted")
	}
}
