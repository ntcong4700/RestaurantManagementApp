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

	"restaurant-management-app/internal/auth/adapters/password"
	"restaurant-management-app/internal/auth/adapters/token"
	auth "restaurant-management-app/internal/auth/domain"
	userpostgres "restaurant-management-app/internal/users/adapters/postgres"
	users "restaurant-management-app/internal/users/application"
	"restaurant-management-app/internal/users/domain"
)

func setupStaff(t *testing.T) (*fixture, *users.StaffService, auth.Grant) {
	t.Helper()
	f := setupAuth(t)
	hasher, err := password.New(password.Parameters{MemoryKiB: 19 * 1024, Iterations: 2, Parallelism: 1})
	if err != nil {
		t.Fatal(err)
	}
	staff := users.NewStaffService(f.service, token.Opaque{}, hasher, userpostgres.NewStaffStore(f.pool), func() time.Time { return f.now })
	limits := NewSecurityLimits()
	f.handler = NewRouter(nil, slog.New(slog.NewJSONHandler(&f.logs, nil)), WithAuth(f.service, limits), WithStaff(staff, limits))
	root, err := f.service.Login(context.Background(), "owner", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	return f, staff, root
}

func staffRequest(t *testing.T, handler http.Handler, method, path, access string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "/api/v1"+path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if access != "" {
		req.Header.Set("Authorization", "Bearer "+access)
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	return res
}

func staffID(t *testing.T, res *httptest.ResponseRecorder) string {
	t.Helper()
	if res.Code != 201 {
		t.Fatalf("create failed: %d %s", res.Code, res.Body)
	}
	var body struct {
		ID         string `json:"id"`
		Role       string `json:"role"`
		Status     string `json:"status"`
		MustChange bool   `json:"must_change_password"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || body.ID == "" ||
		body.Role != "staff" || body.Status != "active" || !body.MustChange {
		t.Fatal("new staff must be active with a forced password change")
	}
	return body.ID
}

func TestStaffLifecycleAndSessionRevocation(t *testing.T) {
	f, _, root := setupStaff(t)
	ctx := context.Background()
	id := staffID(t, staffRequest(t, f.handler, "POST", "/users", root.AccessToken,
		map[string]string{"username": "waiter01", "password": "temporary-test-password"}))
	initial, err := f.service.Login(ctx, "waiter01", []byte("temporary-test-password"))
	if err != nil || !initial.User.MustChangePassword {
		t.Fatal("staff temporary login must require password change")
	}
	if res := staffRequest(t, f.handler, "GET", "/users", initial.AccessToken, nil); res.Code != 403 {
		t.Fatal("staff may not manage users before password change")
	}
	if err := f.service.ChangePassword(ctx, initial.AccessToken, []byte("temporary-test-password"), []byte("permanent-test-password")); err != nil {
		t.Fatal(err)
	}
	current, err := f.service.Login(ctx, "waiter01", []byte("permanent-test-password"))
	if err != nil {
		t.Fatal(err)
	}
	if res := staffRequest(t, f.handler, "GET", "/users", current.AccessToken, nil); res.Code != 403 {
		t.Fatal("password change must not elevate staff role")
	}
	otherSession, err := f.service.Login(ctx, "waiter01", []byte("permanent-test-password"))
	if err != nil {
		t.Fatal(err)
	}
	disabled := staffRequest(t, f.handler, "PATCH", "/users/"+id+"/status", root.AccessToken, map[string]string{"status": "disabled"})
	if disabled.Code != 200 || !strings.Contains(disabled.Body.String(), `"status":"disabled"`) {
		t.Fatalf("disable failed: %s", disabled.Body)
	}
	repeated := staffRequest(t, f.handler, "PATCH", "/users/"+id+"/status", root.AccessToken, map[string]string{"status": "disabled"})
	if repeated.Code != 200 || repeated.Body.String() != disabled.Body.String() {
		t.Fatal("repeated status update must be a no-op preserving disabled timestamp")
	}
	for _, pair := range []auth.Grant{current, otherSession} {
		if _, err := f.service.Authenticate(ctx, pair.AccessToken); !errors.Is(err, auth.ErrUnauthorized) {
			t.Fatal("disabled staff kept access token")
		}
		if _, err := f.service.Refresh(ctx, pair.RefreshToken); !errors.Is(err, auth.ErrUnauthorized) {
			t.Fatal("disabled staff kept refresh token")
		}
	}
	if _, err := f.service.Login(ctx, "waiter01", []byte("permanent-test-password")); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("disabled staff could login")
	}
	enabled := staffRequest(t, f.handler, "PATCH", "/users/"+id+"/status", root.AccessToken, map[string]string{"status": "active"})
	if enabled.Code != 200 || !strings.Contains(enabled.Body.String(), `"disabled_at":null`) {
		t.Fatal("enable must clear disabled timestamp")
	}
	if _, err := f.service.Authenticate(ctx, current.AccessToken); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("enable revived old access token")
	}
	if _, err := f.service.Refresh(ctx, current.RefreshToken); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("enable revived old refresh token")
	}
	beforeReset, err := f.service.Login(ctx, "waiter01", []byte("permanent-test-password"))
	if err != nil {
		t.Fatal(err)
	}
	secondBeforeReset, err := f.service.Login(ctx, "waiter01", []byte("permanent-test-password"))
	if err != nil {
		t.Fatal(err)
	}
	reset := staffRequest(t, f.handler, "POST", "/users/"+id+"/reset-password", root.AccessToken,
		map[string]string{"password": "reset-temporary-password"})
	if reset.Code != 204 || reset.Body.Len() != 0 {
		t.Fatalf("reset failed: %d %s", reset.Code, reset.Body)
	}
	for _, pair := range []auth.Grant{beforeReset, secondBeforeReset} {
		if _, err := f.service.Authenticate(ctx, pair.AccessToken); !errors.Is(err, auth.ErrUnauthorized) {
			t.Fatal("password reset did not revoke access")
		}
		if _, err := f.service.Refresh(ctx, pair.RefreshToken); !errors.Is(err, auth.ErrUnauthorized) {
			t.Fatal("password reset did not revoke refresh")
		}
	}
	if _, err := f.service.Login(ctx, "waiter01", []byte("permanent-test-password")); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("old password survived reset")
	}
	afterReset, err := f.service.Login(ctx, "waiter01", []byte("reset-temporary-password"))
	if err != nil || !afterReset.User.MustChangePassword {
		t.Fatal("reset password must work with forced change")
	}
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE id=$1", id).Scan(&count); err != nil || count != 1 {
		t.Fatal("staff account/history must not be deleted")
	}
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE entity_id=$1
		AND action='users.staff_disabled' AND actor_id=$2 AND metadata='{}'::jsonb`, id, root.User.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal("disable must have exactly one safe audit event")
	}
	for _, secret := range []string{"temporary-test-password", "permanent-test-password", "reset-temporary-password", root.AccessToken, current.RefreshToken, "$argon2id$"} {
		if strings.Contains(f.logs.String(), secret) {
			t.Fatal("staff credentials leaked into logs")
		}
	}
}

func TestStaffRBACAndRootProtection(t *testing.T) {
	f, _, root := setupStaff(t)
	ctx := context.Background()
	employee, err := f.service.Login(ctx, "employee", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	for _, access := range []string{"", employee.AccessToken} {
		want := 403
		if access == "" {
			want = 401
		}
		for _, route := range []struct{ method, path string }{
			{"GET", "/users?limit=invalid"},
			{"POST", "/users"},
			{"PATCH", "/users/not-an-id/status"},
			{"POST", "/users/" + root.User.ID + "/reset-password"},
			{"PATCH", "/users/" + uuid.NewString() + "/status"},
		} {
			res := staffRequest(t, f.handler, route.method, route.path, access, map[string]string{"unexpected": "field"})
			if res.Code != want {
				t.Fatalf("%s %s: got %d want %d", route.method, route.path, res.Code, want)
			}
		}
	}
	for _, id := range []string{root.User.ID, strings.ToUpper(root.User.ID)} {
		if res := staffRequest(t, f.handler, "PATCH", "/users/"+id+"/status", root.AccessToken, map[string]string{"status": "disabled"}); res.Code != 403 {
			t.Fatal("root must not disable itself")
		}
		if res := staffRequest(t, f.handler, "POST", "/users/"+id+"/reset-password", root.AccessToken, map[string]string{"password": "replacement-root-password"}); res.Code != 403 {
			t.Fatal("staff reset endpoint must not reset root")
		}
	}
	if res := staffRequest(t, f.handler, "POST", "/users", root.AccessToken,
		map[string]string{"username": "another_root", "password": "temporary-password", "role": "root"}); res.Code != 400 {
		t.Fatal("client-supplied role must be rejected")
	}
	if res := staffRequest(t, f.handler, "PATCH", "/users/not-an-id/status", root.AccessToken, map[string]string{"status": "disabled"}); res.Code != 400 {
		t.Fatal("invalid UUID must return 400 for authorized root")
	}
	if res := staffRequest(t, f.handler, "PATCH", "/users/"+uuid.NewString()+"/status", root.AccessToken, map[string]string{"status": "disabled"}); res.Code != 404 {
		t.Fatal("nonexistent staff must return 404 for authorized root")
	}
	if _, err := f.pool.Exec(ctx, "UPDATE users SET must_change_password=true WHERE id=$1", root.User.ID); err != nil {
		t.Fatal(err)
	}
	res := staffRequest(t, f.handler, "GET", "/users", root.AccessToken, nil)
	if res.Code != 403 || !strings.Contains(res.Body.String(), "password_change_required") {
		t.Fatal("forced-password-change root must not manage staff")
	}
	if err := f.service.ChangePassword(ctx, root.AccessToken, []byte(originalPassword), []byte("new-owner-password")); err != nil {
		t.Fatal("forced-password-change root must still be able to change its own password")
	}
}

func TestStaffPaginationUniqueNamesAndSafeResponses(t *testing.T) {
	f, service, root := setupStaff(t)
	ctx := context.Background()
	for _, name := range []string{"waiter_a", "waiter_b", "waiter_c"} {
		if _, err := service.Create(ctx, root.AccessToken, name, []byte("temporary-password")); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"WAITER_A", "OWNER"} {
		res := staffRequest(t, f.handler, "POST", "/users", root.AccessToken, map[string]string{"username": name, "password": "temporary-password"})
		if res.Code != 409 {
			t.Fatal("case-insensitive duplicate or root username accepted")
		}
	}
	first := staffRequest(t, f.handler, "GET", "/users?limit=1&offset=0", root.AccessToken, nil)
	again := staffRequest(t, f.handler, "GET", "/users?limit=1&offset=0", root.AccessToken, nil)
	if first.Code != 200 || first.Body.String() != again.Body.String() {
		t.Fatal("pagination must be stable")
	}
	var page struct {
		Items []struct {
			ID   string `json:"id"`
			Role string `json:"role"`
		} `json:"items"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &page); err != nil || len(page.Items) != 1 || page.Total != 4 || page.Items[0].Role != "staff" {
		t.Fatalf("unexpected staff-only page: %s", first.Body)
	}
	if strings.Contains(first.Body.String(), "password_hash") || strings.Contains(first.Body.String(), "temporary-password") || strings.Contains(first.Body.String(), "token") {
		t.Fatal("staff response exposes credentials")
	}
	for _, query := range []string{"limit=0", "limit=101", "offset=-1", "offset=10001", "limit=abc",
		"status=other", "status=", "unknown=value", "limit=1&limit=2", "offset="} {
		if res := staffRequest(t, f.handler, "GET", "/users?"+query, root.AccessToken, nil); res.Code != 400 {
			t.Fatalf("invalid query accepted: %s", query)
		}
	}
	empty := staffRequest(t, f.handler, "GET", "/users?offset=10000", root.AccessToken, nil)
	if empty.Code != 200 || !strings.Contains(empty.Body.String(), `"items":[]`) {
		t.Fatal("empty page must contain an empty array")
	}
}

func TestStaffMutationAuditFailureRollsBack(t *testing.T) {
	f, service, root := setupStaff(t)
	ctx := context.Background()
	employee, err := f.service.Login(ctx, "employee", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `ALTER TABLE audit_logs ADD CONSTRAINT reject_staff_audit
		CHECK (action NOT LIKE 'users.staff_%') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Create(ctx, root.AccessToken, "must_not_exist", []byte("temporary-password")); !errors.Is(err, domain.ErrStaffUnavailable) {
		t.Fatal("create should fail when audit is rejected")
	}
	if _, err := service.SetStatus(ctx, root.AccessToken, employee.User.ID, "disabled"); !errors.Is(err, domain.ErrStaffUnavailable) {
		t.Fatal("disable should fail when audit is rejected")
	}
	if err := service.ResetPassword(ctx, root.AccessToken, employee.User.ID, []byte("reset-temporary-password")); !errors.Is(err, domain.ErrStaffUnavailable) {
		t.Fatal("reset should fail when audit is rejected")
	}
	if _, err := f.service.Authenticate(ctx, employee.AccessToken); err != nil {
		t.Fatal("failed disable/reset revoked sessions despite rollback")
	}
	if _, err := f.service.Login(ctx, "employee", []byte(originalPassword)); err != nil {
		t.Fatal("failed reset changed the password")
	}
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE username='must_not_exist'").Scan(&count); err != nil || count != 0 {
		t.Fatal("failed create left a user without audit")
	}
}

func TestStaffStoreRevalidatesActorSessionAndRole(t *testing.T) {
	f, _, root := setupStaff(t)
	ctx := context.Background()
	principal, err := f.service.Authenticate(ctx, root.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := (token.Opaque{}).Digest(root.AccessToken, "a")
	actor := domain.Actor{UserID: root.User.ID, SessionID: principal.SessionID, AccessHash: hash}
	if err := f.service.Logout(ctx, root.AccessToken); err != nil {
		t.Fatal(err)
	}
	store := userpostgres.NewStaffStore(f.pool)
	if _, err := store.ListStaff(ctx, actor, domain.StaffFilter{Limit: 20}, f.now); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("store trusted an actor with a revoked session")
	}
	employee, err := f.service.Login(ctx, "employee", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	principal, err = f.service.Authenticate(ctx, employee.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	hash, _ = (token.Opaque{}).Digest(employee.AccessToken, "a")
	if _, err := store.ListStaff(ctx, domain.Actor{UserID: employee.User.ID, SessionID: principal.SessionID, AccessHash: hash},
		domain.StaffFilter{Limit: 20}, f.now); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal("store allowed a direct staff actor to bypass root permission")
	}
	if _, err := store.ListStaff(ctx, domain.Actor{UserID: root.User.ID, SessionID: principal.SessionID, AccessHash: hash},
		domain.StaffFilter{Limit: 20}, f.now); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("store allowed a staff session to impersonate root")
	}
}

func TestDisabledStaffResetPreservesStatusAndUsername(t *testing.T) {
	f, service, root := setupStaff(t)
	ctx := context.Background()
	user, err := service.Create(ctx, root.AccessToken, "leave_staff", []byte("temporary-password"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetStatus(ctx, root.AccessToken, user.ID, "disabled"); err != nil {
		t.Fatal(err)
	}
	if err := service.ResetPassword(ctx, root.AccessToken, user.ID, []byte("replacement-temporary-password")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Login(ctx, user.Username, []byte("replacement-temporary-password")); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("reset must not reactivate disabled staff")
	}
	if _, err := service.Create(ctx, root.AccessToken, "LEAVE_STAFF", []byte("temporary-password")); !errors.Is(err, domain.ErrUsernameTaken) {
		t.Fatal("disabled usernames must remain reserved")
	}
	page, err := service.List(ctx, root.AccessToken, domain.StaffFilter{Limit: 20, Status: "disabled"})
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != user.ID || !page.Items[0].MustChangePassword {
		t.Fatal("disabled filter/reset state incorrect")
	}
	if _, err := service.SetStatus(ctx, root.AccessToken, user.ID, "active"); err != nil {
		t.Fatal(err)
	}
	pair, err := f.service.Login(ctx, user.Username, []byte("replacement-temporary-password"))
	if err != nil || !pair.User.MustChangePassword {
		t.Fatal("re-enabled staff must use reset password and change it")
	}
}

func TestConcurrentDuplicateStaffCreation(t *testing.T) {
	f, service, root := setupStaff(t)
	ctx := context.Background()
	var workers sync.WaitGroup
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, name := range []string{"duplicate_staff", "DUPLICATE_STAFF"} {
		workers.Go(func() {
			<-start
			_, err := service.Create(ctx, root.AccessToken, name, []byte("temporary-password"))
			results <- err
		})
	}
	close(start)
	workers.Wait()
	close(results)
	success, conflict := 0, 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, domain.ErrUsernameTaken):
			conflict++
		default:
			t.Fatalf("unexpected create result: %v", err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("success=%d conflict=%d", success, conflict)
	}
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM audit_logs WHERE action='users.staff_created'").Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate creation left extra audit events")
	}
}

func TestConcurrentStaffResetAndRefreshRevokeOldPairs(t *testing.T) {
	f, service, root := setupStaff(t)
	ctx := context.Background()
	employee, err := f.service.Login(ctx, "employee", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	var refreshed auth.Grant
	var refreshErr, resetErr error
	start := make(chan struct{})
	var workers sync.WaitGroup
	workers.Go(func() {
		<-start
		refreshed, refreshErr = f.service.Refresh(ctx, employee.RefreshToken)
	})
	workers.Go(func() {
		<-start
		resetErr = service.ResetPassword(ctx, root.AccessToken, employee.User.ID, []byte("replacement-temporary-password"))
	})
	close(start)
	workers.Wait()
	if resetErr != nil || (refreshErr != nil && !errors.Is(refreshErr, auth.ErrUnauthorized)) {
		t.Fatalf("reset=%v refresh=%v", resetErr, refreshErr)
	}
	for _, pair := range []auth.Grant{employee, refreshed} {
		if pair.AccessToken == "" {
			continue
		}
		if _, err := f.service.Authenticate(ctx, pair.AccessToken); !errors.Is(err, auth.ErrUnauthorized) {
			t.Fatal("reset race left a usable access token")
		}
		if _, err := f.service.Refresh(ctx, pair.RefreshToken); !errors.Is(err, auth.ErrUnauthorized) {
			t.Fatal("reset race left a usable refresh token")
		}
	}
	next, err := f.service.Login(ctx, "employee", []byte("replacement-temporary-password"))
	if err != nil || !next.User.MustChangePassword {
		t.Fatal("reset race did not preserve new password and forced change")
	}
}

func TestConcurrentStaffDisableAndRefreshDoNotReviveSession(t *testing.T) {
	f, service, root := setupStaff(t)
	ctx := context.Background()
	employee, err := f.service.Login(ctx, "employee", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	var refreshed auth.Grant
	var refreshErr, disableErr error
	var workers sync.WaitGroup
	start := make(chan struct{})
	workers.Go(func() {
		<-start
		refreshed, refreshErr = f.service.Refresh(ctx, employee.RefreshToken)
	})
	workers.Go(func() {
		<-start
		_, disableErr = service.SetStatus(ctx, root.AccessToken, employee.User.ID, "disabled")
	})
	close(start)
	workers.Wait()
	if disableErr != nil || (refreshErr != nil && !errors.Is(refreshErr, auth.ErrUnauthorized)) {
		t.Fatalf("disable=%v refresh=%v", disableErr, refreshErr)
	}
	if _, err := service.SetStatus(ctx, root.AccessToken, employee.User.ID, "active"); err != nil {
		t.Fatal(err)
	}
	for _, pair := range []auth.Grant{employee, refreshed} {
		if pair.AccessToken == "" {
			continue
		}
		if _, err := f.service.Authenticate(ctx, pair.AccessToken); !errors.Is(err, auth.ErrUnauthorized) {
			t.Fatal("concurrent disable/refresh left a usable access token")
		}
		if _, err := f.service.Refresh(ctx, pair.RefreshToken); !errors.Is(err, auth.ErrUnauthorized) {
			t.Fatal("re-enable revived a token produced by racing refresh")
		}
	}
}
