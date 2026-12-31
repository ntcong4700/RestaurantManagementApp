package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"restaurant-management-app/internal/users/application"
	"restaurant-management-app/internal/users/domain"
)

type RootStore struct{ pool *pgxpool.Pool }

var _ application.RootStore = (*RootStore)(nil)

func NewRootStore(pool *pgxpool.Pool) *RootStore { return &RootStore{pool: pool} }

func (s *RootStore) CreateRoot(ctx context.Context, username, passwordHash string) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", application.ErrBootstrapFailed
	}
	defer func() {
		rollbackCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rollbackCtx)
	}()
	// Serialize bootstrap attempts, including the existence check and audit.
	// The unique partial index remains the final database-level safeguard.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(431181650)"); err != nil {
		return "", application.ErrBootstrapFailed
	}
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM users WHERE role='root')").Scan(&exists); err != nil {
		return "", application.ErrBootstrapFailed
	}
	if exists {
		return "", domain.ErrRootAlreadyExists
	}
	id := uuid.NewString()
	if _, err := tx.Exec(ctx, `INSERT INTO users (id,username,password_hash,role,status,must_change_password)
		VALUES ($1,$2,$3,'root','active',false)`, id, username, passwordHash); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if pgErr.ConstraintName == "users_one_active_root" {
				return "", domain.ErrRootAlreadyExists
			}
			if pgErr.ConstraintName == "users_username_unique" {
				return "", domain.ErrUsernameTaken
			}
		}
		return "", application.ErrBootstrapFailed
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_logs (id,actor_id,action,entity_type,entity_id)
		VALUES ($1,$2,'root.bootstrap','user',$2)`, uuid.NewString(), id); err != nil {
		return "", application.ErrBootstrapFailed
	}
	if err := tx.Commit(ctx); err != nil {
		return "", application.ErrBootstrapFailed
	}
	return id, nil
}
