// Package migration owns explicit, transactional database schema changes.
// Neither the HTTP process nor its readiness probe applies migrations.
package migration

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"restaurant-management-app/migrations"
)

var ErrMigrationFailed = errors.New("migration failed; check database connectivity, permissions and reviewed SQL migrations")

type Runner struct {
	provider *goose.Provider
}

type Status struct {
	Version int64  `json:"version"`
	Name    string `json:"name"`
	State   string `json:"state"`
}

func New(databaseURL string) (*Runner, error) {
	return newRunner(databaseURL, migrations.Files)
}

func newRunner(databaseURL string, files fs.FS) (*Runner, error) {
	if databaseURL == "" {
		return nil, errors.New("DATABASE_URL is required")
	}
	cfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("invalid DATABASE_URL")
	}
	cfg.ConnectTimeout = 2 * time.Second
	db := stdlib.OpenDB(*cfg)
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(2)
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockTimeout(1, 30))
	if err != nil {
		_ = db.Close()
		return nil, ErrMigrationFailed
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, files,
		goose.WithSessionLocker(locker),
		goose.WithDisableGlobalRegistry(true),
		// Goose errors can contain SQL values. Only expose sanitized errors and
		// explicit migration statuses through our CLI, never raw library logs.
		goose.WithSlog(slog.New(slog.NewTextHandler(io.Discard, nil))),
	)
	if err != nil {
		_ = db.Close()
		return nil, ErrMigrationFailed
	}
	return &Runner{provider: provider}, nil
}

func (r *Runner) Close() error { return r.provider.Close() }

func (r *Runner) Up(ctx context.Context) error {
	if _, err := r.provider.Up(ctx); err != nil {
		return ErrMigrationFailed
	}
	return nil
}

// Down rolls back exactly one migration. The CLI requires explicit confirmation
// because the reviewed Down statements may permanently remove business data.
func (r *Runner) Down(ctx context.Context) error {
	if _, err := r.provider.Down(ctx); err != nil {
		return ErrMigrationFailed
	}
	return nil
}

func (r *Runner) Status(ctx context.Context) ([]Status, error) {
	rows, err := r.provider.Status(ctx)
	if err != nil {
		return nil, ErrMigrationFailed
	}
	result := make([]Status, 0, len(rows))
	for _, row := range rows {
		result = append(result, Status{
			Version: row.Source.Version,
			Name:    filepath.Base(row.Source.Path),
			State:   string(row.State),
		})
	}
	return result, nil
}
