// Package token issues random opaque secrets and stores only SHA-256 digests.
package token

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"

	"restaurant-management-app/internal/auth/domain"
)

type Opaque struct{}

func (Opaque) Generate() (string, string, error) {
	newToken := func(prefix string) (string, error) {
		secret := make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return "", domain.ErrUnavailable
		}
		defer clear(secret)
		return prefix + base64.RawURLEncoding.EncodeToString(secret), nil
	}
	access, err := newToken("rma_a_")
	if err != nil {
		return "", "", err
	}
	refresh, err := newToken("rma_r_")
	return access, refresh, err
}

func (Opaque) Digest(raw, kind string) ([]byte, error) {
	prefix := "rma_" + kind + "_"
	if (kind != "a" && kind != "r") || len(raw) != len(prefix)+43 || raw[:len(prefix)] != prefix {
		return nil, domain.ErrUnauthorized
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw[len(prefix):])
	if err != nil || len(decoded) != 32 || base64.RawURLEncoding.EncodeToString(decoded) != raw[len(prefix):] {
		return nil, domain.ErrUnauthorized
	}
	sum := sha256.Sum256([]byte(raw))
	return sum[:], nil
}
