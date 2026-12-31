package domain

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"
)

func TestRefundCanonicalReasonSelectionsAndBounds(t *testing.T) {
	a := RefundInput{Reason: "  Khách đổi món  ", Items: []RefundSelection{
		{PaymentAllocationID: secondID, Quantity: 1}, {PaymentAllocationID: strings.ToUpper(firstID), Quantity: 2}}}
	b := RefundInput{Reason: "Khách đổi món", Items: []RefundSelection{
		{PaymentAllocationID: firstID, Quantity: 2}, {PaymentAllocationID: secondID, Quantity: 1}}}
	ha, err := a.Fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	hb, err := b.Fingerprint()
	if err != nil || !bytes.Equal(ha, hb) {
		t.Fatal("normalized equivalent refund did not match")
	}
	if a.Items[0].PaymentAllocationID != secondID {
		t.Fatal("normalization mutated caller")
	}
	b.Reason = "Different"
	hb, _ = b.Fingerprint()
	if bytes.Equal(ha, hb) {
		t.Fatal("changed reason did not change fingerprint")
	}
	for _, input := range []RefundInput{
		{Reason: "", RefundAll: true}, {Reason: " ", RefundAll: true}, {Reason: "bad\nreason", RefundAll: true},
		{Reason: strings.Repeat("x", 501), RefundAll: true}, {Reason: "reason"},
		{Reason: "reason", RefundAll: true, Items: []RefundSelection{}},
		{Reason: "reason", Items: []RefundSelection{{PaymentAllocationID: firstID, Quantity: 0}}},
		{Reason: "reason", Items: []RefundSelection{{PaymentAllocationID: firstID, Quantity: -1}}},
		{Reason: "reason", Items: []RefundSelection{{PaymentAllocationID: firstID, Quantity: 1000001}}},
		{Reason: "reason", Items: []RefundSelection{{PaymentAllocationID: "bad", Quantity: 1}}},
		{Reason: "reason", Items: []RefundSelection{{PaymentAllocationID: firstID, Quantity: 1}, {PaymentAllocationID: strings.ToUpper(firstID), Quantity: 1}}},
		{Reason: "reason", Items: make([]RefundSelection, 101)},
	} {
		if _, err := input.Normalize(); !errors.Is(err, ErrInvalidInput) {
			t.Fatal("invalid refund accepted")
		}
	}
}

func TestRefundCapacityAndZeroPrices(t *testing.T) {
	lines := []RefundableAllocation{
		{PaymentAllocationID: firstID, PaidQty: 3, RefundedQty: 1, UnitPriceCents: 1299},
		{PaymentAllocationID: secondID, PaidQty: 1, UnitPriceCents: 0},
	}
	balance, err := CalculateRefundable(lines)
	if err != nil || balance.Quantity != 3 || balance.AmountCents != 2598 || balance.Allocations[0].RemainingQty != 2 {
		t.Fatal("refund balance incorrect")
	}
	allocations, total, err := AllocateRefund(lines, RefundInput{Reason: "All", RefundAll: true})
	if err != nil || total != 2598 || len(allocations) != 2 || allocations[1].Quantity != 1 {
		t.Fatal("refund-all omitted free units or included previously refunded units")
	}
	for _, test := range []struct {
		id   string
		qty  int64
		want error
	}{
		{firstID, 3, ErrConflict}, {"32345678-1234-1234-1234-123456789abc", 1, ErrNotFound},
	} {
		_, _, err := AllocateRefund(lines, RefundInput{Reason: "Partial", Items: []RefundSelection{{PaymentAllocationID: test.id, Quantity: test.qty}}})
		if !errors.Is(err, test.want) {
			t.Fatal(err)
		}
	}
	lines[0].RefundedQty = 3
	lines[1].RefundedQty = 1
	if _, _, err := AllocateRefund(lines, RefundInput{Reason: "Again", RefundAll: true}); !errors.Is(err, ErrConflict) {
		t.Fatal("empty refund accepted")
	}
	lines[0].RefundedQty = 4
	if _, err := CalculateRefundable(lines); !errors.Is(err, ErrInvalidInput) {
		t.Fatal("over-refunded data accepted")
	}
	lines[0] = RefundableAllocation{PaymentAllocationID: firstID, PaidQty: 2, UnitPriceCents: math.MaxInt64}
	if _, err := CalculateRefundable(lines); !errors.Is(err, ErrInvalidInput) {
		t.Fatal("money overflow accepted")
	}
}
