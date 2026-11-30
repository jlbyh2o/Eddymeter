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

func TestCredentials(t *testing.T) {
	tests := []struct{ url, user, password string }{
		{"clickhouse://flows:s3cret@127.0.0.1:9000/flowalyzer", "flows", "s3cret"},
		{"clickhouse://127.0.0.1:9000/flowalyzer", "default", ""},
	}
	for _, tc := range tests {
		user, password, err := Credentials(tc.url)
		if err != nil || user != tc.user || password != tc.password {
			t.Errorf("Credentials(%s) = %q, %q, %v; want %q, %q", tc.url, user, password, err, tc.user, tc.password)
		}
	}
	if _, _, err := Credentials("://bad"); err == nil {
		t.Error("Credentials accepted a bad URL")
	}
}
