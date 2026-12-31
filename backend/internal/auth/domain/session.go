package domain

import (
	"errors"
	"time"
)

var (
	ErrUnauthorized           = errors.New("invalid credentials or session")
	ErrNotFound               = errors.New("user not found")
	ErrUnavailable            = errors.New("authentication unavailable")
	ErrBadPassword            = errors.New("new password must differ and contain 12-128 bytes")
	ErrForbidden              = errors.New("permission denied")
	ErrPasswordChangeRequired = errors.New("password change required")
)

type Identity struct {
	ID                 string
	Username           string
	Role               string
	MustChangePassword bool
}

// RequireBusinessAccess is shared by protected business use cases. Auth
// endpoints intentionally remain available to complete a forced password change.
func (i Identity) RequireBusinessAccess(rootOnly bool) error {
	if (i.Role != "root" && i.Role != "staff") || (rootOnly && i.Role != "root") {
		return ErrForbidden
	}
	if i.MustChangePassword {
		return ErrPasswordChangeRequired
	}
	return nil
}

type Actor struct {
	UserID     string
	SessionID  string
	AccessHash []byte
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
