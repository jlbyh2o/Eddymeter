package postgres

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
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

func TestPending(t *testing.T) {
	ctx := context.Background()
	pool, err := Open(ctx, testURL(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer pool.Close()

	if _, err := Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	pending, err := Pending(ctx, pool)
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if len(pending) != 0 {
		t.Errorf("Pending after Migrate = %v, want none", pending)
	}
}

// TestPendingEmptySchema checks a database that was never migrated, using a
// schema of its own so the shared test database is left alone.
func TestPendingEmptySchema(t *testing.T) {
	ctx := context.Background()
	url := testURL(t)
	setup, err := Open(ctx, url)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer setup.Close()
	schema := "pending_test_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if _, err := setup.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	defer func() { _, _ = setup.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") }()

	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	pool, err := Open(ctx, url+sep+"search_path="+schema)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer pool.Close()

	pending, err := Pending(ctx, pool)
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if len(pending) == 0 || pending[0] != 1 {
		t.Errorf("Pending on an empty schema = %v, want every migration", pending)
	}
	var exists bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", versionTable).Scan(&exists); err != nil {
		t.Fatalf("query: %v", err)
	}
	if exists {
		t.Error("Pending created the version table")
	}
}
