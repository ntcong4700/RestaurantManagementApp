package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	auth "restaurant-management-app/internal/auth/domain"
)

// AuthorizeActor locks user then session and revalidates a digest-only actor.
// Shared locks permit concurrent operations that do not change auth/user rows;
// exclusive locks serialize administrative work when required by the use case.
// Both modes protect against auth/password/status changes until tx completion.
func AuthorizeActor(ctx context.Context, tx pgx.Tx, actor auth.Actor, now time.Time, rootOnly, exclusive bool) error {
	if len(actor.UserID) != 36 || uuid.Validate(actor.UserID) != nil ||
		len(actor.SessionID) != 36 || uuid.Validate(actor.SessionID) != nil || len(actor.AccessHash) != 32 {
		return auth.ErrUnauthorized
	}
	lock := " FOR SHARE"
	if exclusive {
		lock = " FOR UPDATE"
	}
	var role, status string
	var mustChange bool
	if err := tx.QueryRow(ctx, "SELECT role,status,must_change_password FROM users WHERE id=$1"+lock, actor.UserID).
		Scan(&role, &status, &mustChange); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.ErrUnauthorized
		}
		return auth.ErrUnavailable
	}
	if status != "active" {
		return auth.ErrUnauthorized
	}
	if err := (auth.Identity{Role: role, MustChangePassword: mustChange}).RequireBusinessAccess(rootOnly); err != nil {
		return err
	}
	var id string
	if err := tx.QueryRow(ctx, `SELECT id FROM auth_sessions WHERE id=$1 AND user_id=$2
		AND access_token_hash=$3 AND revoked_at IS NULL AND access_expires_at>$4
		AND expires_at>$4`+lock, actor.SessionID, actor.UserID, actor.AccessHash, now).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.ErrUnauthorized
		}
		return auth.ErrUnavailable
	}
	return nil
}
