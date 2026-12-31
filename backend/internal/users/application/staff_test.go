package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"restaurant-management-app/internal/auth/adapters/token"
	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/users/domain"
)

type fakeAuthenticator struct {
	principal auth.Principal
	err       error
}

func (a fakeAuthenticator) Authenticate(context.Context, string) (auth.Principal, error) {
	return a.principal, a.err
}

type fakeStaffStore struct {
	StaffStore
	hash   string
	called bool
}

func (s *fakeStaffStore) CreateStaff(_ context.Context, _ domain.Actor, _, hash string, _ time.Time) (domain.Staff, error) {
	s.hash, s.called = hash, true
	return domain.Staff{Role: "staff"}, nil
}

func TestStaffUseCasesDenyBeforeValidationHashingOrPersistence(t *testing.T) {
	for _, tt := range []struct {
		name string
		auth fakeAuthenticator
		want error
	}{
		{"unauthenticated", fakeAuthenticator{err: auth.ErrUnauthorized}, auth.ErrUnauthorized},
		{"staff", fakeAuthenticator{principal: auth.Principal{User: auth.Identity{Role: "staff"}}}, domain.ErrForbidden},
		{"root password change", fakeAuthenticator{principal: auth.Principal{User: auth.Identity{Role: "root", MustChangePassword: true}}}, domain.ErrPasswordChangeRequired},
	} {
		t.Run(tt.name, func(t *testing.T) {
			hasher, store := &fakeHasher{}, &fakeStaffStore{}
			service := NewStaffService(tt.auth, token.Opaque{}, hasher, store, time.Now)
			ctx := context.Background()
			_, createErr := service.Create(ctx, "", "invalid user", []byte("short"))
			_, listErr := service.List(ctx, "", domain.StaffFilter{})
			_, statusErr := service.SetStatus(ctx, "", "invalid-id", "invalid")
			resetErr := service.ResetPassword(ctx, "", "invalid-id", nil)
			for _, err := range []error{createErr, listErr, statusErr, resetErr} {
				if !errors.Is(err, tt.want) {
					t.Fatalf("got %v, want %v", err, tt.want)
				}
			}
			if hasher.called || store.called {
				t.Fatal("unauthorized caller triggered password work or persistence")
			}
		})
	}
}

func TestStaffCreatePassesOnlyHashToStore(t *testing.T) {
	access, _, err := (token.Opaque{}).Generate()
	if err != nil {
		t.Fatal(err)
	}
	store, hasher := &fakeStaffStore{}, &fakeHasher{}
	service := NewStaffService(fakeAuthenticator{principal: auth.Principal{User: auth.Identity{Role: "root"}}},
		token.Opaque{}, hasher, store, time.Now)
	user, err := service.Create(context.Background(), access, "employee", []byte("temporary-password"))
	if err != nil || user.Role != "staff" || store.hash != "encoded-hash" {
		t.Fatal("create must hash the temporary password and only create staff")
	}
}
