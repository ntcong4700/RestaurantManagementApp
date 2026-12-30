package application

import (
	"context"
	"errors"

	"restaurant-management-app/internal/users/domain"
)

var ErrBootstrapFailed = errors.New("root bootstrap failed")

// RootStore atomically persists the root and its audit event.
type RootStore interface {
	CreateRoot(ctx context.Context, username, passwordHash string) (string, error)
}

type PasswordHasher interface {
	Hash(password []byte) (string, error)
}

type BootstrapRoot struct {
	store  RootStore
	hasher PasswordHasher
}

func NewBootstrapRoot(store RootStore, hasher PasswordHasher) *BootstrapRoot {
	return &BootstrapRoot{store: store, hasher: hasher}
}

func (u *BootstrapRoot) Execute(ctx context.Context, username string, password []byte) (string, error) {
	if err := domain.ValidateUsername(username); err != nil {
		return "", err
	}
	if err := domain.ValidatePassword(password); err != nil {
		return "", err
	}
	if ctx.Err() != nil {
		return "", ErrBootstrapFailed
	}
	hash, err := u.hasher.Hash(password)
	if err != nil || ctx.Err() != nil {
		return "", ErrBootstrapFailed
	}
	id, err := u.store.CreateRoot(ctx, username, hash)
	if errors.Is(err, domain.ErrRootAlreadyExists) {
		return "", domain.ErrRootAlreadyExists
	}
	if errors.Is(err, domain.ErrUsernameTaken) {
		return "", domain.ErrUsernameTaken
	}
	if err != nil {
		return "", ErrBootstrapFailed
	}
	return id, nil
}
