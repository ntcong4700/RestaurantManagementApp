package domain

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"time"

	dining "restaurant-management-app/internal/dining/domain"
)

var (
	ErrInvalidInput        = errors.New("invalid payment input")
	ErrNotFound            = errors.New("payment resource not found")
	ErrConflict            = errors.New("payment conflicts with current state")
	ErrIdempotencyConflict = errors.New("idempotency key already used with a different payload")
	ErrUnavailable         = errors.New("payments unavailable")
)

const MaxSelections = 100

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

func ValidKey(key string) bool { return keyPattern.MatchString(key) }

type Selection struct {
	OrderItemID string `json:"order_item_id"`
	Quantity    int64  `json:"quantity"`
}

type Input struct {
	Method string      `json:"method"`
	PayAll bool        `json:"pay_all"`
	Items  []Selection `json:"items"`
}

// Normalize defines semantic equality for idempotent retries. Do not mutate
// the caller's slice; normalization must also be safe when requests overlap.
func (i Input) Normalize() (Input, error) {
	if i.Method != "cash" && i.Method != "card" {
		return i, ErrInvalidInput
	}
	if i.PayAll {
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
		id, err := dining.NormalizeID(i.Items[n].OrderItemID)
		if err != nil || i.Items[n].Quantity < 1 || i.Items[n].Quantity > dining.MaxOrderQuantity {
			return i, ErrInvalidInput
		}
		i.Items[n].OrderItemID = id
	}
	slices.SortFunc(i.Items, func(a, b Selection) int {
		if a.OrderItemID < b.OrderItemID {
			return -1
		}
		if a.OrderItemID > b.OrderItemID {
			return 1
		}
		return 0
	})
	for n := 1; n < len(i.Items); n++ {
		if i.Items[n-1].OrderItemID == i.Items[n].OrderItemID {
			return i, ErrInvalidInput
		}
	}
	return i, nil
}

func (i Input) Fingerprint() ([]byte, error) {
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

type Allocation struct {
	ID             string `json:"id"`
	OrderItemID    string `json:"order_item_id"`
	Quantity       int64  `json:"quantity"`
	UnitPriceCents int64  `json:"unit_price_cents"`
	AmountCents    int64  `json:"amount_cents"`
}

type Payment struct {
	ID          string       `json:"id"`
	SessionID   string       `json:"session_id"`
	CollectedBy string       `json:"collected_by"`
	Method      string       `json:"method"`
	AmountCents int64        `json:"amount_cents"`
	Currency    string       `json:"currency"`
	CreatedAt   time.Time    `json:"created_at"`
	Allocations []Allocation `json:"allocations"`
}

type Balance struct {
	Quantity      int64  `json:"quantity"`
	AmountCents   int64  `json:"amount_cents"`
	Currency      string `json:"currency"`
	PaymentStatus string `json:"payment_status"`
	CanClose      bool   `json:"can_close"`
}

type Receipt struct {
	Payment   Payment `json:"payment"`
	Remaining Balance `json:"remaining"`
}

type Page struct {
	Items  []Payment `json:"items"`
	Total  int64     `json:"total"`
	Limit  int       `json:"limit"`
	Offset int       `json:"offset"`
}

type Filter struct{ Limit, Offset int }

func (f Filter) Valid() bool {
	return f.Limit >= 1 && f.Limit <= 100 && f.Offset >= 0 && f.Offset <= 10000
}

// Allocate uses only snapshot prices, not menu prices or client amounts.
// The caller must lock the session and lines before invoking it.
func Allocate(lines []dining.OrderItem, input Input) ([]Allocation, int64, error) {
	input, err := input.Normalize()
	if err != nil {
		return nil, 0, err
	}
	byID := make(map[string]dining.OrderItem, len(lines))
	for _, line := range lines {
		byID[line.ID] = line
	}
	selected := input.Items
	if input.PayAll {
		selected = make([]Selection, 0, len(lines))
		for _, line := range lines {
			if line.RemainingQty() > 0 {
				selected = append(selected, Selection{line.ID, line.RemainingQty()})
			}
		}
		slices.SortFunc(selected, func(a, b Selection) int {
			if a.OrderItemID < b.OrderItemID {
				return -1
			}
			if a.OrderItemID > b.OrderItemID {
				return 1
			}
			return 0
		})
	}
	if len(selected) == 0 {
		return nil, 0, ErrConflict
	}
	allocations := make([]Allocation, 0, len(selected))
	var total int64
	for _, s := range selected {
		line, ok := byID[s.OrderItemID]
		if !ok {
			return nil, 0, ErrNotFound
		}
		if s.Quantity > line.RemainingQty() {
			return nil, 0, ErrConflict
		}
		amount, err := dining.CheckedMultiply(line.UnitPriceCents, s.Quantity)
		if err != nil || total > math.MaxInt64-amount {
			return nil, 0, ErrInvalidInput
		}
		total += amount
		allocations = append(allocations, Allocation{OrderItemID: s.OrderItemID, Quantity: s.Quantity, UnitPriceCents: line.UnitPriceCents, AmountCents: amount})
	}
	return allocations, total, nil
}
