package http

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
)

func TestTrustProxiesResolvesOnlyVerifiableClients(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("172.30.57.0/24")}
	for _, tt := range []struct {
		name, remote string
		forwarded    []string
		want         string
	}{
		{"direct client cannot spoof", "198.51.100.7:99", []string{"203.0.113.1"}, "198.51.100.7"},
		{"one proxy", "172.30.57.3:99", []string{"203.0.113.1"}, "203.0.113.1"},
		{"proxy chain", "172.30.57.3:99", []string{"203.0.113.1, 172.30.57.2"}, "203.0.113.1"},
		{"forged left entries ignored", "172.30.57.3:99", []string{"10.0.0.1, 203.0.113.1, 172.30.57.2"}, "203.0.113.1"},
		{"forged separate header ignored", "172.30.57.3:99", []string{"10.0.0.1", "203.0.113.1"}, "203.0.113.1"},
		{"garbage stops at last proxy", "172.30.57.3:99", []string{"203.0.113.1, nonsense, 172.30.57.2"}, "172.30.57.2"},
		{"missing header", "172.30.57.3:99", nil, "172.30.57.3"},
		{"ipv6 client", "172.30.57.3:99", []string{"2001:db8::1"}, "2001:db8::1"},
		{"mapped addresses", "[::ffff:172.30.57.3]:99", []string{"::ffff:203.0.113.1"}, "203.0.113.1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got string
			handler := TrustProxies(trusted, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = peerIP(r) }))
			req := httptest.NewRequest("GET", "/", nil)
			req.RemoteAddr = tt.remote
			req.Header["X-Forwarded-For"] = tt.forwarded
			handler.ServeHTTP(httptest.NewRecorder(), req)
			if got != tt.want {
				t.Fatalf("client = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoginLimitsSeparateClientsButCapEachAccount(t *testing.T) {
	handler := TrustProxies([]netip.Prefix{netip.MustParsePrefix("172.30.57.0/24")},
		NewRouter(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), WithAuth(deniedAuth{})))
	attempt := func(client int) int {
		req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"username":"owner","password":"long-enough-password"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "172.30.57.3:1234"
		req.Header.Set("X-Forwarded-For", "203.0.113."+strconv.Itoa(client))
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res.Code
	}
	for client := 1; client <= 10; client++ {
		for i := range 6 {
			want := 401
			if i == 5 {
				want = 429
			}
			if got := attempt(client); got != want {
				t.Fatalf("client %d attempt %d: status=%d want %d", client, i+1, got, want)
			}
		}
	}
	// 50 guesses from ten addresses exhaust the account-wide cap.
	if got := attempt(11); got != 429 {
		t.Fatalf("distributed guessing not capped: status=%d", got)
	}
}
