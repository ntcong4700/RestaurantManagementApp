package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"restaurant-management-app/internal/auth/adapters/token"
	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/menu/domain"
)

type fakeAuth struct {
	role       string
	mustChange bool
	err        error
}

func (a fakeAuth) Authenticate(context.Context, string) (auth.Principal, error) {
	return auth.Principal{User: auth.Identity{Role: a.role, MustChangePassword: a.mustChange}}, a.err
}

type fakeStore struct {
	Store
	called bool
	input  domain.NewItem
}

func (s *fakeStore) CreateItem(_ context.Context, actor auth.Actor, input domain.NewItem, _ time.Time) (domain.Item, error) {
	s.called, s.input = true, input
	if len(actor.AccessHash) != 32 {
		return domain.Item{}, errors.New("expected digest-only actor")
	}
	return domain.Item{MenuNumber: input.MenuNumber}, nil
}

func TestMenuUseCasesAuthorizeBeforeValidationOrStore(t *testing.T) {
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
		_, createErr := service.CreateItem(ctx, "", domain.NewItem{})
		_, categoryErr := service.CreateCategory(ctx, "", "")
		_, updateErr := service.UpdateItem(ctx, "", "", domain.ItemPatch{})
		_, listErr := service.ListItems(ctx, "", domain.Filter{Active: "all"})
		for _, err := range []error{createErr, categoryErr, updateErr, listErr} {
			if !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		}
		if store.called {
			t.Fatal("unauthorized caller reached the store")
		}
	}
}

func TestCreateNormalizesWithoutTrustingClientPriceMetadata(t *testing.T) {
	codec := token.Opaque{}
	access, _, err := codec.Generate()
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeStore{}
	service := NewService(fakeAuth{role: "root"}, codec, store, time.Now)
	item, err := service.CreateItem(context.Background(), access, domain.NewItem{
		MenuNumber: "ab01", Name: "  Phở bò  ", CategoryID: "12345678-1234-1234-1234-123456789ABC", PriceCents: 1250,
	})
	if err != nil || item.MenuNumber != "AB01" || store.input.Name != "Phở bò" ||
		store.input.CategoryID != "12345678-1234-1234-1234-123456789abc" || store.input.PriceCents != 1250 {
		t.Fatal("input was not normalized before persistence")
	}
}
