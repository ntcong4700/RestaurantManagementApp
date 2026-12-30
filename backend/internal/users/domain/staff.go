package domain

import (
	"errors"
	"regexp"
	"time"
)

var (
	ErrForbidden              = errors.New("root permission required; root/self targets cannot be managed")
	ErrPasswordChangeRequired = errors.New("password change required")
	ErrInvalidStaffInput      = errors.New("invalid staff input")
	ErrStaffNotFound          = errors.New("staff not found")
	ErrStaffUnavailable       = errors.New("staff management unavailable")
)

var userIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func ValidUserID(id string) bool { return userIDPattern.MatchString(id) }

type Staff struct {
	ID                 string
	Username           string
	Role               string
	Status             string
	MustChangePassword bool
	CreatedAt          time.Time
	DisabledAt         *time.Time
}

// Actor is created from a live authenticated session, never decoded from JSON.
// The store revalidates the access digest, role and state inside its transaction.
type Actor struct {
	UserID     string
	SessionID  string
	AccessHash []byte
}

type StaffFilter struct {
	Limit  int
	Offset int
	Status string
}

func (f StaffFilter) Validate() error {
	if f.Limit < 1 || f.Limit > 100 || f.Offset < 0 || f.Offset > 10000 ||
		(f.Status != "" && f.Status != "active" && f.Status != "disabled") {
		return ErrInvalidStaffInput
	}
	return nil
}

type StaffPage struct {
	Items  []Staff
	Total  int
	Limit  int
	Offset int
}
