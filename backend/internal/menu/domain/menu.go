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

const (
	MaxSizes       = 10
	MaxImportItems = 1000
)

// Size is one orderable variant of an item. The tags are also the stored JSON.
type Size struct {
	Name       string `json:"name"`
	PriceCents int64  `json:"price_cents"`
}

func NormalizeSizeName(name string) (string, error) {
	name, err := NormalizeName(name)
	if err != nil || utf8.RuneCountInString(name) > 30 {
		return "", ErrInvalidInput
	}
	return name, nil
}

func normalizeSizes(sizes []Size) ([]Size, error) {
	if len(sizes) > MaxSizes {
		return nil, ErrInvalidInput
	}
	result := make([]Size, 0, len(sizes))
	seen := map[string]bool{}
	for _, size := range sizes {
		name, err := NormalizeSizeName(size.Name)
		if err != nil || size.PriceCents < 0 || seen[strings.ToLower(name)] {
			return nil, ErrInvalidInput
		}
		seen[strings.ToLower(name)] = true
		result = append(result, Size{Name: name, PriceCents: size.PriceCents})
	}
	return result, nil
}

// LowestPrice is the listed price of an item with sizes.
func LowestPrice(sizes []Size) int64 {
	lowest := sizes[0].PriceCents
	for _, size := range sizes[1:] {
		lowest = min(lowest, size.PriceCents)
	}
	return lowest
}

type Category struct {
	ID        string
	Name      string
	Position  int
	Active    bool
	CreatedAt time.Time
}

type Item struct {
	ID         string
	MenuNumber string
	Name       string
	PriceCents int64
	Sizes      []Size
	Currency   string
	Active     bool
	Category   Category
	CreatedAt  time.Time
}

type NewItem struct {
	MenuNumber string
	Name       string
	PriceCents int64 // ignored when there are sizes
	Sizes      []Size
	CategoryID string
}

func (i NewItem) Normalize() (NewItem, error) {
	var err error
	if i.CategoryID, err = NormalizeID(i.CategoryID); err != nil {
		return i, err
	}
	return i.normalizeContent()
}

func (i NewItem) normalizeContent() (NewItem, error) {
	var err error
	if i.MenuNumber, err = NormalizeNumber(i.MenuNumber); err != nil {
		return i, err
	}
	if i.Name, err = NormalizeName(i.Name); err != nil {
		return i, err
	}
	if i.Sizes, err = normalizeSizes(i.Sizes); err != nil {
		return i, err
	}
	if len(i.Sizes) > 0 {
		i.PriceCents = LowestPrice(i.Sizes)
	}
	if i.PriceCents < 0 {
		return i, ErrInvalidInput
	}
	return i, nil
}

// ImportCategory names a category; its items have no CategoryID yet.
type ImportCategory struct {
	Name  string
	Items []NewItem
}

type ImportResult struct {
	CategoriesCreated int
	Created           int
	Updated           int
	Unchanged         int
}

func NormalizeImport(categories []ImportCategory) ([]ImportCategory, error) {
	result := make([]ImportCategory, 0, len(categories))
	seen := map[string]bool{}
	for _, category := range categories {
		name, err := NormalizeName(category.Name)
		if err != nil {
			return nil, err
		}
		items := make([]NewItem, 0, len(category.Items))
		for _, item := range category.Items {
			if item, err = item.normalizeContent(); err != nil {
				return nil, err
			}
			if seen[item.MenuNumber] || len(seen) == MaxImportItems {
				return nil, ErrInvalidInput
			}
			seen[item.MenuNumber] = true
			items = append(items, item)
		}
		result = append(result, ImportCategory{Name: name, Items: items})
	}
	if len(seen) == 0 {
		return nil, ErrInvalidInput
	}
	return result, nil
}

type CategoryPatch struct {
	Name     *string
	Active   *bool
	Position *int // place in the menu from 1; other categories move over
}

func (p CategoryPatch) Normalize() (CategoryPatch, error) {
	if (p.Name == nil && p.Active == nil && p.Position == nil) || (p.Position != nil && *p.Position < 1) {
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
	Sizes      *[]Size // replaces all sizes; empty removes them
	CategoryID *string
	Active     *bool
}

func (p ItemPatch) Normalize() (ItemPatch, error) {
	if p.Name == nil && p.PriceCents == nil && p.Sizes == nil && p.CategoryID == nil && p.Active == nil {
		return p, ErrInvalidInput
	}
	if p.Sizes != nil {
		sizes, err := normalizeSizes(*p.Sizes)
		if err != nil || (len(sizes) > 0 && p.PriceCents != nil) {
			return p, ErrInvalidInput
		}
		p.Sizes = &sizes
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
