// Package postgres connects to PostgreSQL, which stores Flowalyzer's
// application data: users, settings, devices, and labels.
package postgres

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Open connects to PostgreSQL and verifies the connection.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse PostgreSQL URL: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	return pool, nil
}

// Migrate applies any pending schema migrations and returns the versions it
// applied.
func Migrate(ctx context.Context, pool *pgxpool.Pool) ([]int64, error) {
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()

	provider, err := newProvider(db)
	if err != nil {
		return nil, err
	}
	results, err := provider.Up(ctx)
	if err != nil {
		return nil, fmt.Errorf("migrate PostgreSQL: %w", err)
	}
	applied := make([]int64, 0, len(results))
	for _, r := range results {
		applied = append(applied, r.Source.Version)
	}
	return applied, nil
}

// Pending returns the versions of the schema migrations this build includes
// that have not been applied, in order. Unlike Migrate, it never changes
// the database, so tools that must not migrate can check that the schema is
// up to date first.
func Pending(ctx context.Context, pool *pgxpool.Pool) ([]int64, error) {
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()

	provider, err := newProvider(db)
	if err != nil {
		return nil, err
	}
	applied := map[int64]bool{}
	var exists bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", versionTable).Scan(&exists); err != nil {
		return nil, fmt.Errorf("read the PostgreSQL schema version: %w", err)
	}
	if exists {
		// A version's newest row says whether it is applied: older goose
		// releases recorded a rollback as a new row with is_applied false.
		rows, err := pool.Query(ctx, "SELECT version_id FROM (SELECT DISTINCT ON (version_id) version_id, is_applied FROM "+
			versionTable+" ORDER BY version_id, id DESC) AS latest WHERE is_applied")
		if err != nil {
			return nil, fmt.Errorf("read the PostgreSQL schema version: %w", err)
		}
		versions, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return nil, fmt.Errorf("read the PostgreSQL schema version: %w", err)
		}
		for _, v := range versions {
			applied[v] = true
		}
	}
	var pending []int64
	for _, src := range provider.ListSources() {
		if !applied[src.Version] {
			pending = append(pending, src.Version)
		}
	}
	return pending, nil
}

// versionTable is the table goose records applied migrations in.
const versionTable = goose.DefaultTablename

func newProvider(db *sql.DB) (*goose.Provider, error) {
	fsys, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return nil, err
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, fsys)
	if err != nil {
		return nil, fmt.Errorf("prepare PostgreSQL migrations: %w", err)
	}
	return provider, nil
}

// DatabaseSize returns the disk space used by the connection's database, in
// bytes.
func DatabaseSize(ctx context.Context, pool *pgxpool.Pool) (uint64, error) {
	var n int64
	if err := pool.QueryRow(ctx, "SELECT pg_database_size(current_database())").Scan(&n); err != nil {
		return 0, fmt.Errorf("read PostgreSQL database size: %w", err)
	}
	return uint64(max(n, 0)), nil
}
