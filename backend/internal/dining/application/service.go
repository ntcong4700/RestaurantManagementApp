package application

import (
	"context"
	"time"

	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/dining/domain"
)

type Authenticator interface {
	Authenticate(context.Context, string) (auth.Principal, error)
}

type TokenDigester interface {
	Digest(string, string) ([]byte, error)
}

type Store interface {
	CreateTable(context.Context, auth.Actor, string, time.Time) (domain.Table, error)
	UpdateTable(context.Context, auth.Actor, string, domain.TablePatch, time.Time) (domain.Table, error)
	ListTables(context.Context, auth.Actor, domain.Filter, time.Time) (domain.TablePage, error)
	OpenSession(context.Context, auth.Actor, string, time.Time) (domain.Session, error)
	GetSession(context.Context, auth.Actor, string, time.Time) (domain.Session, error)
	AddItem(context.Context, auth.Actor, string, domain.AddItemInput, time.Time) (domain.OrderItem, error)
	CancelItem(context.Context, auth.Actor, string, string, domain.CancelInput, time.Time) (domain.CancellationResult, error)
	MoveSession(context.Context, auth.Actor, string, string, time.Time) (domain.Session, error)
	CloseSession(context.Context, auth.Actor, string, time.Time) (domain.Session, error)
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
	digest, err := s.tokens.Digest(access, "a")
	if err != nil {
		return auth.Actor{}, auth.ErrUnauthorized
	}
	return auth.Actor{UserID: principal.User.ID, SessionID: principal.SessionID, AccessHash: digest}, nil
}

func (s *Service) CheckAccess(ctx context.Context, access string, rootOnly bool) error {
	_, err := s.authorize(ctx, access, rootOnly)
	return err
}

func (s *Service) currentTime() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

func (s *Service) CreateTable(ctx context.Context, access, number string) (domain.Table, error) {
	actor, err := s.authorize(ctx, access, true)
	if err != nil {
		return domain.Table{}, err
	}
	number, err = domain.NormalizeNumber(number)
	if err != nil {
		return domain.Table{}, err
	}
	return s.store.CreateTable(ctx, actor, number, s.currentTime())
}

func (s *Service) UpdateTable(ctx context.Context, access, id string, patch domain.TablePatch) (domain.Table, error) {
	actor, err := s.authorize(ctx, access, true)
	if err != nil {
		return domain.Table{}, err
	}
	id, err = domain.NormalizeID(id)
	if err != nil {
		return domain.Table{}, err
	}
	patch, err = patch.Normalize()
	if err != nil {
		return domain.Table{}, err
	}
	return s.store.UpdateTable(ctx, actor, id, patch, s.currentTime())
}

func (s *Service) ListTables(ctx context.Context, access string, filter domain.Filter) (domain.TablePage, error) {
	actor, err := s.authorize(ctx, access, filter.Administrative())
	if err != nil {
		return domain.TablePage{}, err
	}
	filter, err = filter.Normalize()
	if err != nil {
		return domain.TablePage{}, err
	}
	return s.store.ListTables(ctx, actor, filter, s.currentTime())
}

func (s *Service) OpenSession(ctx context.Context, access, tableID string) (domain.Session, error) {
	actor, err := s.authorize(ctx, access, false)
	if err != nil {
		return domain.Session{}, err
	}
	tableID, err = domain.NormalizeID(tableID)
	if err != nil {
		return domain.Session{}, err
	}
	return s.store.OpenSession(ctx, actor, tableID, s.currentTime())
}

func (s *Service) GetSession(ctx context.Context, access, id string) (domain.Session, error) {
	actor, err := s.authorize(ctx, access, false)
	if err != nil {
		return domain.Session{}, err
	}
	id, err = domain.NormalizeID(id)
	if err != nil {
		return domain.Session{}, err
	}
	return s.store.GetSession(ctx, actor, id, s.currentTime())
}
