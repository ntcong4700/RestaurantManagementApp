package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"restaurant-management-app/internal/auth/application"
	"restaurant-management-app/internal/auth/domain"
)

type Store struct{ pool *pgxpool.Pool }

var _ application.Store = (*Store)(nil)

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

const userColumns = "id,username,role,must_change_password,password_hash,status"

func readCredentials(row pgx.Row) (domain.Credentials, error) {
	var c domain.Credentials
	if err := row.Scan(&c.User.ID, &c.User.Username, &c.User.Role, &c.User.MustChangePassword, &c.PasswordHash, &c.Status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return c, domain.ErrNotFound
		}
		return c, domain.ErrUnavailable
	}
	return c, nil
}

func (s *Store) FindByUsername(ctx context.Context, username string) (domain.Credentials, error) {
	return readCredentials(s.pool.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE lower(username)=lower($1)", username))
}

func (s *Store) FindByID(ctx context.Context, id string) (domain.Credentials, error) {
	return readCredentials(s.pool.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id=$1", id))
}

func (s *Store) transaction(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.ErrUnavailable
	}
	defer func() {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rollbackCtx)
	}()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ErrUnavailable
	}
	return nil
}

func audit(ctx context.Context, tx pgx.Tx, userID, action, entityType, entityID string, now time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO audit_logs (id,actor_id,action,entity_type,entity_id,created_at)
		VALUES ($1,$2,$3,$4,$5,$6)`, uuid.NewString(), userID, action, entityType, entityID, now)
	if err != nil {
		return domain.ErrUnavailable
	}
	return nil
}

func (s *Store) CreateSession(ctx context.Context, expected domain.Credentials, secrets domain.Secrets, now time.Time) (domain.Identity, error) {
	var user domain.Identity
	err := s.transaction(ctx, func(tx pgx.Tx) error {
		credential, err := readCredentials(tx.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id=$1 FOR UPDATE", expected.User.ID))
		if err != nil {
			return err
		}
		if credential.Status != "active" || credential.PasswordHash != expected.PasswordHash {
			return domain.ErrUnauthorized
		}
		id := uuid.NewString()
		if _, err := tx.Exec(ctx, `INSERT INTO auth_sessions
			(id,user_id,refresh_token_hash,access_token_hash,created_at,expires_at,access_expires_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, credential.User.ID, secrets.RefreshHash, secrets.AccessHash,
			now, secrets.RefreshExpiresAt, secrets.AccessExpiresAt); err != nil {
			return domain.ErrUnavailable
		}
		user = credential.User
		return audit(ctx, tx, user.ID, "auth.login", "auth_session", id, now)
	})
	return user, err
}

type lockedSession struct {
	id         string
	credential domain.Credentials
	expiresAt  time.Time
}

// All session mutations lock user first, then session. A preliminary token
// lookup is not trusted until both rows have been locked and revalidated.
func lockSession(ctx context.Context, tx pgx.Tx, digest []byte, kind string, now time.Time) (lockedSession, error) {
	var session lockedSession
	column := "access_token_hash"
	extra := " AND access_expires_at > $3"
	if kind == "r" {
		column, extra = "refresh_token_hash", ""
	}
	var userID string
	if err := tx.QueryRow(ctx, "SELECT id,user_id FROM auth_sessions WHERE "+column+"=$1", digest).Scan(&session.id, &userID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return session, domain.ErrUnauthorized
		}
		return session, domain.ErrUnavailable
	}
	credential, err := readCredentials(tx.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id=$1 FOR UPDATE", userID))
	if err != nil {
		return session, err
	}
	if credential.Status != "active" {
		return session, domain.ErrUnauthorized
	}
	if err := tx.QueryRow(ctx, `SELECT expires_at FROM auth_sessions WHERE id=$1 AND `+column+`=$2
		AND revoked_at IS NULL AND expires_at > $3`+extra+` FOR UPDATE`, session.id, digest, now).Scan(&session.expiresAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return session, domain.ErrUnauthorized
		}
		return session, domain.ErrUnavailable
	}
	session.credential = credential
	return session, nil
}

func (s *Store) RotateSession(ctx context.Context, digest []byte, secrets domain.Secrets, now time.Time) (domain.Identity, time.Time, time.Time, error) {
	var user domain.Identity
	var accessExpiry, refreshExpiry time.Time
	err := s.transaction(ctx, func(tx pgx.Tx) error {
		session, err := lockSession(ctx, tx, digest, "r", now)
		if err != nil {
			return err
		}
		accessExpiry, refreshExpiry = secrets.AccessExpiresAt, session.expiresAt
		if accessExpiry.After(refreshExpiry) {
			accessExpiry = refreshExpiry
		}
		if _, err := tx.Exec(ctx, `UPDATE auth_sessions SET refresh_token_hash=$1,
			access_token_hash=$2,access_expires_at=$3 WHERE id=$4`,
			secrets.RefreshHash, secrets.AccessHash, accessExpiry, session.id); err != nil {
			return domain.ErrUnavailable
		}
		user = session.credential.User
		return audit(ctx, tx, user.ID, "auth.refresh", "auth_session", session.id, now)
	})
	return user, accessExpiry, refreshExpiry, err
}

func (s *Store) Authenticate(ctx context.Context, digest []byte, now time.Time) (domain.Principal, error) {
	var p domain.Principal
	err := s.pool.QueryRow(ctx, `SELECT s.id,u.id,u.username,u.role,u.must_change_password
		FROM auth_sessions s JOIN users u ON u.id=s.user_id
		WHERE s.access_token_hash=$1 AND s.revoked_at IS NULL AND s.access_expires_at>$2
		AND s.expires_at>$2 AND u.status='active'`, digest, now).
		Scan(&p.SessionID, &p.User.ID, &p.User.Username, &p.User.Role, &p.User.MustChangePassword)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, domain.ErrUnauthorized
	}
	if err != nil {
		return p, domain.ErrUnavailable
	}
	return p, nil
}

func (s *Store) Logout(ctx context.Context, digest []byte, now time.Time) error {
	return s.transaction(ctx, func(tx pgx.Tx) error {
		session, err := lockSession(ctx, tx, digest, "a", now)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE auth_sessions SET revoked_at=greatest($1,created_at) WHERE id=$2", now, session.id); err != nil {
			return domain.ErrUnavailable
		}
		return audit(ctx, tx, session.credential.User.ID, "auth.logout", "auth_session", session.id, now)
	})
}

func (s *Store) ChangePassword(ctx context.Context, digest []byte, expectedHash, newHash string, now time.Time) error {
	return s.transaction(ctx, func(tx pgx.Tx) error {
		session, err := lockSession(ctx, tx, digest, "a", now)
		if err != nil {
			return err
		}
		if session.credential.PasswordHash != expectedHash {
			return domain.ErrUnauthorized
		}
		userID := session.credential.User.ID
		if _, err := tx.Exec(ctx, "UPDATE users SET password_hash=$1,must_change_password=false WHERE id=$2", newHash, userID); err != nil {
			return domain.ErrUnavailable
		}
		if _, err := tx.Exec(ctx, `UPDATE auth_sessions SET revoked_at=greatest($1,created_at)
			WHERE user_id=$2 AND revoked_at IS NULL`, now, userID); err != nil {
			return domain.ErrUnavailable
		}
		return audit(ctx, tx, userID, "auth.password_changed", "user", userID, now)
	})
}
