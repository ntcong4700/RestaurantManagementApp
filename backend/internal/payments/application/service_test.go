package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"restaurant-management-app/internal/auth/adapters/token"
	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/payments/domain"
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
	Store
	called bool
	input  domain.Input
}

func (s *fakeStore) Create(_ context.Context, actor auth.Actor, _ string, _ string, input domain.Input, _ time.Time, _ time.Duration) (domain.Receipt, error) {
	s.called = true
	s.input = input
	if len(actor.AccessHash) != 32 {
		return domain.Receipt{}, errors.New("expected digest only")
	}
	return domain.Receipt{}, nil
}

func TestGuardsRunBeforePaymentValidation(t *testing.T) {
	for _, tt := range []struct {
		auth fakeAuth
		want error
	}{
		{fakeAuth{err: auth.ErrUnauthorized}, auth.ErrUnauthorized},
		{fakeAuth{role: "staff", mustChange: true}, auth.ErrPasswordChangeRequired},
		{fakeAuth{role: "other"}, auth.ErrForbidden},
	} {
		store := &fakeStore{}
		service, err := NewService(tt.auth, token.Opaque{}, store, time.Now, 168*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		_, createErr := service.Create(context.Background(), "", "bad", "", domain.Input{})
		_, listErr := service.List(context.Background(), "", "bad", domain.Filter{})
		for _, err := range []error{createErr, listErr} {
			if !errors.Is(err, tt.want) {
				t.Fatalf("expected %v, got %v", tt.want, err)
			}
		}
		if store.called {
			t.Fatal("unauthorized store call")
		}
	}
}

func TestPaymentServiceNormalizationAndRetention(t *testing.T) {
	access, _, err := (token.Opaque{}).Generate()
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeStore{}
	service, err := NewService(fakeAuth{role: "staff"}, token.Opaque{}, store, time.Now, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	id := "12345678-1234-1234-1234-123456789abc"
	if _, err := service.Create(context.Background(), access, id, "payment-1", domain.Input{Method: "cash", PayAll: true}); err != nil || !store.called {
		t.Fatal(err)
	}
	for _, retention := range []time.Duration{0, 23 * time.Hour, 8761 * time.Hour} {
		if _, err := NewService(fakeAuth{}, token.Opaque{}, store, time.Now, retention); err == nil {
			t.Fatal("invalid retention accepted")
		}
	}
}

func TestRefundRequiresRootBeforeValidationAndStore(t *testing.T) {
	for _, tt := range []struct {
		auth fakeAuth
		want error
	}{
		{fakeAuth{err: auth.ErrUnauthorized}, auth.ErrUnauthorized},
		{fakeAuth{role: "staff"}, auth.ErrForbidden},
		{fakeAuth{role: "root", mustChange: true}, auth.ErrPasswordChangeRequired},
	} {
		store := &fakeStore{}
		service, err := NewService(tt.auth, token.Opaque{}, store, time.Now, 168*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		_, createErr := service.CreateRefund(context.Background(), "", "bad", "", domain.RefundInput{})
		_, listErr := service.ListRefunds(context.Background(), "", "bad", domain.Filter{})
		accessErr := service.CheckRefundAccess(context.Background(), "")
		for _, err := range []error{createErr, listErr, accessErr} {
			if !errors.Is(err, tt.want) {
				t.Fatalf("expected %v, got %v", tt.want, err)
			}
		}
		if store.called {
			t.Fatal("non-root reached refund store")
		}
	}
}
