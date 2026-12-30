package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"restaurant-management-app/internal/auth/adapters/token"
	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/dining/domain"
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
	number string
}

func (s *fakeStore) CreateTable(_ context.Context, actor auth.Actor, number string, _ time.Time) (domain.Table, error) {
	s.called, s.number = true, number
	if len(actor.AccessHash) != 32 {
		return domain.Table{}, errors.New("expected digest-only actor")
	}
	return domain.Table{Number: number}, nil
}

func TestDiningGuardsRunBeforeValidationAndStore(t *testing.T) {
	for _, tt := range []struct {
		auth fakeAuth
		want error
	}{
		{fakeAuth{err: auth.ErrUnauthorized}, auth.ErrUnauthorized},
		{fakeAuth{role: "staff"}, auth.ErrForbidden},
		{fakeAuth{role: "root", mustChange: true}, auth.ErrPasswordChangeRequired},
	} {
		store := &fakeStore{}
		service := NewService(tt.auth, token.Opaque{}, store, time.Now)
		ctx := context.Background()
		_, createErr := service.CreateTable(ctx, "", "")
		_, updateErr := service.UpdateTable(ctx, "", "", domain.TablePatch{})
		_, listErr := service.ListTables(ctx, "", domain.Filter{Active: "all"})
		for _, err := range []error{createErr, updateErr, listErr} {
			if !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		}
		if store.called {
			t.Fatal("unauthorized caller reached the store")
		}
	}
}

func TestDiningSessionUseRequiresCompletedPasswordChange(t *testing.T) {
	service := NewService(fakeAuth{role: "staff", mustChange: true}, token.Opaque{}, &fakeStore{}, time.Now)
	if _, err := service.OpenSession(context.Background(), "", "invalid-id"); !errors.Is(err, auth.ErrPasswordChangeRequired) {
		t.Fatal("forced password change must block opening before validating table ID")
	}
	if _, err := service.GetSession(context.Background(), "", "invalid-id"); !errors.Is(err, auth.ErrPasswordChangeRequired) {
		t.Fatal("forced password change must block reading session metadata")
	}
}

func TestCreateNormalizesTableLabel(t *testing.T) {
	access, _, err := (token.Opaque{}).Generate()
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeStore{}
	service := NewService(fakeAuth{role: "root"}, token.Opaque{}, store, time.Now)
	if _, err := service.CreateTable(context.Background(), access, "  Bàn 01  "); err != nil || store.number != "Bàn 01" {
		t.Fatal("table label was not normalized before persistence")
	}
}
