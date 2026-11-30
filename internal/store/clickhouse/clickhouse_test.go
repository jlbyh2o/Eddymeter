package clickhouse

import (
	"context"
	"os"
	"testing"
)

// These tests need a running ClickHouse server. Start the development
// databases with `mise run db:up`; the mise environment sets the URL.
func testURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("FLOWALYZER_TEST_CLICKHOUSE_URL")
	if url == "" {
		t.Skip("FLOWALYZER_TEST_CLICKHOUSE_URL is not set")
	}
	return url
}

func TestMigrateIsIdempotent(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, testURL(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := Migrate(ctx, db); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	applied, err := Migrate(ctx, db)
	if err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if len(applied) != 0 {
		t.Errorf("second Migrate applied %v, want nothing", applied)
	}
}
