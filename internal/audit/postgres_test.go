package audit_test

import (
	"context"
	"os"
	"testing"

	"github.com/jlbyh2o/Eddymeter/internal/audit"
	"github.com/jlbyh2o/Eddymeter/internal/store/postgres"
)

// TestPostgresStore needs a running PostgreSQL server: start the
// development databases with `mise run db:up`; the mise environment sets
// the URL. Each test uses its own actor names and removes its entries, so
// the database may hold other entries.
func TestPostgresStore(t *testing.T) {
	url := os.Getenv("EDDYMETER_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("EDDYMETER_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	pool, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	exerciseStore(t, func(t *testing.T) audit.Store {
		t.Helper()
		prefix := uniqueActor(t)
		t.Cleanup(func() {
			_, _ = pool.Exec(context.Background(), "DELETE FROM audit_log WHERE actor_name LIKE $1", prefix+"%")
		})
		return audit.NewPostgresStore(pool)
	})
}
