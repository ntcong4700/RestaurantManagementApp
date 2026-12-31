package http

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"restaurant-management-app/internal/auth/adapters/token"
	auth "restaurant-management-app/internal/auth/domain"
	dining "restaurant-management-app/internal/dining/domain"
	payment "restaurant-management-app/internal/payments/domain"
	reportpostgres "restaurant-management-app/internal/reports/adapters/postgres"
	reportapp "restaurant-management-app/internal/reports/application"
	reports "restaurant-management-app/internal/reports/domain"
)

type reportFixture struct {
	*paymentFixture
	reports *reportapp.Service
	next    atomic.Uint64
}

func setupReport(t *testing.T) *reportFixture {
	t.Helper()
	o := setupPayment(t)
	service := reportapp.NewService(o.f.service, token.Opaque{}, reportpostgres.NewStore(o.f.pool), func() time.Time { return o.f.now })
	o.f.handler = NewRouter(nil, slog.New(slog.NewJSONHandler(&o.f.logs, nil)), WithReports(service))
	return &reportFixture{paymentFixture: o, reports: service}
}
func reportTime(value string) time.Time {
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		panic("invalid fixture time")
	}
	return at
}

// Immutable ledger events are seeded with explicit historical timestamps in
// the isolated test schema. Never UPDATE ledger history to simulate dates.
func (o *reportFixture) insertPayment(ctx context.Context, collector string, price int64, quantities []int64, at time.Time, refund bool) (payment.Payment, error) {
	p := payment.Payment{ID: uuid.NewString(), SessionID: uuid.NewString(), CollectedBy: collector, Method: "cash", Currency: "EUR", CreatedAt: at}
	for _, qty := range quantities {
		amount, err := dining.CheckedMultiply(price, qty)
		if err != nil || p.AmountCents > math.MaxInt64-amount {
			return p, fmt.Errorf("invalid fixture amount")
		}
		p.AmountCents += amount
		p.Allocations = append(p.Allocations, payment.Allocation{ID: uuid.NewString(), OrderItemID: uuid.NewString(), Quantity: qty, UnitPriceCents: price, AmountCents: amount})
	}
	tx, err := o.f.pool.Begin(ctx)
	if err != nil {
		return p, err
	}
	defer tx.Rollback(ctx)
	menuID, tableID := uuid.NewString(), uuid.NewString()
	number := fmt.Sprintf("R%d", o.next.Add(1))
	for _, query := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO menu_items (id,category_id,menu_number,name,price_cents) VALUES ($1,$2,$3,'Report fixture',$4)`, []any{menuID, o.item.Category.ID, number, price}},
		{`INSERT INTO restaurant_tables (id,number) VALUES ($1,$2)`, []any{tableID, "R-" + p.ID}},
		{`INSERT INTO dining_sessions (id,table_id,opened_by,opened_at) VALUES ($1,$2,$3,$4)`, []any{p.SessionID, tableID, collector, at.Add(-time.Minute)}},
	} {
		if _, err := tx.Exec(ctx, query.sql, query.args...); err != nil {
			return p, err
		}
	}
	for _, a := range p.Allocations {
		if _, err := tx.Exec(ctx, `INSERT INTO order_items (id,session_id,menu_item_id,menu_number_snapshot,name_snapshot,unit_price_cents,currency,ordered_qty,created_by,created_at)
			VALUES ($1,$2,$3,$4,'Report fixture',$5,'EUR',$6,$7,$8)`,
			a.OrderItemID, p.SessionID, menuID, number, price, a.Quantity, collector, at.Add(-time.Minute)); err != nil {
			return p, err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO payments (id,session_id,collected_by,method,amount_cents,created_at)
		VALUES ($1,$2,$3,'cash',$4,$5)`, p.ID, p.SessionID, collector, p.AmountCents, at); err != nil {
		return p, err
	}
	for _, a := range p.Allocations {
		if _, err := tx.Exec(ctx, `INSERT INTO payment_allocations (id,payment_id,order_item_id,quantity,unit_price_cents,amount_cents)
			VALUES ($1,$2,$3,$4,$5,$6)`, a.ID, p.ID, a.OrderItemID, a.Quantity, a.UnitPriceCents, a.AmountCents); err != nil {
			return p, err
		}
	}
	if refund {
		if err := o.writeRefund(ctx, tx, p, quantities, at); err != nil {
			return p, err
		}
	}
	return p, tx.Commit(ctx)
}
func (o *reportFixture) seedPayment(t *testing.T, collector string, price int64, quantities []int64, at string) payment.Payment {
	t.Helper()
	p, err := o.insertPayment(context.Background(), collector, price, quantities, reportTime(at), false)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func (o *reportFixture) writeRefund(ctx context.Context, tx pgx.Tx, p payment.Payment, quantities []int64, at time.Time) error {
	refundID := uuid.NewString()
	var total int64
	for n, qty := range quantities {
		amount, err := dining.CheckedMultiply(p.Allocations[n].UnitPriceCents, qty)
		if err != nil || total > math.MaxInt64-amount {
			return fmt.Errorf("invalid fixture refund")
		}
		total += amount
	}
	if _, err := tx.Exec(ctx, `INSERT INTO refunds (id,payment_id,processed_by,reason,amount_cents,created_at)
		VALUES ($1,$2,$3,'Report fixture',$4,$5)`, refundID, p.ID, o.root.User.ID, total, at); err != nil {
		return err
	}
	for n, qty := range quantities {
		if qty == 0 {
			continue
		}
		a := p.Allocations[n]
		if _, err := tx.Exec(ctx, `INSERT INTO refund_allocations (id,refund_id,payment_allocation_id,quantity,amount_cents)
			VALUES ($1,$2,$3,$4,$5)`, uuid.NewString(), refundID, a.ID, qty, a.UnitPriceCents*qty); err != nil {
			return err
		}
	}
	return nil
}
func (o *reportFixture) seedRefund(t *testing.T, p payment.Payment, quantities []int64, at string) {
	t.Helper()
	ctx := context.Background()
	tx, err := o.f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if err := o.writeRefund(ctx, tx, p, quantities, reportTime(at)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}
func (o *reportFixture) daily(t *testing.T, from, to string) reports.Report {
	t.Helper()
	return decodeMenu[reports.Report](t, paymentRequest(t, o.f.handler, "GET", "/reports/revenue/daily?from="+from+"&to="+to, o.root.AccessToken, "", nil), 200)
}

func TestDailyReportAttributionRefundDaysAndPagination(t *testing.T) {
	o := setupReport(t)
	p := o.seedPayment(t, o.staff.User.ID, 100, []int64{1, 2}, "2026-03-28T22:59:59Z")
	o.seedPayment(t, o.root.User.ID, 250, []int64{2}, "2026-03-28T23:00:00Z")
	o.seedRefund(t, p, []int64{1, 1}, "2026-03-29T22:00:00Z")
	o.seedPayment(t, o.staff.User.ID, 999, []int64{1}, "2026-03-30T22:00:00Z") // Exclusive end.
	o.seedPayment(t, o.staff.User.ID, 888, []int64{1}, "2026-03-27T22:59:59Z") // Before start.
	if _, err := o.f.pool.Exec(context.Background(), "UPDATE users SET status='disabled',disabled_at=now() WHERE id=$1", o.staff.User.ID); err != nil {
		t.Fatal(err)
	}
	report := o.daily(t, "2026-03-28", "2026-03-30")
	if report.Total != 2 || len(report.Items) != 2 || report.Timezone != "Europe/Berlin" || report.Currency != "EUR" ||
		report.Totals.GrossCollectedCents != 800 || report.Totals.RefundsCents != 200 || report.Totals.NetCollectedCents != 600 ||
		report.Totals.PaymentCount != 2 || report.Totals.RefundCount != 1 {
		t.Fatalf("incorrect collection totals: %+v", report)
	}
	if len(report.Days) != 3 || report.Days[0].Totals.GrossCollectedCents != 300 || report.Days[1].Totals.GrossCollectedCents != 500 ||
		report.Days[2].Totals.NetCollectedCents != -200 {
		t.Fatal("refund assigned to payment date instead of refund date")
	}
	if report.Items[0].ID != o.staff.User.ID || report.Items[0].Status != "disabled" || report.Items[0].Totals.RefundsCents != 200 ||
		report.Items[1].ID != o.root.User.ID || report.Items[1].Totals.RefundsCents != 0 {
		t.Fatal("refund assigned to processor or disabled collector omitted")
	}
	for _, query := range []string{"&limit=1&offset=1", "&offset=100"} {
		page := decodeMenu[reports.Report](t, paymentRequest(t, o.f.handler, "GET", "/reports/revenue/daily?from=2026-03-28&to=2026-03-30"+query, o.root.AccessToken, "", nil), 200)
		if page.Total != 2 || page.Totals != report.Totals || len(page.Days) != 3 || page.Items == nil {
			t.Fatal("pagination changed whole-period totals")
		}
		if query == "&offset=100" && len(page.Items) != 0 {
			t.Fatal("empty collector page not empty")
		}
	}
	var count int
	if err := o.f.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE action='report.revenue_daily_viewed'
		AND actor_id=$1 AND entity_type='report' AND entity_id IS NULL
		AND metadata->>'from'='2026-03-28' AND metadata->>'to'='2026-03-30'
		AND metadata->>'timezone'='Europe/Berlin'`, o.root.User.ID).Scan(&count); err != nil || count != 3 {
		t.Fatal("successful page views were not audited")
	}
}

func TestReportDSTAndDatabaseTimezoneIndependence(t *testing.T) {
	for _, tt := range []struct {
		date, start, middle1, middle2, end string
		hours                              time.Duration
	}{
		{"2026-03-29", "2026-03-28T23:00:00Z", "2026-03-29T00:30:00Z", "2026-03-29T01:30:00Z", "2026-03-29T22:00:00Z", 23},
		{"2026-10-25", "2026-10-24T22:00:00Z", "2026-10-25T00:30:00Z", "2026-10-25T01:30:00Z", "2026-10-25T23:00:00Z", 25},
	} {
		t.Run(tt.date, func(t *testing.T) {
			o := setupReport(t)
			start, end := reportTime(tt.start), reportTime(tt.end)
			for _, event := range []struct {
				at     time.Time
				amount int64
			}{
				{start.Add(-time.Microsecond), 1}, {start, 2}, {reportTime(tt.middle1), 3},
				{reportTime(tt.middle2), 5}, {end.Add(-time.Microsecond), 7}, {end, 11},
			} {
				if _, err := o.insertPayment(context.Background(), o.staff.User.ID, event.amount, []int64{1}, event.at, false); err != nil {
					t.Fatal(err)
				}
			}
			cfg := o.f.pool.Config()
			cfg.ConnConfig.RuntimeParams["timezone"] = "Pacific/Honolulu"
			pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			service := reportapp.NewService(o.f.service, token.Opaque{}, reportpostgres.NewStore(pool), func() time.Time { return o.f.now })
			result, err := service.Daily(context.Background(), o.root.AccessToken, reports.Filter{From: tt.date, To: tt.date, Limit: 20})
			if err != nil {
				t.Fatal(err)
			}
			if result.Totals.GrossCollectedCents != 17 || result.Totals.PaymentCount != 4 || len(result.Days) != 1 ||
				!result.StartAt.Equal(start) || !result.EndAt.Equal(end) || result.EndAt.Sub(result.StartAt) != tt.hours*time.Hour {
				t.Fatal("DST boundary or repeated hour miscounted")
			}
		})
	}
}

func TestReportRefundOnlyFreeEventsAndZeroDays(t *testing.T) {
	o := setupReport(t)
	p := o.seedPayment(t, o.staff.User.ID, 100, []int64{2}, "2026-01-01T10:00:00Z")
	o.seedRefund(t, p, []int64{1}, "2026-01-02T10:00:00Z")
	o.seedPayment(t, o.root.User.ID, 0, []int64{1}, "2026-01-02T12:00:00Z")
	if _, err := o.f.pool.Exec(context.Background(), `INSERT INTO users (id,username,password_hash,role) VALUES ($1,'no_events','fixture-hash','staff')`, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	line := o.add(t, 1)
	if _, err := o.dining.CancelItem(context.Background(), o.root.AccessToken, o.session.ID, line.ID, dining.CancelInput{Quantity: 1, Reason: "Unpaid cancellation"}); err != nil {
		t.Fatal(err)
	}
	report := o.daily(t, "2026-01-02", "2026-01-03")
	if report.Total != 2 || report.Totals.GrossCollectedCents != 0 || report.Totals.RefundsCents != 100 || report.Totals.NetCollectedCents != -100 ||
		report.Totals.PaymentCount != 1 || report.Totals.RefundCount != 1 {
		t.Fatal("refund-only collector, free event or cancellation accounting incorrect")
	}
	if len(report.Days) != 2 || report.Days[1].Totals != (reports.Totals{}) {
		t.Fatal("zero day omitted")
	}
	empty := o.daily(t, "2026-01-03", "2026-01-03")
	if empty.Total != 0 || empty.Items == nil || len(empty.Items) != 0 || len(empty.Days) != 1 || empty.Totals != (reports.Totals{}) {
		t.Fatal("empty report contract incorrect")
	}
}

func TestReportGuardsValidationAndAdapterAuthorization(t *testing.T) {
	o := setupReport(t)
	for _, query := range []string{"", "?from=bad&unknown=1", "?from=2026-01-01&to=2026-01-01&collector_id=" + o.staff.User.ID} {
		if res := paymentRequest(t, o.f.handler, "GET", "/reports/revenue/daily"+query, o.staff.AccessToken, "", nil); res.Code != 403 {
			t.Fatal("staff reached report validation")
		}
		if res := paymentRequest(t, o.f.handler, "GET", "/reports/revenue/daily"+query, "", "", nil); res.Code != 401 {
			t.Fatal("report endpoint public")
		}
	}
	for _, query := range []string{
		"", "?from=2026-01-01", "?from=2026-01-01&to=", "?from=2025-02-29&to=2025-03-01",
		"?from=2026-01-02&to=2026-01-01", "?from=2026-01-01&to=2026-02-01",
		"?from=2026-01-01&from=2026-01-02&to=2026-01-03",
		"?from=2026-01-01&to=2026-01-01&limit=0", "?from=2026-01-01&to=2026-01-01&offset=10001",
		"?from=2026-01-01&to=2026-01-01&limit=1&limit=2", "?from=2026-01-01&to=2026-01-01&unknown=1",
	} {
		if res := paymentRequest(t, o.f.handler, "GET", "/reports/revenue/daily"+query, o.root.AccessToken, "", nil); res.Code != 400 {
			t.Fatalf("invalid report filter accepted: %d %s", res.Code, res.Body)
		}
	}
	ctx := context.Background()
	principal, err := o.f.service.Authenticate(ctx, o.staff.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := (token.Opaque{}).Digest(o.staff.AccessToken, "a")
	if err != nil {
		t.Fatal(err)
	}
	actor := auth.Actor{UserID: principal.User.ID, SessionID: principal.SessionID, AccessHash: hash}
	if _, err := reportpostgres.NewStore(o.f.pool).Daily(ctx, actor, reports.Filter{}, o.f.now); !errors.Is(err, auth.ErrForbidden) {
		t.Fatal("SQL adapter did not enforce root access")
	}
	if _, err := o.f.pool.Exec(ctx, "UPDATE users SET must_change_password=true WHERE id=$1", o.root.User.ID); err != nil {
		t.Fatal(err)
	}
	if res := paymentRequest(t, o.f.handler, "GET", "/reports/revenue/daily", o.root.AccessToken, "", nil); res.Code != 403 {
		t.Fatal("forced password change bypassed")
	}
	if _, err := o.f.pool.Exec(ctx, "UPDATE users SET must_change_password=false WHERE id=$1", o.root.User.ID); err != nil {
		t.Fatal(err)
	}
	if err := o.f.service.Logout(ctx, o.root.AccessToken); err != nil {
		t.Fatal(err)
	}
	if res := paymentRequest(t, o.f.handler, "GET", "/reports/revenue/daily?from=2026-01-01&to=2026-01-01", o.root.AccessToken, "", nil); res.Code != 401 {
		t.Fatal("revoked root read report")
	}
	var count int
	if err := o.f.pool.QueryRow(ctx, "SELECT count(*) FROM audit_logs WHERE action='report.revenue_daily_viewed'").Scan(&count); err != nil || count != 0 {
		t.Fatal("failed report request generated view audit")
	}
}

func TestReportAuditFailureDoesNotReturnFinancialData(t *testing.T) {
	for _, mode := range []string{"audit", "commit"} {
		t.Run(mode, func(t *testing.T) {
			o := setupReport(t)
			o.seedPayment(t, o.staff.User.ID, 123, []int64{1}, "2026-01-01T10:00:00Z")
			ctx := context.Background()
			sql := `ALTER TABLE audit_logs ADD CONSTRAINT reject_report CHECK (action<>'report.revenue_daily_viewed') NOT VALID`
			if mode == "commit" {
				sql = `CREATE FUNCTION reject_report_commit() RETURNS trigger LANGUAGE plpgsql AS $$
				BEGIN RAISE EXCEPTION 'fixture-only failure' USING ERRCODE='23514'; END; $$;
				CREATE CONSTRAINT TRIGGER reject_report_commit AFTER INSERT ON audit_logs
				DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_report_commit()`
			}
			if _, err := o.f.pool.Exec(ctx, sql); err != nil {
				t.Fatal(err)
			}
			res := paymentRequest(t, o.f.handler, "GET", "/reports/revenue/daily?from=2026-01-01&to=2026-01-01", o.root.AccessToken, "", nil)
			if res.Code != 500 {
				t.Fatal("unaudited report returned success")
			}
			if strings.Contains(res.Body.String(), "gross_collected_cents") || strings.Contains(res.Body.String(), o.staff.User.ID) {
				t.Fatal("financial data returned before audit commit")
			}
			var count int
			if err := o.f.pool.QueryRow(ctx, "SELECT count(*) FROM audit_logs WHERE action='report.revenue_daily_viewed'").Scan(&count); err != nil || count != 0 {
				t.Fatal("audit rollback failed")
			}
			drop := `ALTER TABLE audit_logs DROP CONSTRAINT reject_report`
			if mode == "commit" {
				drop = `DROP TRIGGER reject_report_commit ON audit_logs`
			}
			if _, err := o.f.pool.Exec(ctx, drop); err != nil {
				t.Fatal(err)
			}
			if report := o.daily(t, "2026-01-01", "2026-01-01"); report.Totals.GrossCollectedCents != 123 {
				t.Fatal("failed report mutated ledger")
			}
		})
	}
}

func TestReportOverflowIsExplicitAndCanBeNarrowed(t *testing.T) {
	for _, mode := range []string{"daily", "period", "refunds"} {
		t.Run(mode, func(t *testing.T) {
			o := setupReport(t)
			first := o.seedPayment(t, o.staff.User.ID, math.MaxInt64, []int64{1}, "2026-01-01T10:00:00Z")
			date := "2026-01-01T12:00:00Z"
			if mode == "period" {
				date = "2026-01-02T12:00:00Z"
			}
			second := o.seedPayment(t, o.root.User.ID, 1, []int64{1}, date)
			from, to := "2026-01-01", "2026-01-02"
			if mode == "refunds" {
				o.seedRefund(t, first, []int64{1}, "2026-01-03T10:00:00Z")
				o.seedRefund(t, second, []int64{1}, "2026-01-03T12:00:00Z")
				from, to = "2026-01-03", "2026-01-03"
			}
			res := paymentRequest(t, o.f.handler, "GET", "/reports/revenue/daily?from="+from+"&to="+to, o.root.AccessToken, "", nil)
			if res.Code != 422 {
				t.Fatalf("overflow returned %d: %s", res.Code, res.Body)
			}
			if mode == "period" {
				narrow := o.daily(t, "2026-01-01", "2026-01-01")
				if narrow.Totals.GrossCollectedCents != math.MaxInt64 {
					t.Fatal("int64 boundary lost precision")
				}
			}
		})
	}
}

func TestReportSingleStatementSnapshotDuringLedgerCommits(t *testing.T) {
	o := setupReport(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	at := reportTime("2026-01-01T10:00:00Z")
	if _, err := o.insertPayment(ctx, o.staff.User.ID, 100, []int64{1}, at, true); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	result := make(chan error, 1)
	var workers sync.WaitGroup
	workers.Go(func() {
		<-start
		for range 10 {
			if _, err := o.insertPayment(ctx, o.staff.User.ID, 100, []int64{1}, at, true); err != nil {
				result <- err
				return
			}
		}
		result <- nil
	})
	defer func() { cancel(); workers.Wait() }()
	close(start)
	for range 10 {
		report, err := o.reports.Daily(ctx, o.root.AccessToken, reports.Filter{From: "2026-01-01", To: "2026-01-01", Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		if report.Total != 1 || len(report.Items) != 1 || report.Totals.GrossCollectedCents != report.Totals.RefundsCents ||
			report.Totals.PaymentCount != report.Totals.RefundCount || report.Items[0].Totals != report.Totals {
			t.Fatal("report mixed ledger snapshots")
		}
	}
	workers.Wait()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}
