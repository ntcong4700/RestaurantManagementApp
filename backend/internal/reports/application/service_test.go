package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"restaurant-management-app/internal/auth/adapters/token"
	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/reports/domain"
)

type fakeAuth struct {
	role       string
	mustChange bool
	err        error
}

func (a fakeAuth) Authenticate(context.Context, string) (auth.Principal, error) {
	return auth.Principal{User: auth.Identity{ID: "actor", Role: a.role, MustChangePassword: a.mustChange}}, a.err
}

type fakeStore struct {
	called bool
	filter domain.Filter
	err    error
}

func (s *fakeStore) Daily(_ context.Context, actor auth.Actor, filter domain.Filter, _ time.Time) (domain.Report, error) {
	s.called = true
	s.filter = filter
	if len(actor.AccessHash) != 32 {
		return domain.Report{}, errors.New("expected digest-only actor")
	}
	if s.err != nil {
		return domain.Report{Total: 1, Totals: domain.Totals{GrossCollectedCents: 123}}, s.err
	}
	return domain.Report{}, nil
}
func TestReportRootGuardBeforeValidation(t *testing.T) {
	for _, tt := range []struct {
		auth fakeAuth
		want error
	}{
		{fakeAuth{err: auth.ErrUnauthorized}, auth.ErrUnauthorized}, {fakeAuth{role: "staff"}, auth.ErrForbidden},
		{fakeAuth{role: "root", mustChange: true}, auth.ErrPasswordChangeRequired},
	} {
		store := &fakeStore{}
		service := NewService(tt.auth, token.Opaque{}, store, time.Now)
		if _, err := service.Daily(context.Background(), "", domain.Filter{}); !errors.Is(err, tt.want) {
			t.Fatal(err)
		}
		if store.called {
			t.Fatal("unauthorized caller reached report store")
		}
	}
}
func TestReportServiceValidatesBeforeStore(t *testing.T) {
	access, _, err := (token.Opaque{}).Generate()
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeStore{}
	service := NewService(fakeAuth{role: "root"}, token.Opaque{}, store, time.Now)
	if _, err := service.Daily(context.Background(), access, domain.Filter{}); !errors.Is(err, domain.ErrInvalidInput) || store.called {
		t.Fatal("invalid filter reached store")
	}
	filter := domain.Filter{From: "2026-12-31", To: "2026-12-31", Limit: 20}
	if _, err := service.Daily(context.Background(), access, filter); err != nil || !store.called || store.filter != filter {
		t.Fatal("valid filter did not reach store")
	}
}

func TestReportFailureDiscardsPartialFinancialResult(t *testing.T) {
	access, _, err := (token.Opaque{}).Generate()
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeStore{err: domain.ErrUnavailable}
	service := NewService(fakeAuth{role: "root"}, token.Opaque{}, store, time.Now)
	result, err := service.Daily(context.Background(), access, domain.Filter{From: "2026-01-01", To: "2026-01-01", Limit: 20})
	if !errors.Is(err, domain.ErrUnavailable) || result.Total != 0 || result.Totals != (domain.Totals{}) {
		t.Fatal("failed report returned partial financial data")
	}
}
