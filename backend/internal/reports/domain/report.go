package domain

import (
	"errors"
	"math"
	"time"
	_ "time/tzdata" // Keep the fixed business timezone available in minimal images.
)

var (
	ErrInvalidInput = errors.New("invalid report input")
	ErrOverflow     = errors.New("report aggregate exceeds int64")
	ErrUnavailable  = errors.New("reports unavailable")
)

const Timezone = "Europe/Berlin"
const MaxDays = 31

var berlin, timezoneError = time.LoadLocation(Timezone)

type Filter struct {
	From   string
	To     string
	Limit  int
	Offset int
}

// Windows are the sole source of date boundaries for SQL as well as output.
// PostgreSQL does not independently reinterpret dates with a second tzdb.
type Window struct {
	Date  string    `json:"date"`
	Start time.Time `json:"start_at"`
	End   time.Time `json:"end_at"`
}

func (f Filter) Windows() ([]Window, error) {
	if timezoneError != nil {
		return nil, ErrUnavailable
	}
	if f.Limit < 1 || f.Limit > 100 || f.Offset < 0 || f.Offset > 10000 {
		return nil, ErrInvalidInput
	}
	parse := func(value string) (time.Time, error) {
		if len(value) != 10 {
			return time.Time{}, ErrInvalidInput
		}
		date, err := time.ParseInLocation(time.DateOnly, value, berlin)
		if err != nil || date.Format(time.DateOnly) != value || date.Year() < 1900 || date.Year() > 9998 {
			return time.Time{}, ErrInvalidInput
		}
		return date, nil
	}
	from, err := parse(f.From)
	if err != nil {
		return nil, err
	}
	to, err := parse(f.To)
	if err != nil || to.Before(from) {
		return nil, ErrInvalidInput
	}
	windows := make([]Window, 0, MaxDays)
	for date := from; !date.After(to); {
		if len(windows) == MaxDays {
			return nil, ErrInvalidInput
		}
		next := date.AddDate(0, 0, 1)
		windows = append(windows, Window{Date: date.Format(time.DateOnly), Start: date.UTC(), End: next.UTC()})
		date = next
	}
	return windows, nil
}

type Totals struct {
	GrossCollectedCents int64 `json:"gross_collected_cents"`
	RefundsCents        int64 `json:"refunds_cents"`
	NetCollectedCents   int64 `json:"net_collected_cents"`
	PaymentCount        int64 `json:"payment_count"`
	RefundCount         int64 `json:"refund_count"`
}

// All inputs are nonnegative counters except derived net. Never sum nets:
// independently checked gross/refund sums define the final signed difference.
func (t *Totals) Add(other Totals) error {
	for _, field := range []struct {
		target *int64
		value  int64
	}{
		{&t.GrossCollectedCents, other.GrossCollectedCents}, {&t.RefundsCents, other.RefundsCents},
		{&t.PaymentCount, other.PaymentCount}, {&t.RefundCount, other.RefundCount},
	} {
		if field.value < 0 || *field.target < 0 {
			return ErrUnavailable
		}
		if *field.target > math.MaxInt64-field.value {
			return ErrOverflow
		}
	}
	t.GrossCollectedCents += other.GrossCollectedCents
	t.RefundsCents += other.RefundsCents
	t.PaymentCount += other.PaymentCount
	t.RefundCount += other.RefundCount
	t.NetCollectedCents = t.GrossCollectedCents - t.RefundsCents
	return nil
}

type Day struct {
	Date   string `json:"date"`
	Totals Totals `json:"totals"`
}
type Collector struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Status   string `json:"status"`
	Days     []Day  `json:"days"`
	Totals   Totals `json:"totals"`
}
type Report struct {
	From     string      `json:"from"`
	To       string      `json:"to"`
	Timezone string      `json:"timezone"`
	Currency string      `json:"currency"`
	StartAt  time.Time   `json:"start_at"`
	EndAt    time.Time   `json:"end_at"`
	Days     []Day       `json:"days"`
	Items    []Collector `json:"items"`
	Total    int64       `json:"total"`
	Limit    int         `json:"limit"`
	Offset   int         `json:"offset"`
	Totals   Totals      `json:"totals"`
}
