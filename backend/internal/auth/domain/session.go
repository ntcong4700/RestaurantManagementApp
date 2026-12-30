package domain

import (
	"errors"
	"time"
)

var (
	ErrUnauthorized = errors.New("invalid credentials or session")
	ErrNotFound     = errors.New("user not found")
	ErrUnavailable  = errors.New("authentication unavailable")
	ErrBadPassword  = errors.New("new password must differ and contain 12-128 bytes")
)

type Identity struct {
	ID                 string
	Username           string
	Role               string
	MustChangePassword bool
}

type Credentials struct {
	User         Identity
	PasswordHash string
	Status       string
}

type Principal struct {
	SessionID string
	User      Identity
}

// Secrets contains only token digests; raw bearer secrets never enter the store.
type Secrets struct {
	AccessHash       []byte
	RefreshHash      []byte
	AccessExpiresAt  time.Time
	RefreshExpiresAt time.Time
}

type Grant struct {
	AccessToken      string
	RefreshToken     string
	AccessExpiresAt  time.Time
	RefreshExpiresAt time.Time
	User             Identity
}
