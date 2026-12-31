package application

import (
	"context"
	"time"

	auth "restaurant-management-app/internal/auth/domain"
	dining "restaurant-management-app/internal/dining/domain"
	"restaurant-management-app/internal/payments/domain"
)

type Authenticator interface {
	Authenticate(context.Context, string) (auth.Principal, error)
}
type TokenDigester interface {
	Digest(string, string) ([]byte, error)
}
type Store interface {
	Create(context.Context, auth.Actor, string, string, domain.Input, time.Time, time.Duration) (domain.Receipt, error)
	List(context.Context, auth.Actor, string, domain.Filter, time.Time) (domain.Page, error)
	CreateRefund(context.Context, auth.Actor, string, string, domain.RefundInput, time.Time, time.Duration) (domain.RefundReceipt, error)
	ListRefunds(context.Context, auth.Actor, string, domain.Filter, time.Time) (domain.RefundPage, error)
}

type Service struct {
	auth      Authenticator
	tokens    TokenDigester
	store     Store
	now       func() time.Time
	retention time.Duration
}

func NewService(auth Authenticator, tokens TokenDigester, store Store, now func() time.Time, retention time.Duration) (*Service, error) {
	if retention < 24*time.Hour || retention > 8760*time.Hour {
		return nil, domain.ErrInvalidInput
	}
	return &Service{auth: auth, tokens: tokens, store: store, now: now, retention: retention}, nil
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

func (s *Service) CheckAccess(ctx context.Context, access string) error {
	_, err := s.authorize(ctx, access, false)
	return err
}

func (s *Service) Create(ctx context.Context, access, sessionID, key string, input domain.Input) (domain.Receipt, error) {
	actor, err := s.authorize(ctx, access, false)
	if err != nil {
		return domain.Receipt{}, err
	}
	sessionID, err = dining.NormalizeID(sessionID)
	if err != nil || !domain.ValidKey(key) {
		return domain.Receipt{}, domain.ErrInvalidInput
	}
	input, err = input.Normalize()
	if err != nil {
		return domain.Receipt{}, err
	}
	return s.store.Create(ctx, actor, sessionID, key, input, s.now().UTC().Truncate(time.Microsecond), s.retention)
}

func (s *Service) List(ctx context.Context, access, sessionID string, filter domain.Filter) (domain.Page, error) {
	actor, err := s.authorize(ctx, access, false)
	if err != nil {
		return domain.Page{}, err
	}
	sessionID, err = dining.NormalizeID(sessionID)
	if err != nil || !filter.Valid() {
		return domain.Page{}, domain.ErrInvalidInput
	}
	return s.store.List(ctx, actor, sessionID, filter, s.now().UTC().Truncate(time.Microsecond))
}
