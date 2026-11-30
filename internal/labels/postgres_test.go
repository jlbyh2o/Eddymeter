package labels_test

import (
	"context"
	"os"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/labels"
	"github.com/jlbyh2o/Flowalyzer/internal/store/postgres"
)

// postgresStore returns a store on a migrated test database with no
// labels. It needs a running PostgreSQL server: start the development
// databases with `mise run db:up`; the mise environment sets the URL.
func postgresStore(t *testing.T) *labels.PostgresStore {
	t.Helper()
	url := os.Getenv("FLOWALYZER_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("FLOWALYZER_TEST_POSTGRES_URL is not set")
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
	if _, err := pool.Exec(ctx, "TRUNCATE subnet_labels CASCADE"); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return labels.NewPostgresStore(pool)
}

func TestPostgresStore(t *testing.T) {
	exerciseService(t, postgresStore(t))
}

func TestPostgresStoreConstraints(t *testing.T) {
	exerciseConstraints(t, postgresStore(t))
}
