package domain

import (
	"strings"
	"testing"
)

func TestCredentialBoundaries(t *testing.T) {
	for _, tt := range []struct {
		value string
		valid bool
	}{
		{"owner", true}, {"Owner_01.test-name", true}, {"abc", true},
		{strings.Repeat("a", 64), true}, {"ab", false}, {" owner", false},
		{"a/b", false}, {"quản_lý", false}, {strings.Repeat("a", 65), false},
	} {
		if err := ValidateUsername(tt.value); (err == nil) != tt.valid {
			t.Fatalf("unexpected username validation for %q", tt.value)
		}
	}
	for _, length := range []int{0, 11, 12, 128, 129} {
		err := ValidatePassword([]byte(strings.Repeat("x", length)))
		if (err == nil) != (length >= 12 && length <= 128) {
			t.Fatalf("unexpected password validation for length %d", length)
		}
	}
}
