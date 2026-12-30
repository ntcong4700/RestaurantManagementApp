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
	"restaurant-management-app/internal/users/application"
	"restaurant-management-app/internal/users/domain"
)

type StaffStore struct{ pool *pgxpool.Pool }

var _ application.StaffStore = (*StaffStore)(nil)

func NewStaffStore(pool *pgxpool.Pool) *StaffStore { return &StaffStore{pool: pool} }

const staffColumns = "id,username,role,status,must_change_password,created_at,disabled_at"

func scanStaff(row pgx.Row) (domain.Staff, error) {
	var user domain.Staff
	if err := row.Scan(&user.ID, &user.Username, &user.Role, &user.Status,
		&user.MustChangePassword, &user.CreatedAt, &user.DisabledAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return user, domain.ErrStaffNotFound
		}
		return user, domain.ErrStaffUnavailable
	}
	return user, nil
}

func (s *StaffStore) transaction(ctx context.Context, actor domain.Actor, now time.Time, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.ErrStaffUnavailable
	}
	defer func() {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rollbackCtx)
	}()
	if err := authorizeRoot(ctx, tx, actor, now); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ErrStaffUnavailable
	}
	return nil
}

// Lock order: root user -> root session -> target staff -> target sessions.
// Auth mutations on staff only lock that staff user/session, never the root.
func authorizeRoot(ctx context.Context, tx pgx.Tx, actor domain.Actor, now time.Time) error {
	if !domain.ValidUserID(actor.UserID) || !domain.ValidUserID(actor.SessionID) || len(actor.AccessHash) != 32 {
		return auth.ErrUnauthorized
	}
	var role, status string
	var mustChange bool
	if err := tx.QueryRow(ctx, "SELECT role,status,must_change_password FROM users WHERE id=$1 FOR UPDATE", actor.UserID).
		Scan(&role, &status, &mustChange); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.ErrUnauthorized
		}
		return domain.ErrStaffUnavailable
	}
	if status != "active" {
		return auth.ErrUnauthorized
	}
	if role != "root" {
		return domain.ErrForbidden
	}
	if mustChange {
		return domain.ErrPasswordChangeRequired
	}
	var id string
	if err := tx.QueryRow(ctx, `SELECT id FROM auth_sessions WHERE id=$1 AND user_id=$2
		AND access_token_hash=$3 AND revoked_at IS NULL AND access_expires_at>$4
		AND expires_at>$4 FOR UPDATE`, actor.SessionID, actor.UserID, actor.AccessHash, now).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.ErrUnauthorized
		}
		return domain.ErrStaffUnavailable
	}
	return nil
}

func staffAudit(ctx context.Context, tx pgx.Tx, actorID, action, targetID string, now time.Time) error {
	if _, err := tx.Exec(ctx, `INSERT INTO audit_logs (id,actor_id,action,entity_type,entity_id,created_at)
		VALUES ($1,$2,$3,'user',$4,$5)`, uuid.NewString(), actorID, action, targetID, now); err != nil {
		return domain.ErrStaffUnavailable
	}
	return nil
}

func (s *StaffStore) CreateStaff(ctx context.Context, actor domain.Actor, username, hash string, now time.Time) (domain.Staff, error) {
	var user domain.Staff
	err := s.transaction(ctx, actor, now, func(tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `INSERT INTO users (id,username,password_hash,role,status,must_change_password,created_at)
			VALUES ($1,$2,$3,'staff','active',true,$4) RETURNING `+staffColumns, uuid.NewString(), username, hash, now)
		// Inspect the raw insert error only here to map the unique username.
		if err := row.Scan(&user.ID, &user.Username, &user.Role, &user.Status,
			&user.MustChangePassword, &user.CreatedAt, &user.DisabledAt); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "users_username_unique" {
				return domain.ErrUsernameTaken
			}
			return domain.ErrStaffUnavailable
		}
		return staffAudit(ctx, tx, actor.UserID, "users.staff_created", user.ID, now)
	})
	return user, err
}

func (s *StaffStore) ListStaff(ctx context.Context, actor domain.Actor, filter domain.StaffFilter, now time.Time) (domain.StaffPage, error) {
	page := domain.StaffPage{Items: []domain.Staff{}, Limit: filter.Limit, Offset: filter.Offset}
	err := s.transaction(ctx, actor, now, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM users WHERE role='staff' AND ($1='' OR status=$1)", filter.Status).Scan(&page.Total); err != nil {
			return domain.ErrStaffUnavailable
		}
		rows, err := tx.Query(ctx, `SELECT `+staffColumns+` FROM users
			WHERE role='staff' AND ($1='' OR status=$1) ORDER BY created_at,id LIMIT $2 OFFSET $3`,
			filter.Status, filter.Limit, filter.Offset)
		if err != nil {
			return domain.ErrStaffUnavailable
		}
		defer rows.Close()
		for rows.Next() {
			user, err := scanStaff(rows)
			if err != nil {
				return err
			}
			page.Items = append(page.Items, user)
		}
		if rows.Err() != nil {
			return domain.ErrStaffUnavailable
		}
		return nil
	})
	return page, err
}

func targetStaff(ctx context.Context, tx pgx.Tx, id string) (domain.Staff, error) {
	user, err := scanStaff(tx.QueryRow(ctx, "SELECT "+staffColumns+" FROM users WHERE id=$1 FOR UPDATE", id))
	if err != nil {
		return user, err
	}
	if user.Role != "staff" {
		return domain.Staff{}, domain.ErrForbidden
	}
	return user, nil
}

func revokeStaffSessions(ctx context.Context, tx pgx.Tx, id string, now time.Time) error {
	if _, err := tx.Exec(ctx, `UPDATE auth_sessions SET revoked_at=greatest($1,created_at)
		WHERE user_id=$2 AND revoked_at IS NULL`, now, id); err != nil {
		return domain.ErrStaffUnavailable
	}
	return nil
}

func (s *StaffStore) SetStaffStatus(ctx context.Context, actor domain.Actor, id, status string, now time.Time) (domain.Staff, error) {
	var user domain.Staff
	err := s.transaction(ctx, actor, now, func(tx pgx.Tx) error {
		current, err := targetStaff(ctx, tx, id)
		if err != nil {
			return err
		}
		if current.Status == status {
			user = current
			return nil
		}
		user, err = scanStaff(tx.QueryRow(ctx, `UPDATE users SET status=$1,
			disabled_at=CASE WHEN $1='disabled' THEN greatest($2,created_at) ELSE NULL END
			WHERE id=$3 RETURNING `+staffColumns, status, now, id))
		if err != nil {
			return err
		}
		action := "users.staff_enabled"
		if status == "disabled" {
			action = "users.staff_disabled"
			if err := revokeStaffSessions(ctx, tx, id, now); err != nil {
				return err
			}
		}
		return staffAudit(ctx, tx, actor.UserID, action, id, now)
	})
	return user, err
}

func (s *StaffStore) ResetStaffPassword(ctx context.Context, actor domain.Actor, id, hash string, now time.Time) error {
	return s.transaction(ctx, actor, now, func(tx pgx.Tx) error {
		if _, err := targetStaff(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE users SET password_hash=$1,must_change_password=true WHERE id=$2", hash, id); err != nil {
			return domain.ErrStaffUnavailable
		}
		if err := revokeStaffSessions(ctx, tx, id, now); err != nil {
			return err
		}
		return staffAudit(ctx, tx, actor.UserID, "users.staff_password_reset", id, now)
	})
}
