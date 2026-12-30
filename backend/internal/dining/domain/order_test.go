package domain

import (
	"math"
	"testing"
)

func TestOrderInputAndMoneyBounds(t *testing.T) {
	number, id := "a01", "12345678-1234-1234-1234-123456789abc"
	for _, input := range []AddItemInput{
		{Quantity: 1}, {MenuNumber: &number, MenuItemID: &id, Quantity: 1},
		{MenuNumber: &number, Quantity: 0}, {MenuNumber: &number, Quantity: MaxOrderQuantity + 1},
	} {
		if _, err := input.Normalize(); err == nil {
			t.Fatal("invalid order input accepted")
		}
	}
	input, err := (AddItemInput{MenuNumber: &number, Quantity: 1}).Normalize()
	if err != nil || *input.MenuNumber != "A01" {
		t.Fatal("number must normalize before lookup")
	}
	if _, err := CheckedMultiply(math.MaxInt64, 2); err == nil {
		t.Fatal("multiplication overflow accepted")
	}
	line := OrderItem{Currency: "EUR", UnitPriceCents: math.MaxInt64, OrderedQty: 1}
	if _, err := CalculateTotals([]OrderItem{line, line}); err == nil {
		t.Fatal("aggregate overflow accepted")
	}
}

func TestOrderTotalsUseQuantitiesNotOnlyMoney(t *testing.T) {
	free := OrderItem{Currency: "EUR", OrderedQty: 1}
	totals, err := CalculateTotals([]OrderItem{free})
	if err != nil || totals.RemainingCents != 0 || totals.RemainingQty != 1 || totals.PaymentStatus != "unpaid" {
		t.Fatal("free but unallocated units must remain unpaid")
	}
	line := OrderItem{Currency: "EUR", OrderedQty: 3, PaidQty: 1, CancelledQty: 1, UnitPriceCents: 1299}
	totals, err = CalculateTotals([]OrderItem{line})
	if err != nil || totals.OrderedCents != 3897 || totals.RemainingCents != 1299 || totals.PaymentStatus != "partially_paid" {
		t.Fatal("split/cancellation totals incorrect")
	}
	line.CancelledQty = 2
	totals, err = CalculateTotals([]OrderItem{line})
	if err != nil || totals.RemainingQty != 0 || totals.PaymentStatus != "paid" {
		t.Fatal("paid and cancelled quantities must settle the line")
	}
	line.CancelledQty = 3
	if _, err := CalculateTotals([]OrderItem{line}); err == nil {
		t.Fatal("cancellation consumed paid quantity")
	}
}
