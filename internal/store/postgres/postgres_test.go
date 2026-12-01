package postgres

import (
	"context"
	"os"
	"testing"
)

// These tests need a running PostgreSQL server. Start the development
// databases with `mise run db:up`; the mise environment sets the URL.
func testURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("FLOWALYZER_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("FLOWALYZER_TEST_POSTGRES_URL is not set")
	}
	return url
}

func TestMigrateIsIdempotent(t *testing.T) {
	ctx := context.Background()
	pool, err := Open(ctx, testURL(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer pool.Close()

	if _, err := Migrate(ctx, pool); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	applied, err := Migrate(ctx, pool)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if len(applied) != 0 {
		t.Errorf("second Migrate applied %v, want nothing", applied)
	}

	var exists bool
	err = pool.QueryRow(ctx, "SELECT to_regclass('public.settings') IS NOT NULL").Scan(&exists)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if !exists {
		t.Error("settings table does not exist after migrating")
	}
}

func TestDatabaseSize(t *testing.T) {
	ctx := context.Background()
	pool, err := Open(ctx, testURL(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer pool.Close()
	n, err := DatabaseSize(ctx, pool)
	if err != nil {
		t.Fatalf("DatabaseSize: %v", err)
	}
	// Even an empty database has its system catalogs.
	if n < 1<<20 {
		t.Errorf("DatabaseSize = %d, want at least 1 MiB", n)
	}
}
