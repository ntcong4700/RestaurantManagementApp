package application

import (
	"context"
	"time"

	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/menu/domain"
)

type Authenticator interface {
	Authenticate(context.Context, string) (auth.Principal, error)
}

type TokenDigester interface {
	Digest(string, string) ([]byte, error)
}

type Store interface {
	CreateCategory(context.Context, auth.Actor, string, time.Time) (domain.Category, error)
	UpdateCategory(context.Context, auth.Actor, string, domain.CategoryPatch, time.Time) (domain.Category, error)
	DeleteCategory(context.Context, auth.Actor, string, int, time.Time) error
	ListCategories(context.Context, auth.Actor, domain.Filter, time.Time) (domain.CategoryPage, error)
	CreateItem(context.Context, auth.Actor, domain.NewItem, time.Time) (domain.Item, error)
	UpdateItem(context.Context, auth.Actor, string, domain.ItemPatch, time.Time) (domain.Item, error)
	DeleteItem(context.Context, auth.Actor, string, time.Time) error
	ListItems(context.Context, auth.Actor, domain.Filter, time.Time) (domain.ItemPage, error)
	Import(context.Context, auth.Actor, []domain.ImportCategory, time.Time) (domain.ImportResult, error)
}

type Service struct {
	auth   Authenticator
	tokens TokenDigester
	store  Store
	now    func() time.Time
}

func NewService(auth Authenticator, tokens TokenDigester, store Store, now func() time.Time) *Service {
	return &Service{auth: auth, tokens: tokens, store: store, now: now}
}

func (s *Service) authorize(ctx context.Context, access string, rootOnly bool) (auth.Actor, error) {
	principal, err := s.auth.Authenticate(ctx, access)
	if err != nil {
		return auth.Actor{}, err
	}
	if err := principal.User.RequireBusinessAccess(rootOnly); err != nil {
		return auth.Actor{}, err
	}
	hash, err := s.tokens.Digest(access, "a")
	if err != nil {
		return auth.Actor{}, auth.ErrUnauthorized
	}
	return auth.Actor{UserID: principal.User.ID, SessionID: principal.SessionID, AccessHash: hash}, nil
}

func (s *Service) CheckAccess(ctx context.Context, access string, rootOnly bool) error {
	_, err := s.authorize(ctx, access, rootOnly)
	return err
}

func (s *Service) currentTime() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

func (s *Service) CreateCategory(ctx context.Context, access, name string) (domain.Category, error) {
	actor, err := s.authorize(ctx, access, true)
	if err != nil {
		return domain.Category{}, err
	}
	name, err = domain.NormalizeName(name)
	if err != nil {
		return domain.Category{}, err
	}
	return s.store.CreateCategory(ctx, actor, name, s.currentTime())
}

func (s *Service) UpdateCategory(ctx context.Context, access, id string, patch domain.CategoryPatch) (domain.Category, error) {
	actor, err := s.authorize(ctx, access, true)
	if err != nil {
		return domain.Category{}, err
	}
	id, err = domain.NormalizeID(id)
	if err != nil {
		return domain.Category{}, err
	}
	patch, err = patch.Normalize()
	if err != nil {
		return domain.Category{}, err
	}
	return s.store.UpdateCategory(ctx, actor, id, patch, s.currentTime())
}

// DeleteCategory removes a category with its items. The caller states how many
// items it holds, so items nobody has seen are never deleted along with it.
func (s *Service) DeleteCategory(ctx context.Context, access, id string, items int) error {
	actor, err := s.authorize(ctx, access, true)
	if err != nil {
		return err
	}
	id, err = domain.NormalizeID(id)
	if err != nil {
		return err
	}
	return s.store.DeleteCategory(ctx, actor, id, items, s.currentTime())
}

func (s *Service) ListCategories(ctx context.Context, access string, filter domain.Filter) (domain.CategoryPage, error) {
	actor, err := s.authorize(ctx, access, filter.Administrative())
	if err != nil {
		return domain.CategoryPage{}, err
	}
	filter, err = filter.Normalize(true)
	if err != nil {
		return domain.CategoryPage{}, err
	}
	return s.store.ListCategories(ctx, actor, filter, s.currentTime())
}

func (s *Service) CreateItem(ctx context.Context, access string, input domain.NewItem) (domain.Item, error) {
	actor, err := s.authorize(ctx, access, true)
	if err != nil {
		return domain.Item{}, err
	}
	input, err = input.Normalize()
	if err != nil {
		return domain.Item{}, err
	}
	return s.store.CreateItem(ctx, actor, input, s.currentTime())
}

func (s *Service) UpdateItem(ctx context.Context, access, id string, patch domain.ItemPatch) (domain.Item, error) {
	actor, err := s.authorize(ctx, access, true)
	if err != nil {
		return domain.Item{}, err
	}
	id, err = domain.NormalizeID(id)
	if err != nil {
		return domain.Item{}, err
	}
	patch, err = patch.Normalize()
	if err != nil {
		return domain.Item{}, err
	}
	return s.store.UpdateItem(ctx, actor, id, patch, s.currentTime())
}

// DeleteItem removes an item from the menu for good; bills that contain it do not change.
func (s *Service) DeleteItem(ctx context.Context, access, id string) error {
	actor, err := s.authorize(ctx, access, true)
	if err != nil {
		return err
	}
	id, err = domain.NormalizeID(id)
	if err != nil {
		return err
	}
	return s.store.DeleteItem(ctx, actor, id, s.currentTime())
}

// Import adds or updates items by number, all or nothing. Items not listed stay as they are.
func (s *Service) Import(ctx context.Context, access string, categories []domain.ImportCategory) (domain.ImportResult, error) {
	actor, err := s.authorize(ctx, access, true)
	if err != nil {
		return domain.ImportResult{}, err
	}
	categories, err = domain.NormalizeImport(categories)
	if err != nil {
		return domain.ImportResult{}, err
	}
	return s.store.Import(ctx, actor, categories, s.currentTime())
}

func (s *Service) ListItems(ctx context.Context, access string, filter domain.Filter) (domain.ItemPage, error) {
	actor, err := s.authorize(ctx, access, filter.Administrative())
	if err != nil {
		return domain.ItemPage{}, err
	}
	filter, err = filter.Normalize(false)
	if err != nil {
		return domain.ItemPage{}, err
	}
	return s.store.ListItems(ctx, actor, filter, s.currentTime())
}
