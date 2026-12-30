// Package password implements password hashing using the established
// golang.org/x/crypto Argon2id implementation, not a custom algorithm.
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

type Parameters struct {
	MemoryKiB   uint32
	Iterations  uint32
	Parallelism uint8
}

func DefaultParameters() Parameters {
	return Parameters{MemoryKiB: 64 * 1024, Iterations: 3, Parallelism: 2}
}

func ParametersFromEnv(getenv func(string) string) (Parameters, error) {
	p := DefaultParameters()
	for _, field := range []struct {
		name string
		set  func(uint64)
		bits int
	}{
		{"ARGON2_MEMORY_KIB", func(v uint64) { p.MemoryKiB = uint32(v) }, 32},
		{"ARGON2_ITERATIONS", func(v uint64) { p.Iterations = uint32(v) }, 32},
		{"ARGON2_PARALLELISM", func(v uint64) { p.Parallelism = uint8(v) }, 8},
	} {
		if raw := getenv(field.name); raw != "" {
			n, err := strconv.ParseUint(raw, 10, field.bits)
			if err != nil {
				return Parameters{}, errors.New("invalid Argon2id parameter configuration")
			}
			field.set(n)
		}
	}
	if err := p.validate(); err != nil {
		return Parameters{}, err
	}
	return p, nil
}

func (p Parameters) validate() error {
	if p.MemoryKiB < 19*1024 || p.MemoryKiB > 256*1024 ||
		p.Iterations < 2 || p.Iterations > 10 || p.Parallelism < 1 || p.Parallelism > 8 {
		return errors.New("Argon2id requires memory 19456-262144 KiB, iterations 2-10, parallelism 1-8")
	}
	return nil
}

type Hasher struct{ params Parameters }

func New(params Parameters) (*Hasher, error) {
	if err := params.validate(); err != nil {
		return nil, err
	}
	return &Hasher{params: params}, nil
}

func (h *Hasher) Hash(password []byte) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", errors.New("could not generate password salt")
	}
	p := h.params
	key := argon2.IDKey(password, salt, p.Iterations, p.MemoryKiB, p.Parallelism, 32)
	defer clear(key)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.MemoryKiB, p.Iterations, p.Parallelism,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// Verify accepts only the bounded PHC encoding emitted by this adapter.
// Malformed database hashes cannot request arbitrary memory or CPU work.
func (h *Hasher) Verify(encoded string, password []byte) (bool, error) {
	if len(encoded) > 256 || len(password) > 128 {
		return false, errors.New("invalid password hash input")
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false, errors.New("invalid password hash format")
	}
	var p Parameters
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.MemoryKiB, &p.Iterations, &p.Parallelism); err != nil ||
		p.validate() != nil || parts[3] != fmt.Sprintf("m=%d,t=%d,p=%d", p.MemoryKiB, p.Iterations, p.Parallelism) {
		return false, errors.New("invalid password hash parameters")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) != 16 {
		return false, errors.New("invalid password salt")
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expected) != 32 {
		return false, errors.New("invalid password hash")
	}
	actual := argon2.IDKey(password, salt, p.Iterations, p.MemoryKiB, p.Parallelism, 32)
	defer clear(actual)
	return subtle.ConstantTimeCompare(actual, expected) == 1, nil
}
