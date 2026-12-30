package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"restaurant-management-app/internal/auth/adapters/token"
	"restaurant-management-app/internal/auth/domain"
)

type fakeStore struct {
	Store
	credential domain.Credentials
	findErr    error
	created    bool
	secrets    domain.Secrets
}

func (s *fakeStore) FindByUsername(context.Context, string) (domain.Credentials, error) {
	return s.credential, s.findErr
}

func (s *fakeStore) CreateSession(_ context.Context, _ domain.Credentials, secrets domain.Secrets, _ time.Time) (domain.Identity, error) {
	s.created, s.secrets = true, secrets
	return s.credential.User, nil
}

type fakePasswords struct{ verifiedHash string }

func (*fakePasswords) Hash([]byte) (string, error) { return "dummy-hash", nil }
func (p *fakePasswords) Verify(hash string, secret []byte) (bool, error) {
	p.verifiedHash = hash
	return string(secret) == "correct-password", nil
}

func TestLoginUsesDummyHashForMissingOrDisabledUsers(t *testing.T) {
	for _, tt := range []struct {
		status string
		err    error
	}{
		{"", domain.ErrNotFound}, {"disabled", nil},
	} {
		store := &fakeStore{credential: domain.Credentials{Status: tt.status, PasswordHash: "real-hash"}, findErr: tt.err}
		passwords := &fakePasswords{}
		service, err := NewService(store, passwords, token.Opaque{}, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		_, err = service.Login(context.Background(), "owner", []byte("correct-password"))
		if !errors.Is(err, domain.ErrUnauthorized) || passwords.verifiedHash != "dummy-hash" || store.created {
			t.Fatal("missing/disabled users must do dummy work and receive a generic denial")
		}
	}
}

func TestLoginStoresDigestsAndFixedExpiries(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	store := &fakeStore{credential: domain.Credentials{User: domain.Identity{ID: "user", Role: "staff"}, Status: "active", PasswordHash: "real-hash"}}
	service, err := NewService(store, &fakePasswords{}, token.Opaque{}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	grant, err := service.Login(context.Background(), "owner", []byte("correct-password"))
	if err != nil || !store.created || len(store.secrets.AccessHash) != 32 || len(store.secrets.RefreshHash) != 32 {
		t.Fatal("login must store token digests")
	}
	if !grant.AccessExpiresAt.Equal(now.Add(15*time.Minute)) || !grant.RefreshExpiresAt.Equal(now.Add(7*24*time.Hour)) {
		t.Fatal("unexpected session expiry policy")
	}
	if string(store.secrets.AccessHash) == grant.AccessToken || string(store.secrets.RefreshHash) == grant.RefreshToken {
		t.Fatal("raw tokens reached the store")
	}
}
