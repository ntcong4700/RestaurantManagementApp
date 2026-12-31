package domain

import (
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	menu "restaurant-management-app/internal/menu/domain"
)

const MaxOrderQuantity int64 = 1000000
const MaxSessionItems = 1000

type AddItemInput struct {
	MenuNumber *string
	MenuItemID *string
	Size       *string // required exactly when the item has sizes
	Quantity   int64
	Note       string // the guest's wish for this line; empty for none
}

func (i AddItemInput) Normalize() (AddItemInput, error) {
	if (i.MenuNumber == nil) == (i.MenuItemID == nil) || i.Quantity < 1 || i.Quantity > MaxOrderQuantity {
		return i, ErrInvalidInput
	}
	if i.MenuNumber != nil {
		number, err := menu.NormalizeNumber(*i.MenuNumber)
		if err != nil {
			return i, ErrInvalidInput
		}
		i.MenuNumber = &number
	} else {
		id, err := NormalizeID(*i.MenuItemID)
		if err != nil {
			return i, err
		}
		i.MenuItemID = &id
	}
	if i.Size != nil {
		size, err := menu.NormalizeSizeName(*i.Size)
		if err != nil {
			return i, ErrInvalidInput
		}
		i.Size = &size
	}
	i.Note = strings.TrimSpace(i.Note)
	if !utf8.ValidString(i.Note) || utf8.RuneCountInString(i.Note) > 200 || strings.ContainsFunc(i.Note, unicode.IsControl) {
		return i, ErrInvalidInput
	}
	return i, nil
}

type CancelInput struct {
	Quantity int64
	Reason   string
}

func (i CancelInput) Normalize() (CancelInput, error) {
	i.Reason = strings.TrimSpace(i.Reason)
	if i.Quantity < 1 || i.Quantity > MaxOrderQuantity || !utf8.ValidString(i.Reason) ||
		utf8.RuneCountInString(i.Reason) < 1 || utf8.RuneCountInString(i.Reason) > 500 {
		return i, ErrInvalidInput
	}
	for _, r := range i.Reason {
		if unicode.IsControl(r) {
			return i, ErrInvalidInput
		}
	}
	return i, nil
}

type OrderItem struct {
	ID                 string
	SessionID          string
	MenuItemID         string
	MenuNumberSnapshot string
	NameSnapshot       string
	UnitPriceCents     int64
	Currency           string
	OrderedQty         int64
	CancelledQty       int64
	PaidQty            int64
	Note               string
	CreatedBy          string
	CreatedAt          time.Time
}

func (i OrderItem) RemainingQty() int64 { return i.OrderedQty - i.CancelledQty - i.PaidQty }

func CheckedMultiply(price, quantity int64) (int64, error) {
	if price < 0 || quantity < 0 || (quantity > 0 && price > math.MaxInt64/quantity) {
		return 0, ErrInvalidInput
	}
	return price * quantity, nil
}

func checkedAdd(a, b int64) (int64, error) {
	if a < 0 || b < 0 || a > math.MaxInt64-b {
		return 0, ErrInvalidInput
	}
	return a + b, nil
}

type OrderTotals struct {
	OrderedQty     int64
	CancelledQty   int64
	PaidQty        int64
	RemainingQty   int64
	OrderedCents   int64
	CancelledCents int64
	PaidCents      int64
	RemainingCents int64
	PaymentStatus  string
}

func CalculateTotals(items []OrderItem) (OrderTotals, error) {
	t := OrderTotals{PaymentStatus: "unpaid"}
	for _, i := range items {
		if i.Currency != "EUR" || i.OrderedQty < 1 || i.OrderedQty > MaxOrderQuantity ||
			i.CancelledQty < 0 || i.CancelledQty > i.OrderedQty || i.PaidQty < 0 || i.PaidQty > i.OrderedQty-i.CancelledQty {
			return t, ErrInvalidInput
		}
		for _, field := range []struct {
			target *int64
			value  int64
		}{
			{&t.OrderedQty, i.OrderedQty}, {&t.CancelledQty, i.CancelledQty}, {&t.PaidQty, i.PaidQty}, {&t.RemainingQty, i.RemainingQty()},
		} {
			value, err := checkedAdd(*field.target, field.value)
			if err != nil {
				return t, err
			}
			*field.target = value
		}
		for _, field := range []struct {
			target   *int64
			quantity int64
		}{
			{&t.OrderedCents, i.OrderedQty}, {&t.CancelledCents, i.CancelledQty}, {&t.PaidCents, i.PaidQty}, {&t.RemainingCents, i.RemainingQty()},
		} {
			amount, err := CheckedMultiply(i.UnitPriceCents, field.quantity)
			if err != nil {
				return t, err
			}
			value, err := checkedAdd(*field.target, amount)
			if err != nil {
				return t, err
			}
			*field.target = value
		}
	}
	if t.PaidQty > 0 {
		t.PaymentStatus = "partially_paid"
		if t.RemainingQty == 0 {
			t.PaymentStatus = "paid"
		}
	}
	return t, nil
}

type Cancellation struct {
	ID          string
	OrderItemID string
	Quantity    int64
	Reason      string
	CancelledBy string
	CreatedAt   time.Time
}

type CancellationResult struct {
	Cancellation Cancellation
	Item         OrderItem
}
