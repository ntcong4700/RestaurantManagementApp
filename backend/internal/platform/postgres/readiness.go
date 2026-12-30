package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"restaurant-management-app/migrations"
)

var ErrSchemaNotReady = errors.New("database schema is not ready")

// CheckReady verifies connectivity and the complete expected migration history.
// It is read-only: probing a fresh database must never create any schema.
func CheckReady(ctx context.Context, pool *pgxpool.Pool) error {
	rows, err := pool.Query(ctx, `SELECT version_id FROM goose_db_version
		WHERE is_applied AND version_id > 0 ORDER BY version_id`)
	if err != nil {
		return ErrSchemaNotReady
	}
	defer rows.Close()
	expected := migrations.Versions()
	index := 0
	for rows.Next() {
		var version int64
		if err := rows.Scan(&version); err != nil || index >= len(expected) || version != expected[index] {
			return ErrSchemaNotReady
		}
		index++
	}
	if rows.Err() != nil || index != len(expected) {
		return ErrSchemaNotReady
	}
	return nil
}
