// Package clickhouse connects to ClickHouse, which stores flow records.
package clickhouse

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/pressly/goose/v3"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Open connects to ClickHouse and verifies the connection.
func Open(ctx context.Context, url string) (*sql.DB, error) {
	opts, err := clickhouse.ParseDSN(url)
	if err != nil {
		return nil, fmt.Errorf("parse ClickHouse URL: %w", err)
	}
	db := clickhouse.OpenDB(opts)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect to ClickHouse: %w", err)
	}
	return db, nil
}

// Migrate applies any pending schema migrations and returns the versions it
// applied.
func Migrate(ctx context.Context, db *sql.DB) ([]int64, error) {
	fsys, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return nil, err
	}
	provider, err := goose.NewProvider(goose.DialectClickHouse, db, fsys)
	if err != nil {
		return nil, fmt.Errorf("prepare ClickHouse migrations: %w", err)
	}
	results, err := provider.Up(ctx)
	if err != nil {
		return nil, fmt.Errorf("migrate ClickHouse: %w", err)
	}
	applied := make([]int64, 0, len(results))
	for _, r := range results {
		applied = append(applied, r.Source.Version)
	}
	return applied, nil
}

// Credentials returns the user name and password a ClickHouse URL connects
// with. Like the driver, it uses the "default" user when the URL names none.
func Credentials(url string) (username, password string, err error) {
	opts, err := clickhouse.ParseDSN(url)
	if err != nil {
		return "", "", fmt.Errorf("parse ClickHouse URL: %w", err)
	}
	username = opts.Auth.Username
	if username == "" {
		username = "default"
	}
	return username, opts.Auth.Password, nil
}
