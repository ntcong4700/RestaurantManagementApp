package application

import (
	"context"
	"strings"
	"time"

	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/users/domain"
)

type Authenticator interface {
	Authenticate(context.Context, string) (auth.Principal, error)
}

type TokenDigester interface {
	Digest(string, string) ([]byte, error)
}

type StaffStore interface {
	CreateStaff(context.Context, domain.Actor, string, string, time.Time) (domain.Staff, error)
	ListStaff(context.Context, domain.Actor, domain.StaffFilter, time.Time) (domain.StaffPage, error)
	SetStaffStatus(context.Context, domain.Actor, string, string, time.Time) (domain.Staff, error)
	ResetStaffPassword(context.Context, domain.Actor, string, string, time.Time) error
}

type StaffService struct {
	auth      Authenticator
	tokens    TokenDigester
	passwords PasswordHasher
	store     StaffStore
	now       func() time.Time
}

func NewStaffService(auth Authenticator, tokens TokenDigester, passwords PasswordHasher, store StaffStore, now func() time.Time) *StaffService {
	return &StaffService{auth: auth, tokens: tokens, passwords: passwords, store: store, now: now}
}

func (s *StaffService) authorize(ctx context.Context, access string) (domain.Actor, error) {
	principal, err := s.auth.Authenticate(ctx, access)
	if err != nil {
		return domain.Actor{}, err
	}
	if principal.User.Role != "root" {
		return domain.Actor{}, domain.ErrForbidden
	}
	if principal.User.MustChangePassword {
		return domain.Actor{}, domain.ErrPasswordChangeRequired
	}
	hash, err := s.tokens.Digest(access, "a")
	if err != nil {
		return domain.Actor{}, auth.ErrUnauthorized
	}
	return domain.Actor{UserID: principal.User.ID, SessionID: principal.SessionID, AccessHash: hash}, nil
}

// CheckAccess lets the inbound adapter deny access before parsing sensitive
// request bodies. Every use case also authorizes itself for non-HTTP callers.
func (s *StaffService) CheckAccess(ctx context.Context, access string) error {
	_, err := s.authorize(ctx, access)
	return err
}

func (s *StaffService) currentTime() time.Time {
	return s.now().UTC().Truncate(time.Microsecond)
}

func (s *StaffService) Create(ctx context.Context, access, username string, password []byte) (domain.Staff, error) {
	actor, err := s.authorize(ctx, access)
	if err != nil {
		return domain.Staff{}, err
	}
	if err := domain.ValidateUsername(username); err != nil {
		return domain.Staff{}, err
	}
	if err := domain.ValidatePassword(password); err != nil {
		return domain.Staff{}, err
	}
	hash, err := s.passwords.Hash(password)
	if err != nil {
		return domain.Staff{}, domain.ErrStaffUnavailable
	}
	return s.store.CreateStaff(ctx, actor, username, hash, s.currentTime())
}

func (s *StaffService) List(ctx context.Context, access string, filter domain.StaffFilter) (domain.StaffPage, error) {
	actor, err := s.authorize(ctx, access)
	if err != nil {
		return domain.StaffPage{}, err
	}
	if err := filter.Validate(); err != nil {
		return domain.StaffPage{}, err
	}
	return s.store.ListStaff(ctx, actor, filter, s.currentTime())
}

func (s *StaffService) SetStatus(ctx context.Context, access, id, status string) (domain.Staff, error) {
	actor, err := s.authorize(ctx, access)
	if err != nil {
		return domain.Staff{}, err
	}
	if !domain.ValidUserID(id) || (status != "active" && status != "disabled") {
		return domain.Staff{}, domain.ErrInvalidStaffInput
	}
	id = strings.ToLower(id)
	if id == actor.UserID {
		return domain.Staff{}, domain.ErrForbidden
	}
	return s.store.SetStaffStatus(ctx, actor, id, status, s.currentTime())
}

func (s *StaffService) ResetPassword(ctx context.Context, access, id string, password []byte) error {
	actor, err := s.authorize(ctx, access)
	if err != nil {
		return err
	}
	if !domain.ValidUserID(id) {
		return domain.ErrInvalidStaffInput
	}
	id = strings.ToLower(id)
	if id == actor.UserID {
		return domain.ErrForbidden
	}
	if err := domain.ValidatePassword(password); err != nil {
		return err
	}
	hash, err := s.passwords.Hash(password)
	if err != nil {
		return domain.ErrStaffUnavailable
	}
	return s.store.ResetStaffPassword(ctx, actor, id, hash, s.currentTime())
}
