package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"restaurant-management-app/internal/auth/adapters/password"
	authpostgres "restaurant-management-app/internal/auth/adapters/postgres"
	"restaurant-management-app/internal/auth/adapters/token"
	"restaurant-management-app/internal/auth/application"
	"restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/platform/migration"
	"restaurant-management-app/internal/testutil"
	userpostgres "restaurant-management-app/internal/users/adapters/postgres"
)

const originalPassword = "original-test-password"

type fixture struct {
	pool    *pgxpool.Pool
	service *application.Service
	handler http.Handler
	logs    bytes.Buffer
	now     time.Time
}

func setupAuth(t *testing.T) *fixture {
	t.Helper()
	pool, dsn := testutil.Postgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	runner, err := migration.New(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	hasher, err := password.New(password.Parameters{MemoryKiB: 19 * 1024, Iterations: 2, Parallelism: 1})
	if err != nil {
		t.Fatal(err)
	}
	hash, err := hasher.Hash([]byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := userpostgres.NewRootStore(pool).CreateRoot(ctx, "owner", hash); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id,username,password_hash,role)
		VALUES ($1,'employee',$2,'staff')`, uuid.NewString(), hash); err != nil {
		t.Fatal(err)
	}
	f := &fixture{pool: pool, now: time.Now().UTC()}
	f.service, err = application.NewService(authpostgres.NewStore(pool), hasher, token.Opaque{}, func() time.Time { return f.now })
	if err != nil {
		t.Fatal(err)
	}
	f.handler = NewRouter(func(context.Context) error { return nil },
		slog.New(slog.NewJSONHandler(&f.logs, nil)), WithAuth(f.service))
	return f
}

func request(t *testing.T, handler http.Handler, method, path, access string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "/api/v1/auth"+path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if access != "" {
		req.Header.Set("Authorization", "Bearer "+access)
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	return res
}

type grantDTO struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	User    struct {
		ID         string `json:"id"`
		Role       string `json:"role"`
		MustChange bool   `json:"must_change_password"`
	} `json:"user"`
}

func grant(t *testing.T, res *httptest.ResponseRecorder) grantDTO {
	t.Helper()
	var result grantDTO
	if res.Code != 200 {
		t.Fatalf("expected grant, got %d: %s", res.Code, res.Body)
	}
	if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil || result.Access == "" || result.Refresh == "" {
		t.Fatal("invalid grant response")
	}
	if res.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("tokens must not be cached")
	}
	return result
}

func TestHTTPAuthLifecycle(t *testing.T) {
	f := setupAuth(t)
	for _, username := range []string{"missing_user", "owner"} {
		res := request(t, f.handler, "POST", "/login", "", map[string]string{"username": username, "password": "wrong-test-password"})
		if res.Code != 401 || !strings.Contains(res.Body.String(), "Invalid credentials or session") {
			t.Fatal("wrong password and unknown user must have the same generic response")
		}
	}
	initial := grant(t, request(t, f.handler, "POST", "/login", "", map[string]string{"username": "OWNER", "password": originalPassword}))
	if initial.User.Role != "root" {
		t.Fatal("expected current root identity")
	}
	for _, access := range []string{"", initial.Refresh, "invalid"} {
		if res := request(t, f.handler, "GET", "/me", access, nil); res.Code != 401 {
			t.Fatal("invalid or wrong-kind bearer token accepted")
		}
	}
	if res := request(t, f.handler, "GET", "/me", initial.Access, nil); res.Code != 200 {
		t.Fatal("access token rejected")
	}
	rotated := grant(t, request(t, f.handler, "POST", "/refresh", "", map[string]string{"refresh_token": initial.Refresh}))
	if rotated.Access == initial.Access || rotated.Refresh == initial.Refresh {
		t.Fatal("rotation must replace both secrets")
	}
	if res := request(t, f.handler, "GET", "/me", initial.Access, nil); res.Code != 401 {
		t.Fatal("old access token survived rotation")
	}
	if res := request(t, f.handler, "POST", "/refresh", "", map[string]string{"refresh_token": initial.Refresh}); res.Code != 401 {
		t.Fatal("refresh replay succeeded")
	}
	if res := request(t, f.handler, "POST", "/logout", rotated.Access, nil); res.Code != 204 || res.Body.Len() != 0 {
		t.Fatal("logout did not revoke session")
	}
	if res := request(t, f.handler, "GET", "/me", rotated.Access, nil); res.Code != 401 {
		t.Fatal("access token survived logout")
	}
	if res := request(t, f.handler, "POST", "/refresh", "", map[string]string{"refresh_token": rotated.Refresh}); res.Code != 401 {
		t.Fatal("refresh token survived logout")
	}
	for _, secret := range []string{initial.Access, initial.Refresh, rotated.Access, rotated.Refresh, originalPassword, "$argon2id$"} {
		if strings.Contains(f.logs.String(), secret) {
			t.Fatal("authentication secrets leaked into logs")
		}
	}
	var count int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM auth_sessions
		WHERE octet_length(access_token_hash)=32 AND octet_length(refresh_token_hash)=32`).Scan(&count); err != nil || count != 1 {
		t.Fatal("database must contain only token digests")
	}
}

func TestAccessExpiryAndAbsoluteRefreshExpiry(t *testing.T) {
	f := setupAuth(t)
	ctx := context.Background()
	first, err := f.service.Login(ctx, "employee", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	if !first.User.MustChangePassword {
		t.Fatal("staff must receive must_change_password flag")
	}
	f.now = f.now.Add(16 * time.Minute)
	if _, err := f.service.Authenticate(ctx, first.AccessToken); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal("expired access token accepted")
	}
	next, err := f.service.Refresh(ctx, first.RefreshToken)
	if err != nil || !next.RefreshExpiresAt.Equal(first.RefreshExpiresAt) {
		t.Fatal("refresh must not extend absolute session expiry")
	}
	f.now = first.RefreshExpiresAt.Add(-time.Minute)
	last, err := f.service.Refresh(ctx, next.RefreshToken)
	if err != nil || !last.AccessExpiresAt.Equal(last.RefreshExpiresAt) {
		t.Fatal("access expiry must be capped by refresh expiry")
	}
	f.now = first.RefreshExpiresAt
	if _, err := f.service.Authenticate(ctx, last.AccessToken); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal("token accepted at exact expiry")
	}
	if _, err := f.service.Refresh(ctx, last.RefreshToken); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal("expired refresh token accepted")
	}
}

func TestConcurrentRefreshHasExactlyOneWinner(t *testing.T) {
	f := setupAuth(t)
	ctx := context.Background()
	initial, err := f.service.Login(ctx, "owner", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		grant domain.Grant
		err   error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for range 2 {
		workers.Go(func() {
			<-start
			grant, err := f.service.Refresh(ctx, initial.RefreshToken)
			results <- result{grant, err}
		})
	}
	close(start)
	workers.Wait()
	close(results)
	success, denied := 0, 0
	for result := range results {
		switch {
		case result.err == nil:
			success++
			if _, err := f.service.Authenticate(ctx, result.grant.AccessToken); err != nil {
				t.Fatal("winner's new access token rejected")
			}
		case errors.Is(result.err, domain.ErrUnauthorized):
			denied++
		default:
			t.Fatal(result.err)
		}
	}
	if success != 1 || denied != 1 {
		t.Fatalf("success=%d denied=%d", success, denied)
	}
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM audit_logs WHERE action='auth.refresh'").Scan(&count); err != nil || count != 1 {
		t.Fatal("rotation must commit exactly one audit event")
	}
}

func TestDisabledAccountRejectedImmediately(t *testing.T) {
	f := setupAuth(t)
	ctx := context.Background()
	initial, err := f.service.Login(ctx, "employee", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE users SET status='disabled',disabled_at=now() WHERE id=$1`, initial.User.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Authenticate(ctx, initial.AccessToken); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal("disabled user kept access")
	}
	if _, err := f.service.Refresh(ctx, initial.RefreshToken); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal("disabled user refreshed")
	}
	if _, err := f.service.Login(ctx, "employee", []byte(originalPassword)); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal("disabled user logged in")
	}
}

func TestPasswordChangeRevokesEverySession(t *testing.T) {
	f := setupAuth(t)
	ctx := context.Background()
	first, err := f.service.Login(ctx, "employee", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.service.Login(ctx, "employee", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.ChangePassword(ctx, first.AccessToken, []byte("wrong-test-password"), []byte("new-test-password")); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal("password change accepted wrong current password")
	}
	if err := f.service.ChangePassword(ctx, first.AccessToken, []byte(originalPassword), []byte("short")); !errors.Is(err, domain.ErrBadPassword) {
		t.Fatal("password policy not enforced")
	}
	res := request(t, f.handler, "POST", "/change-password", first.AccessToken,
		map[string]string{"current_password": originalPassword, "new_password": "new-test-password"})
	if res.Code != 204 || res.Body.Len() != 0 {
		t.Fatalf("password change failed: %d %s", res.Code, res.Body)
	}
	for _, old := range []domain.Grant{first, second} {
		if _, err := f.service.Authenticate(ctx, old.AccessToken); !errors.Is(err, domain.ErrUnauthorized) {
			t.Fatal("password change left an access token usable")
		}
		if _, err := f.service.Refresh(ctx, old.RefreshToken); !errors.Is(err, domain.ErrUnauthorized) {
			t.Fatal("password change left a refresh token usable")
		}
	}
	if _, err := f.service.Login(ctx, "employee", []byte(originalPassword)); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal("old password still accepted")
	}
	next, err := f.service.Login(ctx, "employee", []byte("new-test-password"))
	if err != nil || next.User.MustChangePassword {
		t.Fatal("new password must work and clear forced password change")
	}
}

func TestAuthMutationRollsBackWhenAuditFails(t *testing.T) {
	f := setupAuth(t)
	ctx := context.Background()
	initial, err := f.service.Login(ctx, "owner", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `ALTER TABLE audit_logs ADD CONSTRAINT reject_auth_mutation
		CHECK (action NOT IN ('auth.password_changed','auth.refresh','auth.logout'))`); err != nil {
		t.Fatal(err)
	}
	if err := f.service.ChangePassword(ctx, initial.AccessToken, []byte(originalPassword), []byte("new-test-password")); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("failed audit must fail password change")
	}
	if _, err := f.service.Refresh(ctx, initial.RefreshToken); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("failed audit must fail rotation")
	}
	if err := f.service.Logout(ctx, initial.AccessToken); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("failed audit must fail logout")
	}
	if _, err := f.service.Authenticate(ctx, initial.AccessToken); err != nil {
		t.Fatal("rollback must preserve original access token")
	}
	if _, err := f.service.Login(ctx, "owner", []byte(originalPassword)); err != nil {
		t.Fatal("rollback must preserve original password")
	}
}

func TestLoginRechecksPasswordAfterVerification(t *testing.T) {
	f := setupAuth(t)
	ctx := context.Background()
	store := authpostgres.NewStore(f.pool)
	credential, err := store.FindByUsername(ctx, "employee")
	if err != nil {
		t.Fatal(err)
	}
	// Simulate password reset between password verification and session creation.
	if _, err := f.pool.Exec(ctx, "UPDATE users SET password_hash='changed-hash' WHERE id=$1", credential.User.ID); err != nil {
		t.Fatal(err)
	}
	codec := token.Opaque{}
	a, r, err := codec.Generate()
	if err != nil {
		t.Fatal(err)
	}
	ah, _ := codec.Digest(a, "a")
	rh, _ := codec.Digest(r, "r")
	_, err = store.CreateSession(ctx, credential, domain.Secrets{AccessHash: ah, RefreshHash: rh,
		AccessExpiresAt: f.now.Add(15 * time.Minute), RefreshExpiresAt: f.now.Add(24 * time.Hour)}, f.now)
	if !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal("session creation trusted a stale password verification")
	}
}
