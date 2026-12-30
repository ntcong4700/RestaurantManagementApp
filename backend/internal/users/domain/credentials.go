package domain

import (
	"errors"
	"regexp"
)

var (
	ErrInvalidUsername   = errors.New("username must be 3-64 ASCII letters, digits, dots, underscores or hyphens, starting with a letter or digit")
	ErrInvalidPassword   = errors.New("password must contain 12-128 bytes")
	ErrRootAlreadyExists = errors.New("root account already exists; bootstrap cannot overwrite it")
	ErrUsernameTaken     = errors.New("username is already in use")
)

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{2,63}$`)

func ValidateUsername(username string) error {
	if !usernamePattern.MatchString(username) {
		return ErrInvalidUsername
	}
	return nil
}

func ValidatePassword(password []byte) error {
	if len(password) < 12 || len(password) > 128 {
		return ErrInvalidPassword
	}
	return nil
}
