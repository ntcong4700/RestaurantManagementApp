package http

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"restaurant-management-app/internal/auth/adapters/token"
	auth "restaurant-management-app/internal/auth/domain"
	diningpostgres "restaurant-management-app/internal/dining/adapters/postgres"
	diningapp "restaurant-management-app/internal/dining/application"
	"restaurant-management-app/internal/dining/domain"
)

func setupDining(t *testing.T) (*fixture, *diningapp.Service, auth.Grant, auth.Grant) {
	t.Helper()
	f := setupAuth(t)
	ctx := context.Background()
	if _, err := f.pool.Exec(ctx, "UPDATE users SET must_change_password=false WHERE username='employee'"); err != nil {
		t.Fatal(err)
	}
	service := diningapp.NewService(f.service, token.Opaque{}, diningpostgres.NewStore(f.pool), func() time.Time { return f.now })
	f.handler = NewRouter(nil, slog.New(slog.NewJSONHandler(&f.logs, nil)), WithDining(service))
	root, err := f.service.Login(ctx, "owner", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	staff, err := f.service.Login(ctx, "employee", []byte(originalPassword))
	if err != nil {
		t.Fatal(err)
	}
	return f, service, root, staff
}

type tableDTO struct {
	ID               string  `json:"id"`
	Number           string  `json:"number"`
	Active           bool    `json:"active"`
	Status           string  `json:"status"`
	CurrentSessionID *string `json:"current_session_id"`
}

type tablePageDTO struct {
	Items []tableDTO `json:"items"`
	Total int        `json:"total"`
}

type diningSessionDTO struct {
	ID       string     `json:"id"`
	Table    tableDTO   `json:"table"`
	Status   string     `json:"status"`
	OpenedBy string     `json:"opened_by"`
	OpenedAt time.Time  `json:"opened_at"`
	ClosedAt *time.Time `json:"closed_at"`
}

func TestDiningTableAndSessionLifecycle(t *testing.T) {
	f, _, root, staff := setupDining(t)
	table := decodeMenu[tableDTO](t, staffRequest(t, f.handler, "POST", "/tables", root.AccessToken, map[string]string{"number": "  Bàn 01  "}), 201)
	if table.Number != "Bàn 01" || !table.Active || table.Status != "available" || table.CurrentSessionID != nil {
		t.Fatal("new table state/normalization incorrect")
	}
	if res := staffRequest(t, f.handler, "POST", "/tables", root.AccessToken, map[string]string{"number": "bàn 01"}); res.Code != 409 {
		t.Fatal("case-insensitive duplicate table accepted")
	}
	session := decodeMenu[diningSessionDTO](t, staffRequest(t, f.handler, "POST", "/tables/"+table.ID+"/sessions", staff.AccessToken, map[string]any{}), 201)
	if session.OpenedBy != staff.User.ID || session.Status != "open" || session.ClosedAt != nil ||
		session.Table.Status != "occupied" || session.Table.CurrentSessionID == nil || *session.Table.CurrentSessionID != session.ID {
		t.Fatal("opening must use server actor/status and derive table occupancy")
	}
	detail := decodeMenu[diningSessionDTO](t, staffRequest(t, f.handler, "GET", "/sessions/"+session.ID, root.AccessToken, nil), 200)
	if detail.ID != session.ID || detail.OpenedBy != staff.User.ID || detail.Table.ID != table.ID {
		t.Fatal("session metadata did not persist")
	}
	page := decodeMenu[tablePageDTO](t, staffRequest(t, f.handler, "GET", "/tables?status=occupied", staff.AccessToken, nil), 200)
	if page.Total != 1 || page.Items[0].CurrentSessionID == nil || *page.Items[0].CurrentSessionID != session.ID {
		t.Fatal("table list does not reflect open session")
	}
	if res := staffRequest(t, f.handler, "POST", "/tables/"+table.ID+"/sessions", root.AccessToken, map[string]any{}); res.Code != 409 {
		t.Fatal("second opening succeeded")
	}
	for _, patch := range []map[string]any{{"active": false}, {"number": "Changed"}} {
		if res := staffRequest(t, f.handler, "PATCH", "/tables/"+table.ID, root.AccessToken, patch); res.Code != 409 {
			t.Fatal("occupied table was edited")
		}
	}
	noOp := decodeMenu[tableDTO](t, staffRequest(t, f.handler, "PATCH", "/tables/"+table.ID, root.AccessToken, map[string]bool{"active": true}), 200)
	if noOp.Status != "occupied" {
		t.Fatal("unchanged patch must not free a table")
	}
	// Order lifecycle now permits explicit closing of an empty session.
	closed := decodeMenu[diningSessionDTO](t, staffRequest(t, f.handler, "POST", "/sessions/"+session.ID+"/close", root.AccessToken, map[string]any{}), 200)
	if closed.Status != "closed" || closed.Table.Status != "available" {
		t.Fatal("empty session close did not release its table")
	}
	for _, secret := range []string{root.AccessToken, staff.AccessToken, originalPassword, "password_hash"} {
		if strings.Contains(f.logs.String(), secret) {
			t.Fatal("dining log leaked credentials")
		}
	}
}

func TestDiningInactiveTablesPaginationAndInputValidation(t *testing.T) {
	f, service, root, staff := setupDining(t)
	ctx := context.Background()
	first, err := service.CreateTable(ctx, root.AccessToken, "01")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateTable(ctx, root.AccessToken, "1"); err != nil {
		t.Fatal("leading-zero table labels should remain distinct")
	}
	disabled := false
	if _, err := service.UpdateTable(ctx, root.AccessToken, first.ID, domain.TablePatch{Active: &disabled}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.OpenSession(ctx, staff.AccessToken, first.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("opened an inactive table")
	}
	if _, err := service.CreateTable(ctx, root.AccessToken, "01"); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("inactive table label was reused")
	}
	active := decodeMenu[tablePageDTO](t, staffRequest(t, f.handler, "GET", "/tables", staff.AccessToken, nil), 200)
	if active.Total != 1 || active.Items[0].Number != "1" {
		t.Fatal("staff saw inactive tables")
	}
	far := decodeMenu[tablePageDTO](t, staffRequest(t, f.handler, "GET", "/tables?active=all&offset=10000", root.AccessToken, nil), 200)
	if far.Total != 2 || far.Items == nil || len(far.Items) != 0 {
		t.Fatal("empty far page lost count or returned null")
	}
	repeated := staffRequest(t, f.handler, "GET", "/tables?active=all&limit=1", root.AccessToken, nil)
	again := staffRequest(t, f.handler, "GET", "/tables?active=all&limit=1", root.AccessToken, nil)
	if repeated.Code != 200 || repeated.Body.String() != again.Body.String() {
		t.Fatal("table ordering is unstable")
	}
	for _, raw := range []string{"active=", "active=TRUE", "limit=0", "limit=101", "offset=-1", "offset=10001",
		"status=open", "status=", "unknown=x", "active=true&active=all", "q=01"} {
		if res := staffRequest(t, f.handler, "GET", "/tables?"+raw, root.AccessToken, nil); res.Code != 400 {
			t.Fatalf("invalid table filter accepted: %s", raw)
		}
	}
	for _, patch := range []map[string]any{{}, {"active": nil}, {"number": nil, "active": true}, {"number": ""}, {"status": "available"}} {
		if res := staffRequest(t, f.handler, "PATCH", "/tables/"+first.ID, root.AccessToken, patch); res.Code != 400 {
			t.Fatal("invalid table patch accepted")
		}
	}
	for _, body := range []any{nil, json.RawMessage("null"), map[string]any{"opened_by": root.User.ID}, map[string]any{"status": "open"}} {
		if res := staffRequest(t, f.handler, "POST", "/tables/"+first.ID+"/sessions", staff.AccessToken, body); res.Code != 400 {
			t.Fatalf("session accepted nonempty/missing object or client-owned actor: %d", res.Code)
		}
	}
	for _, path := range []string{"/sessions/not-an-id", "/sessions/" + uuid.NewString()} {
		want := 404
		if strings.Contains(path, "not-an-id") {
			want = 400
		}
		if res := staffRequest(t, f.handler, "GET", path, staff.AccessToken, nil); res.Code != want {
			t.Fatal("invalid/missing session returned wrong status")
		}
	}
	if res := staffRequest(t, f.handler, "POST", "/tables/"+uuid.NewString()+"/sessions", staff.AccessToken, map[string]any{}); res.Code != 404 {
		t.Fatal("opening missing table must return 404")
	}
}

func TestDiningRBACAndLiveActorGuards(t *testing.T) {
	f, service, root, staff := setupDining(t)
	ctx := context.Background()
	table, err := service.CreateTable(ctx, root.AccessToken, "T1")
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []struct{ method, path string }{{"POST", "/tables"}, {"PATCH", "/tables/not-an-id"}} {
		if res := staffRequest(t, f.handler, route.method, route.path, staff.AccessToken, map[string]string{"unknown": "field"}); res.Code != 403 {
			t.Fatal("staff reached table administration before guard")
		}
	}
	for _, path := range []string{"/tables?active=false", "/tables?active=all"} {
		if res := staffRequest(t, f.handler, "GET", path, staff.AccessToken, nil); res.Code != 403 {
			t.Fatal("staff accessed inactive table administration")
		}
	}
	if res := staffRequest(t, f.handler, "GET", "/tables", "", nil); res.Code != 401 {
		t.Fatal("anonymous client read tables")
	}
	principal, err := f.service.Authenticate(ctx, staff.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	digest, _ := (token.Opaque{}).Digest(staff.AccessToken, "a")
	actor := auth.Actor{UserID: staff.User.ID, SessionID: principal.SessionID, AccessHash: digest}
	store := diningpostgres.NewStore(f.pool)
	if _, err := store.ListTables(ctx, actor, domain.Filter{Limit: 20, Active: "all"}, f.now); !errors.Is(err, auth.ErrForbidden) {
		t.Fatal("store bypassed inactive-view root guard")
	}
	if _, err := f.pool.Exec(ctx, "UPDATE users SET must_change_password=true WHERE id=$1", staff.User.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.OpenSession(ctx, staff.AccessToken, table.ID); !errors.Is(err, auth.ErrPasswordChangeRequired) {
		t.Fatal("forced-password-change staff opened a session")
	}
	if _, err := store.OpenSession(ctx, actor, table.ID, f.now); !errors.Is(err, auth.ErrPasswordChangeRequired) {
		t.Fatal("store trusted stale forced-password state")
	}
	if _, err := f.pool.Exec(ctx, "UPDATE users SET must_change_password=false WHERE id=$1", staff.User.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Logout(ctx, staff.AccessToken); err != nil {
		t.Fatal(err)
	}
	if _, err := store.OpenSession(ctx, actor, table.ID, f.now); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatal("revoked actor opened a session directly")
	}
}

func TestConcurrentDiningOpenHasOneWinner(t *testing.T) {
	for _, sameActor := range []bool{false, true} {
		t.Run(map[bool]string{false: "different_users", true: "same_user"}[sameActor], func(t *testing.T) {
			f, service, root, staff := setupDining(t)
			ctx := context.Background()
			table, err := service.CreateTable(ctx, root.AccessToken, "T1")
			if err != nil {
				t.Fatal(err)
			}
			accesses := []string{root.AccessToken, staff.AccessToken}
			if sameActor {
				accesses[0] = staff.AccessToken
			}
			start := make(chan struct{})
			results := make(chan error, 2)
			var workers sync.WaitGroup
			for _, access := range accesses {
				workers.Go(func() {
					<-start
					_, err := service.OpenSession(ctx, access, table.ID)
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
				case errors.Is(err, domain.ErrConflict):
					conflict++
				default:
					t.Fatal(err)
				}
			}
			if success != 1 || conflict != 1 {
				t.Fatalf("success=%d conflict=%d", success, conflict)
			}
			var count int
			if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM dining_sessions WHERE table_id=$1", table.ID).Scan(&count); err != nil || count != 1 {
				t.Fatal("concurrent opening created duplicate sessions")
			}
			if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM audit_logs WHERE action='dining.session_opened'").Scan(&count); err != nil || count != 1 {
				t.Fatal("concurrent opening created duplicate audit events")
			}
		})
	}
}

func TestDiningAuditFailureRollsBackAllChanges(t *testing.T) {
	f, service, root, staff := setupDining(t)
	ctx := context.Background()
	table, err := service.CreateTable(ctx, root.AccessToken, "T1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `ALTER TABLE audit_logs ADD CONSTRAINT reject_dining_audit CHECK (action NOT LIKE 'dining.%') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateTable(ctx, root.AccessToken, "Must rollback"); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("table creation ignored audit failure")
	}
	disabled := false
	if _, err := service.UpdateTable(ctx, root.AccessToken, table.ID, domain.TablePatch{Active: &disabled}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("table edit ignored audit failure")
	}
	if _, err := service.OpenSession(ctx, staff.AccessToken, table.ID); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("session opening ignored audit failure")
	}
	page, err := service.ListTables(ctx, staff.AccessToken, domain.Filter{Limit: 20})
	if err != nil || page.Total != 1 || !page.Items[0].Active || page.Items[0].Status != "available" {
		t.Fatal("failed audit left partial table state")
	}
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM dining_sessions").Scan(&count); err != nil || count != 0 {
		t.Fatal("failed audit left an unaudited session")
	}
}

func TestConcurrentDiningOpenAndDisableHaveOneWinner(t *testing.T) {
	f, service, root, staff := setupDining(t)
	ctx := context.Background()
	table, err := service.CreateTable(ctx, root.AccessToken, "T1")
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var workers sync.WaitGroup
	var openErr, disableErr error
	workers.Go(func() {
		<-start
		_, openErr = service.OpenSession(ctx, staff.AccessToken, table.ID)
	})
	workers.Go(func() {
		<-start
		disabled := false
		_, disableErr = service.UpdateTable(ctx, root.AccessToken, table.ID, domain.TablePatch{Active: &disabled})
	})
	close(start)
	workers.Wait()
	if !((openErr == nil && errors.Is(disableErr, domain.ErrConflict)) ||
		(disableErr == nil && errors.Is(openErr, domain.ErrConflict))) {
		t.Fatalf("open=%v disable=%v", openErr, disableErr)
	}
	page, err := service.ListTables(ctx, root.AccessToken, domain.Filter{Limit: 20, Active: "all"})
	if err != nil || len(page.Items) != 1 {
		t.Fatal("cannot read table after race")
	}
	final := page.Items[0]
	if openErr == nil && (!final.Active || final.Status != "occupied") {
		t.Fatal("opening winner left an inactive/unoccupied table")
	}
	if disableErr == nil && (final.Active || final.Status != "available" || final.CurrentSessionID != nil) {
		t.Fatal("disable winner left an open session")
	}
	var count int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs
		WHERE action IN ('dining.table_updated','dining.session_opened')`).Scan(&count); err != nil || count != 1 {
		t.Fatal("race must commit exactly one mutation audit event")
	}
}

func TestDiningDatabaseConstraintsAndHistory(t *testing.T) {
	f, service, root, staff := setupDining(t)
	ctx := context.Background()
	table, err := service.CreateTable(ctx, root.AccessToken, "T1")
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.OpenSession(ctx, staff.AccessToken, table.ID)
	if err != nil {
		t.Fatal(err)
	}
	reject := func(code, query string, args ...any) {
		t.Helper()
		_, err := f.pool.Exec(ctx, query, args...)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != code {
			t.Fatalf("expected PostgreSQL %s, got %v", code, err)
		}
	}
	reject("23505", `INSERT INTO dining_sessions (id,table_id,opened_by) VALUES ($1,$2,$3)`, uuid.NewString(), table.ID, root.User.ID)
	reject("23514", "UPDATE restaurant_tables SET active=false WHERE id=$1", table.ID)
	reject("23514", "UPDATE restaurant_tables SET number='Changed' WHERE id=$1", table.ID)
	reject("23514", "UPDATE dining_sessions SET opened_by=$1 WHERE id=$2", root.User.ID, session.ID)
	reject("23514", "UPDATE dining_sessions SET closed_at=opened_at WHERE id=$1", session.ID)
	reject("23514", "DELETE FROM dining_sessions WHERE id=$1", session.ID)
	reject("23514", "DELETE FROM restaurant_tables WHERE id=$1", table.ID)
	// Fixture-only SQL validates DB transitions/history, not a production close
	// workflow. The API close use case must wait for order/payment invariants.
	if _, err := f.pool.Exec(ctx, "UPDATE dining_sessions SET status='closed',closed_at=opened_at WHERE id=$1", session.ID); err != nil {
		t.Fatal(err)
	}
	reject("23514", "UPDATE dining_sessions SET status='open',closed_at=NULL WHERE id=$1", session.ID)
	old, err := service.GetSession(ctx, root.AccessToken, session.ID)
	if err != nil || old.Status != "closed" || old.Table.Status != "available" {
		t.Fatal("closed session history or derived availability incorrect")
	}
	next, err := service.OpenSession(ctx, root.AccessToken, table.ID)
	if err != nil || next.ID == session.ID {
		t.Fatal("new session did not get a new identity after DB fixture close")
	}
	old, err = service.GetSession(ctx, staff.AccessToken, session.ID)
	if err != nil || old.Table.CurrentSessionID == nil || *old.Table.CurrentSessionID != next.ID || old.Status != "closed" {
		t.Fatal("historical session must retain status while table reflects current occupancy")
	}
	other, err := service.CreateTable(ctx, root.AccessToken, "Inactive")
	if err != nil {
		t.Fatal(err)
	}
	disabled := false
	if _, err := service.UpdateTable(ctx, root.AccessToken, other.ID, domain.TablePatch{Active: &disabled}); err != nil {
		t.Fatal(err)
	}
	reject("23514", `INSERT INTO dining_sessions (id,table_id,opened_by) VALUES ($1,$2,$3)`, uuid.NewString(), other.ID, root.User.ID)
}
