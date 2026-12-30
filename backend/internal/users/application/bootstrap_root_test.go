package application

import (
	"context"
	"errors"
	"testing"
)

type fakeStore struct {
	called bool
	hash   string
	err    error
}

func (s *fakeStore) CreateRoot(_ context.Context, _, hash string) (string, error) {
	s.called, s.hash = true, hash
	return "root-id", s.err
}

type fakeHasher struct{ called bool }

func (h *fakeHasher) Hash([]byte) (string, error) {
	h.called = true
	return "encoded-hash", nil
}

func TestBootstrapValidatesBeforeHashing(t *testing.T) {
	for _, tt := range []struct {
		username string
		password string
	}{{"bad user", "long-enough-password"}, {"valid_user", "short"}} {
		store, hasher := &fakeStore{}, &fakeHasher{}
		_, err := NewBootstrapRoot(store, hasher).Execute(context.Background(), tt.username, []byte(tt.password))
		if err == nil || store.called || hasher.called {
			t.Fatal("invalid credentials must not be hashed or persisted")
		}
	}
}

func TestBootstrapPassesOnlyHashToStore(t *testing.T) {
	store, hasher := &fakeStore{}, &fakeHasher{}
	id, err := NewBootstrapRoot(store, hasher).Execute(context.Background(), "owner", []byte("long-enough-password"))
	if err != nil || id != "root-id" || store.hash != "encoded-hash" {
		t.Fatal("bootstrap must persist the hash, not the password")
	}
}

func TestBootstrapSanitizesUnexpectedErrors(t *testing.T) {
	store := &fakeStore{err: errors.New("database password=secret")}
	_, err := NewBootstrapRoot(store, &fakeHasher{}).Execute(context.Background(), "owner", []byte("long-enough-password"))
	if !errors.Is(err, ErrBootstrapFailed) {
		t.Fatalf("expected sanitized error, got %v", err)
	}
}

func TestBootstrapRespectsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store, hasher := &fakeStore{}, &fakeHasher{}
	if _, err := NewBootstrapRoot(store, hasher).Execute(ctx, "owner", []byte("long-enough-password")); err == nil || store.called || hasher.called {
		t.Fatal("cancelled bootstrap must not hash or persist")
	}
}
