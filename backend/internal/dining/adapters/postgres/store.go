package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/dining/application"
	"restaurant-management-app/internal/dining/domain"
	platform "restaurant-management-app/internal/platform/postgres"
)

type Store struct{ pool *pgxpool.Pool }

var _ application.Store = (*Store)(nil)

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

func databaseError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505", "23514":
			return domain.ErrConflict
		case "23503":
			return domain.ErrNotFound
		}
	}
	return domain.ErrUnavailable
}

func (s *Store) transaction(ctx context.Context, actor auth.Actor, now time.Time, rootOnly, exclusiveActor bool, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.ErrUnavailable
	}
	defer func() {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rollbackCtx)
	}()
	if err := platform.AuthorizeActor(ctx, tx, actor, now, rootOnly, exclusiveActor); err != nil {
		if errors.Is(err, auth.ErrUnavailable) {
			return domain.ErrUnavailable
		}
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ErrUnavailable
	}
	return nil
}

func audit(ctx context.Context, tx pgx.Tx, actorID, action, entityType, entityID string, now time.Time) error {
	if _, err := tx.Exec(ctx, `INSERT INTO audit_logs (id,actor_id,action,entity_type,entity_id,created_at)
		VALUES ($1,$2,$3,$4,$5,$6)`, uuid.NewString(), actorID, action, entityType, entityID, now); err != nil {
		return domain.ErrUnavailable
	}
	return nil
}

func availability(current *string) string {
	if current != nil {
		return "occupied"
	}
	return "available"
}

const tableSelect = `SELECT t.id,t.number,t.active,t.created_at,s.id
	FROM restaurant_tables t LEFT JOIN dining_sessions s ON s.table_id=t.id AND s.status='open' WHERE t.id=$1`

func readTable(row pgx.Row) (domain.Table, error) {
	var table domain.Table
	if err := row.Scan(&table.ID, &table.Number, &table.Active, &table.CreatedAt, &table.CurrentSessionID); err != nil {
		return table, databaseError(err)
	}
	table.Status = availability(table.CurrentSessionID)
	return table, nil
}

// Lock the table before reading occupancy in a fresh statement/snapshot. A
// join evaluated before waiting on a lock could miss a just-committed opening.
func lockTable(ctx context.Context, tx pgx.Tx, id string) error {
	var found string
	if err := tx.QueryRow(ctx, "SELECT id FROM restaurant_tables WHERE id=$1 FOR UPDATE", id).Scan(&found); err != nil {
		return databaseError(err)
	}
	return nil
}

func (s *Store) CreateTable(ctx context.Context, actor auth.Actor, number string, now time.Time) (domain.Table, error) {
	var table domain.Table
	err := s.transaction(ctx, actor, now, true, true, func(tx pgx.Tx) error {
		id := uuid.NewString()
		if _, err := tx.Exec(ctx, "INSERT INTO restaurant_tables (id,number,created_at) VALUES ($1,$2,$3)", id, number, now); err != nil {
			return databaseError(err)
		}
		var err error
		table, err = readTable(tx.QueryRow(ctx, tableSelect, id))
		if err != nil {
			return err
		}
		return audit(ctx, tx, actor.UserID, "dining.table_created", "restaurant_table", id, now)
	})
	return table, err
}

func (s *Store) UpdateTable(ctx context.Context, actor auth.Actor, id string, patch domain.TablePatch, now time.Time) (domain.Table, error) {
	var table domain.Table
	err := s.transaction(ctx, actor, now, true, true, func(tx pgx.Tx) error {
		if err := lockTable(ctx, tx, id); err != nil {
			return err
		}
		current, err := readTable(tx.QueryRow(ctx, tableSelect, id))
		if err != nil {
			return err
		}
		table = current
		if patch.Number != nil {
			table.Number = *patch.Number
		}
		if patch.Active != nil {
			table.Active = *patch.Active
		}
		if table.Number == current.Number && table.Active == current.Active {
			return nil
		}
		if current.CurrentSessionID != nil {
			return domain.ErrConflict
		}
		if _, err := tx.Exec(ctx, "UPDATE restaurant_tables SET number=$1,active=$2 WHERE id=$3", table.Number, table.Active, id); err != nil {
			return databaseError(err)
		}
		return audit(ctx, tx, actor.UserID, "dining.table_updated", "restaurant_table", id, now)
	})
	return table, err
}

func (s *Store) ListTables(ctx context.Context, actor auth.Actor, filter domain.Filter, now time.Time) (domain.TablePage, error) {
	page := domain.TablePage{Items: []domain.Table{}, Limit: filter.Limit, Offset: filter.Offset}
	err := s.transaction(ctx, actor, now, filter.Administrative(), false, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `WITH filtered AS MATERIALIZED (
			SELECT t.id,t.number,t.active,t.created_at,s.id AS current_session_id,
			CASE WHEN s.id IS NULL THEN 'available' ELSE 'occupied' END AS status
			FROM restaurant_tables t LEFT JOIN dining_sessions s ON s.table_id=t.id AND s.status='open'
			WHERE ($1='all' OR ($1='true' AND t.active) OR ($1='false' AND NOT t.active))
			AND ($2='' OR ($2='available' AND s.id IS NULL) OR ($2='occupied' AND s.id IS NOT NULL))
		), page AS (
			SELECT * FROM filtered ORDER BY lower(number) COLLATE "C",id LIMIT $3 OFFSET $4
		) SELECT totals.total,p.id,p.number,p.active,p.created_at,p.current_session_id,p.status
		FROM (SELECT count(*) AS total FROM filtered) totals LEFT JOIN page p ON true
		ORDER BY lower(p.number) COLLATE "C",p.id`, filter.Active, filter.Status, filter.Limit, filter.Offset)
		if err != nil {
			return databaseError(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id, number, current, status *string
			var active *bool
			var created *time.Time
			if err := rows.Scan(&page.Total, &id, &number, &active, &created, &current, &status); err != nil {
				return domain.ErrUnavailable
			}
			if id != nil {
				page.Items = append(page.Items, domain.Table{
					ID: *id, Number: *number, Active: *active, CreatedAt: *created,
					CurrentSessionID: current, Status: *status,
				})
			}
		}
		if rows.Err() != nil {
			return domain.ErrUnavailable
		}
		return nil
	})
	return page, err
}

const sessionSelect = `SELECT d.id,d.status,d.opened_by,d.opened_at,d.closed_at,
	t.id,t.number,t.active,t.created_at,live.id
	FROM dining_sessions d JOIN restaurant_tables t ON t.id=d.table_id
	LEFT JOIN dining_sessions live ON live.table_id=t.id AND live.status='open' WHERE d.id=$1`

func readSession(row pgx.Row) (domain.Session, error) {
	var session domain.Session
	table := &session.Table
	if err := row.Scan(&session.ID, &session.Status, &session.OpenedBy, &session.OpenedAt, &session.ClosedAt,
		&table.ID, &table.Number, &table.Active, &table.CreatedAt, &table.CurrentSessionID); err != nil {
		return session, databaseError(err)
	}
	table.Status = availability(table.CurrentSessionID)
	return session, nil
}

func (s *Store) OpenSession(ctx context.Context, actor auth.Actor, tableID string, now time.Time) (domain.Session, error) {
	var session domain.Session
	// Shared actor locks permit concurrent attempts by the same staff member;
	// the table row and partial unique index, not a user mutex, arbitrate them.
	err := s.transaction(ctx, actor, now, false, false, func(tx pgx.Tx) error {
		if err := lockTable(ctx, tx, tableID); err != nil {
			return err
		}
		table, err := readTable(tx.QueryRow(ctx, tableSelect, tableID))
		if err != nil {
			return err
		}
		if !table.Active || table.CurrentSessionID != nil {
			return domain.ErrConflict
		}
		id := uuid.NewString()
		if _, err := tx.Exec(ctx, `INSERT INTO dining_sessions (id,table_id,opened_by,opened_at)
			VALUES ($1,$2,$3,$4)`, id, tableID, actor.UserID, now); err != nil {
			return databaseError(err)
		}
		session, err = readSession(tx.QueryRow(ctx, sessionSelect, id))
		if err != nil {
			return err
		}
		if err := loadOrder(ctx, tx, &session, false); err != nil {
			return err
		}
		return audit(ctx, tx, actor.UserID, "dining.session_opened", "dining_session", id, now)
	})
	return session, err
}

func (s *Store) GetSession(ctx context.Context, actor auth.Actor, id string, now time.Time) (domain.Session, error) {
	var session domain.Session
	err := s.transaction(ctx, actor, now, false, false, func(tx pgx.Tx) error {
		var err error
		session, err = lockDiningSession(ctx, tx, id, false)
		if err != nil {
			return err
		}
		return loadOrder(ctx, tx, &session, false)
	})
	return session, err
}
