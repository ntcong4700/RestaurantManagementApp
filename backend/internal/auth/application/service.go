package application

import (
	"context"
	"errors"
	"time"

	"restaurant-management-app/internal/auth/domain"
	users "restaurant-management-app/internal/users/domain"
)

type Store interface {
	FindByUsername(context.Context, string) (domain.Credentials, error)
	FindByID(context.Context, string) (domain.Credentials, error)
	CreateSession(context.Context, domain.Credentials, domain.Secrets, time.Time) (domain.Identity, error)
	RotateSession(context.Context, []byte, domain.Secrets, time.Time) (domain.Identity, time.Time, time.Time, error)
	Authenticate(context.Context, []byte, time.Time) (domain.Principal, error)
	Logout(context.Context, []byte, time.Time) error
	ChangePassword(context.Context, []byte, string, string, time.Time) error
}

type Passwords interface {
	Hash([]byte) (string, error)
	Verify(string, []byte) (bool, error)
}

type Tokens interface {
	Generate() (string, string, error)
	Digest(string, string) ([]byte, error)
}

type Service struct {
	store     Store
	passwords Passwords
	tokens    Tokens
	now       func() time.Time
	dummyHash string
}

// PostgreSQL timestamps have microsecond precision; responses and persisted
// expiry boundaries must describe the same instant.
func (s *Service) currentTime() time.Time {
	return s.now().UTC().Truncate(time.Microsecond)
}

func NewService(store Store, passwords Passwords, tokens Tokens, now func() time.Time) (*Service, error) {
	dummy, err := passwords.Hash([]byte("dummy-not-a-user-password"))
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	return &Service{store: store, passwords: passwords, tokens: tokens, now: now, dummyHash: dummy}, nil
}

func (s *Service) issue(now time.Time) (domain.Grant, domain.Secrets, error) {
	access, refresh, err := s.tokens.Generate()
	if err != nil {
		return domain.Grant{}, domain.Secrets{}, domain.ErrUnavailable
	}
	ah, err := s.tokens.Digest(access, "a")
	if err != nil {
		return domain.Grant{}, domain.Secrets{}, domain.ErrUnavailable
	}
	rh, err := s.tokens.Digest(refresh, "r")
	if err != nil {
		return domain.Grant{}, domain.Secrets{}, domain.ErrUnavailable
	}
	grant := domain.Grant{AccessToken: access, RefreshToken: refresh,
		AccessExpiresAt: now.Add(15 * time.Minute), RefreshExpiresAt: now.Add(7 * 24 * time.Hour)}
	return grant, domain.Secrets{AccessHash: ah, RefreshHash: rh,
		AccessExpiresAt: grant.AccessExpiresAt, RefreshExpiresAt: grant.RefreshExpiresAt}, nil
}

func (s *Service) Login(ctx context.Context, username string, password []byte) (domain.Grant, error) {
	if users.ValidateUsername(username) != nil || users.ValidatePassword(password) != nil {
		return domain.Grant{}, domain.ErrUnauthorized
	}
	credential, err := s.store.FindByUsername(ctx, username)
	hash := credential.PasswordHash
	if err != nil || credential.Status != "active" {
		hash = s.dummyHash
	}
	valid, verifyErr := s.passwords.Verify(hash, password)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return domain.Grant{}, domain.ErrUnavailable
	}
	if err != nil || verifyErr != nil || !valid || credential.Status != "active" {
		return domain.Grant{}, domain.ErrUnauthorized
	}
	now := s.currentTime()
	grant, secrets, err := s.issue(now)
	if err != nil {
		return domain.Grant{}, err
	}
	grant.User, err = s.store.CreateSession(ctx, credential, secrets, now)
	if err != nil {
		return domain.Grant{}, err
	}
	return grant, nil
}

func (s *Service) Refresh(ctx context.Context, raw string) (domain.Grant, error) {
	digest, err := s.tokens.Digest(raw, "r")
	if err != nil {
		return domain.Grant{}, domain.ErrUnauthorized
	}
	now := s.currentTime()
	grant, secrets, err := s.issue(now)
	if err != nil {
		return domain.Grant{}, err
	}
	grant.User, grant.AccessExpiresAt, grant.RefreshExpiresAt, err = s.store.RotateSession(ctx, digest, secrets, now)
	if err != nil {
		return domain.Grant{}, err
	}
	return grant, nil
}

func (s *Service) Authenticate(ctx context.Context, raw string) (domain.Principal, error) {
	digest, err := s.tokens.Digest(raw, "a")
	if err != nil {
		return domain.Principal{}, domain.ErrUnauthorized
	}
	return s.store.Authenticate(ctx, digest, s.currentTime())
}

func (s *Service) Logout(ctx context.Context, raw string) error {
	digest, err := s.tokens.Digest(raw, "a")
	if err != nil {
		return domain.ErrUnauthorized
	}
	return s.store.Logout(ctx, digest, s.currentTime())
}

func (s *Service) ChangePassword(ctx context.Context, access string, current, next []byte) error {
	principal, err := s.Authenticate(ctx, access)
	if err != nil {
		return err
	}
	if users.ValidatePassword(current) != nil {
		return domain.ErrUnauthorized
	}
	if users.ValidatePassword(next) != nil || string(current) == string(next) {
		return domain.ErrBadPassword
	}
	credential, err := s.store.FindByID(ctx, principal.User.ID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrUnauthorized
		}
		return domain.ErrUnavailable
	}
	valid, err := s.passwords.Verify(credential.PasswordHash, current)
	if err != nil || !valid {
		return domain.ErrUnauthorized
	}
	hash, err := s.passwords.Hash(next)
	if err != nil {
		return domain.ErrUnavailable
	}
	digest, err := s.tokens.Digest(access, "a")
	if err != nil {
		return domain.ErrUnauthorized
	}
	return s.store.ChangePassword(ctx, digest, credential.PasswordHash, hash, s.currentTime())
}
