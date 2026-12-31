package domain

import (
	"crypto/sha256"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	dining "restaurant-management-app/internal/dining/domain"
)

type RefundSelection struct {
	PaymentAllocationID string `json:"payment_allocation_id"`
	Quantity            int64  `json:"quantity"`
}
type RefundInput struct {
	Reason    string            `json:"reason"`
	RefundAll bool              `json:"refund_all"`
	Items     []RefundSelection `json:"items"`
}

func (i RefundInput) Normalize() (RefundInput, error) {
	i.Reason = strings.TrimSpace(i.Reason)
	if !utf8.ValidString(i.Reason) || utf8.RuneCountInString(i.Reason) < 1 || utf8.RuneCountInString(i.Reason) > 500 {
		return i, ErrInvalidInput
	}
	for _, r := range i.Reason {
		if unicode.IsControl(r) {
			return i, ErrInvalidInput
		}
	}
	if i.RefundAll {
		if i.Items != nil {
			return i, ErrInvalidInput
		}
		return i, nil
	}
	if len(i.Items) < 1 || len(i.Items) > MaxSelections {
		return i, ErrInvalidInput
	}
	i.Items = slices.Clone(i.Items)
	for n := range i.Items {
		id, err := dining.NormalizeID(i.Items[n].PaymentAllocationID)
		if err != nil || i.Items[n].Quantity < 1 || i.Items[n].Quantity > dining.MaxOrderQuantity {
			return i, ErrInvalidInput
		}
		i.Items[n].PaymentAllocationID = id
	}
	slices.SortFunc(i.Items, func(a, b RefundSelection) int { return strings.Compare(a.PaymentAllocationID, b.PaymentAllocationID) })
	for n := 1; n < len(i.Items); n++ {
		if i.Items[n].PaymentAllocationID == i.Items[n-1].PaymentAllocationID {
			return i, ErrInvalidInput
		}
	}
	return i, nil
}

func (i RefundInput) Fingerprint() ([]byte, error) {
	i, err := i.Normalize()
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(i)
	if err != nil {
		return nil, ErrInvalidInput
	}
	sum := sha256.Sum256(data)
	return sum[:], nil
}

type RefundableAllocation struct {
	PaymentAllocationID string `json:"payment_allocation_id"`
	OrderItemID         string `json:"order_item_id"`
	UnitPriceCents      int64  `json:"unit_price_cents"`
	PaidQty             int64  `json:"paid_qty"`
	RefundedQty         int64  `json:"refunded_qty"`
	RemainingQty        int64  `json:"remaining_qty"`
	RemainingCents      int64  `json:"remaining_cents"`
}
type RefundableBalance struct {
	Quantity    int64                  `json:"quantity"`
	AmountCents int64                  `json:"amount_cents"`
	Currency    string                 `json:"currency"`
	Allocations []RefundableAllocation `json:"allocations"`
}
type RefundAllocation struct {
	ID                  string `json:"id"`
	PaymentAllocationID string `json:"payment_allocation_id"`
	OrderItemID         string `json:"order_item_id"`
	Quantity            int64  `json:"quantity"`
	UnitPriceCents      int64  `json:"unit_price_cents"`
	AmountCents         int64  `json:"amount_cents"`
}
type Refund struct {
	ID          string             `json:"id"`
	PaymentID   string             `json:"payment_id"`
	SessionID   string             `json:"session_id"`
	CollectedBy string             `json:"collected_by"`
	ProcessedBy string             `json:"processed_by"`
	Reason      string             `json:"reason"`
	AmountCents int64              `json:"amount_cents"`
	Currency    string             `json:"currency"`
	CreatedAt   time.Time          `json:"created_at"`
	Allocations []RefundAllocation `json:"allocations"`
}
type RefundReceipt struct {
	Refund     Refund            `json:"refund"`
	Refundable RefundableBalance `json:"refundable"`
}
type RefundPage struct {
	Items      []Refund          `json:"items"`
	Total      int64             `json:"total"`
	Limit      int               `json:"limit"`
	Offset     int               `json:"offset"`
	Refundable RefundableBalance `json:"refundable"`
}

func CalculateRefundable(lines []RefundableAllocation) (RefundableBalance, error) {
	b := RefundableBalance{Currency: "EUR", Allocations: slices.Clone(lines)}
	if b.Allocations == nil {
		b.Allocations = []RefundableAllocation{}
	}
	slices.SortFunc(b.Allocations, func(a, c RefundableAllocation) int {
		return strings.Compare(a.PaymentAllocationID, c.PaymentAllocationID)
	})
	for n := range b.Allocations {
		a := &b.Allocations[n]
		if a.PaidQty < 1 || a.PaidQty > dining.MaxOrderQuantity || a.RefundedQty < 0 || a.RefundedQty > a.PaidQty {
			return b, ErrInvalidInput
		}
		a.RemainingQty = a.PaidQty - a.RefundedQty
		amount, err := dining.CheckedMultiply(a.UnitPriceCents, a.RemainingQty)
		if err != nil || b.AmountCents > math.MaxInt64-amount || b.Quantity > math.MaxInt64-a.RemainingQty {
			return b, ErrInvalidInput
		}
		a.RemainingCents = amount
		b.AmountCents += amount
		b.Quantity += a.RemainingQty
	}
	return b, nil
}

func AllocateRefund(lines []RefundableAllocation, input RefundInput) ([]RefundAllocation, int64, error) {
	input, err := input.Normalize()
	if err != nil {
		return nil, 0, err
	}
	balance, err := CalculateRefundable(lines)
	if err != nil {
		return nil, 0, err
	}
	byID := make(map[string]RefundableAllocation, len(lines))
	for _, line := range balance.Allocations {
		byID[line.PaymentAllocationID] = line
	}
	selected := input.Items
	if input.RefundAll {
		selected = make([]RefundSelection, 0, len(lines))
		for _, line := range balance.Allocations {
			if line.RemainingQty > 0 {
				selected = append(selected, RefundSelection{PaymentAllocationID: line.PaymentAllocationID, Quantity: line.RemainingQty})
			}
		}
	}
	if len(selected) == 0 {
		return nil, 0, ErrConflict
	}
	result := make([]RefundAllocation, 0, len(selected))
	var total int64
	for _, s := range selected {
		line, ok := byID[s.PaymentAllocationID]
		if !ok {
			return nil, 0, ErrNotFound
		}
		if s.Quantity > line.RemainingQty {
			return nil, 0, ErrConflict
		}
		amount, err := dining.CheckedMultiply(line.UnitPriceCents, s.Quantity)
		if err != nil || total > math.MaxInt64-amount {
			return nil, 0, ErrInvalidInput
		}
		total += amount
		result = append(result, RefundAllocation{PaymentAllocationID: line.PaymentAllocationID, OrderItemID: line.OrderItemID,
			Quantity: s.Quantity, UnitPriceCents: line.UnitPriceCents, AmountCents: amount})
	}
	return result, total, nil
}
