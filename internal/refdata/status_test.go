package refdata

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/store/postgres"
)

// TestPostgresStore needs a running PostgreSQL server. Start the development
// databases with `mise run db:up`; the mise environment sets the URL.
func TestPostgresStore(t *testing.T) {
	url := os.Getenv("FLOWALYZER_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("FLOWALYZER_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	pool, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer pool.Close()
	if _, err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM reference_data"); err != nil {
		t.Fatal(err)
	}

	store := NewPostgresStore(pool)
	checked := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	want := Status{
		Name: DatasetASN, Source: "DB-IP Lite", Version: "2026-11", State: StateOK,
		UpdatedAt: checked.Add(-time.Hour), CheckedAt: checked,
	}
	if err := store.SaveStatus(ctx, want); err != nil {
		t.Fatalf("SaveStatus: %v", err)
	}
	// A second save replaces the first; zero times are stored as NULL.
	offline := Status{Name: DatasetCountry, Source: "DB-IP Lite", State: StateOffline, Message: "no route to host", CheckedAt: checked}
	for range 2 {
		if err := store.SaveStatus(ctx, offline); err != nil {
			t.Fatalf("SaveStatus: %v", err)
		}
	}
	if err := store.SaveStatus(ctx, Status{}); err == nil {
		t.Error("SaveStatus accepted an empty name")
	}

	got, err := store.LoadStatus(ctx)
	if err != nil {
		t.Fatalf("LoadStatus: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("LoadStatus returned %d rows: %+v", len(got), got)
	}
	if got[0] != want {
		t.Errorf("row 0 = %+v, want %+v", got[0], want)
	}
	if got[1] != offline {
		t.Errorf("row 1 = %+v, want %+v", got[1], offline)
	}

	// A Manager restores the stored state.
	m := New(Options{DataDir: t.TempDir(), Store: store})
	m.Load(ctx)
	st := statusOf(t, m, DatasetCountry)
	if st.State != StateOffline || st.Message != "no route to host" || !st.CheckedAt.Equal(checked) || st.Loaded {
		t.Errorf("restored status = %+v", st)
	}
}
