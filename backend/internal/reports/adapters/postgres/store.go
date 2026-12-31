package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	auth "restaurant-management-app/internal/auth/domain"
	platform "restaurant-management-app/internal/platform/postgres"
	"restaurant-management-app/internal/reports/application"
	"restaurant-management-app/internal/reports/domain"
)

type Store struct{ pool *pgxpool.Pool }

var _ application.Store = (*Store)(nil)

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Use financial headers, not allocation joins: one event must count exactly
// once. All aggregates, collector membership and pagination share one snapshot.
// Go supplies every UTC day boundary, avoiding Go/PostgreSQL tzdb drift.
const dailySQL = `
WITH windows AS MATERIALIZED (
    SELECT * FROM jsonb_to_recordset($3::jsonb) AS w(date text,start_at timestamptz,end_at timestamptz)
), events AS MATERIALIZED (
    SELECT p.created_at,p.collected_by,p.amount_cents::numeric AS gross,
        0::numeric AS refunds,1::bigint AS payment_count,0::bigint AS refund_count
    FROM payments p WHERE p.created_at>=$1 AND p.created_at<$2
    UNION ALL
    SELECT r.created_at,p.collected_by,0::numeric,r.amount_cents::numeric,0::bigint,1::bigint
    FROM refunds r JOIN payments p ON p.id=r.payment_id
    WHERE r.created_at>=$1 AND r.created_at<$2
), daily AS MATERIALIZED (
    SELECT w.date,e.collected_by,sum(e.gross) AS gross,sum(e.refunds) AS refunds,
        sum(e.payment_count) AS payment_count,sum(e.refund_count) AS refund_count
    FROM events e JOIN windows w ON e.created_at>=w.start_at AND e.created_at<w.end_at
    GROUP BY w.date,e.collected_by
), collectors AS MATERIALIZED (
    SELECT u.id,u.username,u.status FROM users u
    JOIN (SELECT DISTINCT collected_by FROM daily) c ON c.collected_by=u.id
), page AS MATERIALIZED (
    SELECT * FROM collectors ORDER BY lower(username) COLLATE "C",id LIMIT $4 OFFSET $5
), summary AS (
    SELECT w.date,coalesce(sum(d.gross),0) AS gross,coalesce(sum(d.refunds),0) AS refunds,
        coalesce(sum(d.payment_count),0) AS payment_count,coalesce(sum(d.refund_count),0) AS refund_count
    FROM windows w LEFT JOIN daily d ON d.date=w.date GROUP BY w.date
), report_rows AS (
    SELECT 0 AS kind,''::text AS collector_id,''::text AS username,''::text AS status,
        date,gross,refunds,payment_count,refund_count FROM summary
    UNION ALL
    SELECT 1,p.id::text,p.username,p.status,w.date,coalesce(d.gross,0),coalesce(d.refunds,0),
        coalesce(d.payment_count,0),coalesce(d.refund_count,0)
    FROM page p CROSS JOIN windows w LEFT JOIN daily d ON d.collected_by=p.id AND d.date=w.date
)
SELECT r.kind,r.collector_id,r.username,r.status,r.date,r.gross::text,r.refunds::text,
    r.payment_count::text,r.refund_count::text,(SELECT count(*) FROM collectors)
FROM report_rows r ORDER BY r.kind,lower(r.username) COLLATE "C",r.collector_id,r.date`

func parseTotals(values [4]string) (domain.Totals, error) {
	var parsed [4]int64
	for n, value := range values {
		number, err := strconv.ParseInt(value, 10, 64)
		if errors.Is(err, strconv.ErrRange) {
			return domain.Totals{}, domain.ErrOverflow
		}
		if err != nil || number < 0 {
			return domain.Totals{}, domain.ErrUnavailable
		}
		parsed[n] = number
	}
	var totals domain.Totals
	err := totals.Add(domain.Totals{GrossCollectedCents: parsed[0], RefundsCents: parsed[1], PaymentCount: parsed[2], RefundCount: parsed[3]})
	return totals, err
}

func (s *Store) Daily(ctx context.Context, actor auth.Actor, filter domain.Filter, now time.Time) (domain.Report, error) {
	var report domain.Report
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return report, domain.ErrUnavailable
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	if err := platform.AuthorizeActor(ctx, tx, actor, now, true, false); err != nil {
		if errors.Is(err, auth.ErrUnavailable) {
			return report, domain.ErrUnavailable
		}
		return report, err
	}
	windows, err := filter.Windows()
	if err != nil {
		return report, err
	}
	boundaries, err := json.Marshal(windows)
	if err != nil {
		return report, domain.ErrUnavailable
	}
	report = domain.Report{From: filter.From, To: filter.To, Timezone: domain.Timezone, Currency: "EUR",
		StartAt: windows[0].Start, EndAt: windows[len(windows)-1].End,
		Days: []domain.Day{}, Items: []domain.Collector{}, Limit: filter.Limit, Offset: filter.Offset}
	rows, err := tx.Query(ctx, dailySQL, report.StartAt, report.EndAt, string(boundaries), filter.Limit, filter.Offset)
	if err != nil {
		return report, domain.ErrUnavailable
	}
	for rows.Next() {
		var kind int
		var id, username, status, date string
		var values [4]string
		if err := rows.Scan(&kind, &id, &username, &status, &date, &values[0], &values[1], &values[2], &values[3], &report.Total); err != nil {
			rows.Close()
			return report, domain.ErrUnavailable
		}
		totals, err := parseTotals(values)
		if err != nil {
			rows.Close()
			return report, err
		}
		day := domain.Day{Date: date, Totals: totals}
		if kind == 0 {
			report.Days = append(report.Days, day)
			if err := report.Totals.Add(totals); err != nil {
				rows.Close()
				return report, err
			}
		} else {
			if len(report.Items) == 0 || report.Items[len(report.Items)-1].ID != id {
				report.Items = append(report.Items, domain.Collector{ID: id, Username: username, Status: status, Days: []domain.Day{}})
			}
			collector := &report.Items[len(report.Items)-1]
			collector.Days = append(collector.Days, day)
			if err := collector.Totals.Add(totals); err != nil {
				rows.Close()
				return report, err
			}
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return report, domain.ErrUnavailable
	}
	if len(report.Days) != len(windows) {
		return report, domain.ErrUnavailable
	}
	metadata, err := json.Marshal(map[string]any{"from": filter.From, "to": filter.To, "timezone": domain.Timezone, "limit": filter.Limit, "offset": filter.Offset})
	if err != nil {
		return report, domain.ErrUnavailable
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_logs (id,actor_id,action,entity_type,created_at,metadata)
		VALUES ($1,$2,'report.revenue_daily_viewed','report',$3,$4::jsonb)`, uuid.NewString(), actor.UserID, now, string(metadata)); err != nil {
		return report, domain.ErrUnavailable
	}
	if err := tx.Commit(ctx); err != nil {
		return report, domain.ErrUnavailable
	}
	return report, nil
}
