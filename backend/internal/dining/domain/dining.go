package domain

import (
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrInvalidInput = errors.New("invalid dining input")
	ErrNotFound     = errors.New("dining resource not found")
	ErrConflict     = errors.New("duplicate table number or table unavailable")
	ErrUnavailable  = errors.New("dining unavailable")
)

var idPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func NormalizeID(id string) (string, error) {
	if !idPattern.MatchString(id) {
		return "", ErrInvalidInput
	}
	return strings.ToLower(id), nil
}

func NormalizeNumber(number string) (string, error) {
	number = strings.TrimSpace(number)
	if !utf8.ValidString(number) || utf8.RuneCountInString(number) < 1 || utf8.RuneCountInString(number) > 64 {
		return "", ErrInvalidInput
	}
	for _, r := range number {
		if unicode.IsControl(r) {
			return "", ErrInvalidInput
		}
	}
	return number, nil
}

type Table struct {
	ID               string
	Number           string
	Active           bool
	Status           string
	CurrentSessionID *string
	CreatedAt        time.Time
}

type Session struct {
	ID       string
	Table    Table
	Status   string
	OpenedBy string
	OpenedAt time.Time
	ClosedAt *time.Time
	Items    []OrderItem
	Totals   OrderTotals
}

type TablePatch struct {
	Number *string
	Active *bool
}

func (p TablePatch) Normalize() (TablePatch, error) {
	if p.Number == nil && p.Active == nil {
		return p, ErrInvalidInput
	}
	if p.Number != nil {
		number, err := NormalizeNumber(*p.Number)
		if err != nil {
			return p, err
		}
		p.Number = &number
	}
	return p, nil
}

type Filter struct {
	Limit  int
	Offset int
	Active string
	Status string
}

func (f Filter) Administrative() bool { return f.Active == "false" || f.Active == "all" }

func (f Filter) Normalize() (Filter, error) {
	if f.Active == "" {
		f.Active = "true"
	}
	if f.Limit < 1 || f.Limit > 100 || f.Offset < 0 || f.Offset > 10000 ||
		(f.Active != "true" && f.Active != "false" && f.Active != "all") ||
		(f.Status != "" && f.Status != "available" && f.Status != "occupied") {
		return f, ErrInvalidInput
	}
	return f, nil
}

type TablePage struct {
	Items  []Table
	Total  int
	Limit  int
	Offset int
}
