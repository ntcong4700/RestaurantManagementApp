package token

import (
	"bytes"
	"testing"
)

func TestOpaqueTokens(t *testing.T) {
	codec := Opaque{}
	access, refresh, err := codec.Generate()
	if err != nil || access == refresh {
		t.Fatal("expected independent secrets")
	}
	ah, err := codec.Digest(access, "a")
	if err != nil || len(ah) != 32 {
		t.Fatal("invalid access digest")
	}
	rh, err := codec.Digest(refresh, "r")
	if err != nil || len(rh) != 32 || bytes.Equal(ah, rh) {
		t.Fatal("invalid refresh digest")
	}
	for _, tt := range []struct{ raw, kind string }{
		{access, "r"}, {refresh, "a"}, {"", "a"}, {"invalid", "r"}, {access + "=", "a"}, {access, "unknown"},
	} {
		if _, err := codec.Digest(tt.raw, tt.kind); err == nil {
			t.Fatal("accepted invalid token or wrong token kind")
		}
	}
	next, _, err := codec.Generate()
	if err != nil || next == access {
		t.Fatal("token was reused")
	}
}
