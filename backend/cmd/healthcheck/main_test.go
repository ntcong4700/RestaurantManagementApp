package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProbeChecksReadinessAndDoesNotFollowRedirects(t *testing.T) {
	for _, code := range []int{200, 503, 302} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/health/ready" {
				t.Error("wrong probe path")
			}
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(code)
		}))
		err := probe(context.Background(), strings.TrimPrefix(server.URL, "http://"))
		server.Close()
		if (err == nil) != (code == 200) {
			t.Fatal("incorrect readiness result")
		}
	}
	if err := probe(context.Background(), "invalid"); err == nil {
		t.Fatal("invalid address accepted")
	}
}
