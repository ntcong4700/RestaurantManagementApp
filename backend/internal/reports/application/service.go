package application

import (
	"context"
	"time"

	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/reports/domain"
)

type Authenticator interface {
	Authenticate(context.Context, string) (auth.Principal, error)
}
type TokenDigester interface {
	Digest(string, string) ([]byte, error)
}
type Store interface {
	Daily(context.Context, auth.Actor, domain.Filter, time.Time) (domain.Report, error)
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
func (s *Service) authorize(ctx context.Context, access string) (auth.Actor, error) {
	principal, err := s.auth.Authenticate(ctx, access)
	if err != nil {
		return auth.Actor{}, err
	}
	if err := principal.User.RequireBusinessAccess(true); err != nil {
		return auth.Actor{}, err
	}
	hash, err := s.tokens.Digest(access, "a")
	if err != nil {
		return auth.Actor{}, auth.ErrUnauthorized
	}
	return auth.Actor{UserID: principal.User.ID, SessionID: principal.SessionID, AccessHash: hash}, nil
}
func (s *Service) CheckAccess(ctx context.Context, access string) error {
	_, err := s.authorize(ctx, access)
	return err
}
func (s *Service) Daily(ctx context.Context, access string, filter domain.Filter) (domain.Report, error) {
	actor, err := s.authorize(ctx, access)
	if err != nil {
		return domain.Report{}, err
	}
	if _, err := filter.Windows(); err != nil {
		return domain.Report{}, err
	}
	report, err := s.store.Daily(ctx, actor, filter, s.now().UTC().Truncate(time.Microsecond))
	if err != nil {
		return domain.Report{}, err
	}
	return report, nil
}
