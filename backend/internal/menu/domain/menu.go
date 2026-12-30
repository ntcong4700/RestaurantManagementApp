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
	ErrInvalidInput = errors.New("invalid menu input")
	ErrNotFound     = errors.New("menu resource not found")
	ErrConflict     = errors.New("menu number reserved or category inactive")
	ErrUnavailable  = errors.New("menu unavailable")
)

var numberPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,12}$`)
var idPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func NormalizeNumber(number string) (string, error) {
	if !numberPattern.MatchString(number) {
		return "", ErrInvalidInput
	}
	return strings.ToUpper(number), nil
}

func NormalizeID(id string) (string, error) {
	if !idPattern.MatchString(id) {
		return "", ErrInvalidInput
	}
	return strings.ToLower(id), nil
}

func NormalizeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 120 {
		return "", ErrInvalidInput
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", ErrInvalidInput
		}
	}
	return name, nil
}

type Category struct {
	ID        string
	Name      string
	Active    bool
	CreatedAt time.Time
}

type Item struct {
	ID         string
	MenuNumber string
	Name       string
	PriceCents int64
	Currency   string
	Active     bool
	Category   Category
	CreatedAt  time.Time
}

type NewItem struct {
	MenuNumber string
	Name       string
	PriceCents int64
	CategoryID string
}

func (i NewItem) Normalize() (NewItem, error) {
	var err error
	if i.MenuNumber, err = NormalizeNumber(i.MenuNumber); err != nil {
		return i, err
	}
	if i.Name, err = NormalizeName(i.Name); err != nil {
		return i, err
	}
	if i.CategoryID, err = NormalizeID(i.CategoryID); err != nil || i.PriceCents < 0 {
		return i, ErrInvalidInput
	}
	return i, nil
}

type CategoryPatch struct {
	Name   *string
	Active *bool
}

func (p CategoryPatch) Normalize() (CategoryPatch, error) {
	if p.Name == nil && p.Active == nil {
		return p, ErrInvalidInput
	}
	if p.Name != nil {
		name, err := NormalizeName(*p.Name)
		if err != nil {
			return p, err
		}
		p.Name = &name
	}
	return p, nil
}

type ItemPatch struct {
	Name       *string
	PriceCents *int64
	CategoryID *string
	Active     *bool
}

func (p ItemPatch) Normalize() (ItemPatch, error) {
	if p.Name == nil && p.PriceCents == nil && p.CategoryID == nil && p.Active == nil {
		return p, ErrInvalidInput
	}
	if p.Name != nil {
		name, err := NormalizeName(*p.Name)
		if err != nil {
			return p, err
		}
		p.Name = &name
	}
	if p.CategoryID != nil {
		id, err := NormalizeID(*p.CategoryID)
		if err != nil {
			return p, err
		}
		p.CategoryID = &id
	}
	if p.PriceCents != nil && *p.PriceCents < 0 {
		return p, ErrInvalidInput
	}
	return p, nil
}

type Filter struct {
	Limit      int
	Offset     int
	Active     string
	Query      string
	Number     string
	CategoryID string
}

func (f Filter) Administrative() bool { return f.Active == "false" || f.Active == "all" }

func (f Filter) Normalize(categories bool) (Filter, error) {
	if f.Active == "" {
		f.Active = "true"
	}
	if f.Limit < 1 || f.Limit > 100 || f.Offset < 0 || f.Offset > 10000 ||
		(f.Active != "true" && f.Active != "false" && f.Active != "all") ||
		(f.Query != "" && f.Number != "") || (categories && (f.Query != "" || f.Number != "" || f.CategoryID != "")) {
		return f, ErrInvalidInput
	}
	if f.Query != "" {
		f.Query = strings.TrimSpace(f.Query)
		if !utf8.ValidString(f.Query) || utf8.RuneCountInString(f.Query) < 1 || utf8.RuneCountInString(f.Query) > 100 {
			return f, ErrInvalidInput
		}
		for _, r := range f.Query {
			if unicode.IsControl(r) {
				return f, ErrInvalidInput
			}
		}
	}
	var err error
	if f.Number != "" {
		if f.Number, err = NormalizeNumber(f.Number); err != nil {
			return f, err
		}
	}
	if f.CategoryID != "" {
		if f.CategoryID, err = NormalizeID(f.CategoryID); err != nil {
			return f, err
		}
	}
	return f, nil
}

type CategoryPage struct {
	Items  []Category
	Total  int
	Limit  int
	Offset int
}

type ItemPage struct {
	Items  []Item
	Total  int
	Limit  int
	Offset int
}
