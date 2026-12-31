package domain

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestLocalCalendarBoundariesAndDST(t *testing.T) {
	for _, tt := range []struct {
		date, start, end string
		hours            time.Duration
	}{
		{"2026-03-29", "2026-03-28T23:00:00Z", "2026-03-29T22:00:00Z", 23},
		{"2026-10-25", "2026-10-24T22:00:00Z", "2026-10-25T23:00:00Z", 25},
		{"2026-12-31", "2026-12-30T23:00:00Z", "2026-12-31T23:00:00Z", 24},
	} {
		windows, err := (Filter{From: tt.date, To: tt.date, Limit: 20}).Windows()
		if err != nil || len(windows) != 1 {
			t.Fatal(err)
		}
		if windows[0].Start.Format(time.RFC3339) != tt.start || windows[0].End.Format(time.RFC3339) != tt.end ||
			windows[0].End.Sub(windows[0].Start) != tt.hours*time.Hour {
			t.Fatal("incorrect local-day boundary", tt.date)
		}
	}
	windows, err := (Filter{From: "2026-03-28", To: "2026-03-30", Limit: 20}).Windows()
	if err != nil || len(windows) != 3 || windows[2].End.Sub(windows[0].Start) != 71*time.Hour {
		t.Fatal("range used fixed 24-hour days")
	}
	for n := 1; n < len(windows); n++ {
		if !windows[n-1].End.Equal(windows[n].Start) {
			t.Fatal("day windows overlap or leave gaps")
		}
	}
}

func TestReportFilterBounds(t *testing.T) {
	for _, f := range []Filter{
		{From: "", To: "2026-01-01", Limit: 20}, {From: "2026-01-01", To: "", Limit: 20},
		{From: "2025-02-29", To: "2025-03-01", Limit: 20}, {From: "2026-1-01", To: "2026-01-01", Limit: 20},
		{From: "2026-01-02", To: "2026-01-01", Limit: 20}, {From: "2026-01-01", To: "2026-02-01", Limit: 20},
		{From: "1899-12-31", To: "1900-01-01", Limit: 20}, {From: "9999-01-01", To: "9999-01-01", Limit: 20},
		{From: "2026-01-01", To: "2026-01-01", Limit: 0}, {From: "2026-01-01", To: "2026-01-01", Limit: 101},
		{From: "2026-01-01", To: "2026-01-01", Limit: 20, Offset: -1}, {From: "2026-01-01", To: "2026-01-01", Limit: 20, Offset: 10001},
	} {
		if _, err := f.Windows(); !errors.Is(err, ErrInvalidInput) {
			t.Fatal("invalid report filter accepted", f)
		}
	}
	windows, err := (Filter{From: "2026-01-01", To: "2026-01-31", Limit: 100, Offset: 10000}).Windows()
	if err != nil || len(windows) != 31 {
		t.Fatal("maximum supported filter rejected")
	}
	if _, err := (Filter{From: "2024-02-29", To: "2024-02-29", Limit: 20}).Windows(); err != nil {
		t.Fatal("valid leap day rejected")
	}
}

func TestCollectionTotalsNegativeNetAndCheckedAddition(t *testing.T) {
	var totals Totals
	if err := totals.Add(Totals{GrossCollectedCents: 100, RefundsCents: 300, PaymentCount: 1, RefundCount: 2}); err != nil || totals.NetCollectedCents != -200 {
		t.Fatal("negative net rejected")
	}
	totals = Totals{GrossCollectedCents: math.MaxInt64}
	original := totals
	if err := totals.Add(Totals{GrossCollectedCents: 1}); !errors.Is(err, ErrOverflow) || totals != original {
		t.Fatal("overflow wrapped or mutated result")
	}
	if err := totals.Add(Totals{RefundsCents: -1}); !errors.Is(err, ErrUnavailable) {
		t.Fatal("negative financial header accepted")
	}
	totals = Totals{}
	if err := totals.Add(Totals{RefundsCents: math.MaxInt64}); err != nil || totals.NetCollectedCents != -math.MaxInt64 {
		t.Fatal("signed net limit incorrect")
	}
}
