package password

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"
)

func TestHashUsesArgon2idWithRandomSalt(t *testing.T) {
	params := Parameters{MemoryKiB: 19 * 1024, Iterations: 2, Parallelism: 1}
	hasher, err := New(params)
	if err != nil {
		t.Fatal(err)
	}
	password := []byte("long-enough-password")
	first, err := hasher.Hash(password)
	if err != nil {
		t.Fatal(err)
	}
	second, err := hasher.Hash(password)
	if err != nil || first == second {
		t.Fatal("each password hash must use a fresh random salt")
	}
	parts := strings.Split(first, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" || parts[3] != "m=19456,t=2,p=1" {
		t.Fatalf("invalid PHC encoding: %s", first)
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) != 16 {
		t.Fatal("invalid salt")
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) != 32 {
		t.Fatal("invalid derived key")
	}
	want := argon2.IDKey(password, salt, params.Iterations, params.MemoryKiB, params.Parallelism, 32)
	if !bytes.Equal(key, want) || strings.Contains(first, string(password)) {
		t.Fatal("hash does not match the supplied password")
	}
}

func TestParametersFromEnv(t *testing.T) {
	params, err := ParametersFromEnv(func(string) string { return "" })
	if err != nil || params != DefaultParameters() {
		t.Fatal("expected documented defaults")
	}
	for _, env := range []map[string]string{
		{"ARGON2_MEMORY_KIB": "1"}, {"ARGON2_MEMORY_KIB": "99999999999"},
		{"ARGON2_ITERATIONS": "0"}, {"ARGON2_PARALLELISM": "0"},
		{"ARGON2_ITERATIONS": "11"}, {"ARGON2_PARALLELISM": "256"},
		{"ARGON2_MEMORY_KIB": "secret"},
	} {
		_, err := ParametersFromEnv(func(key string) string { return env[key] })
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("invalid parameters must fail without echoing environment values")
		}
	}
}

func TestVerify(t *testing.T) {
	hasher, err := New(Parameters{MemoryKiB: 19 * 1024, Iterations: 2, Parallelism: 1})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := hasher.Hash([]byte("long-enough-password"))
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := hasher.Verify(encoded, []byte("long-enough-password")); err != nil || !ok {
		t.Fatal("matching password was rejected")
	}
	if ok, err := hasher.Verify(encoded, []byte("different-password")); err != nil || ok {
		t.Fatal("wrong password was accepted")
	}
	for _, invalid := range []string{
		"", "not-a-hash", strings.Replace(encoded, "v=19", "v=20", 1),
		strings.Replace(encoded, "m=19456", "m=999999999", 1),
		strings.Replace(encoded, "p=1", "p=0", 1),
		strings.Replace(encoded, "t=2", "t=2garbage", 1), encoded + "!",
	} {
		if ok, err := hasher.Verify(invalid, []byte("long-enough-password")); err == nil || ok {
			t.Fatal("malformed hash must fail without executing unbounded parameters")
		}
	}
}
