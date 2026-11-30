package settings_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/settings"
	"github.com/jlbyh2o/Flowalyzer/internal/store/postgres"
)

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
	t.Cleanup(pool.Close)
	if _, err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// Use keys of its own, so the test doesn't disturb real settings in a
	// shared database.
	keys := []string{"test_settings_a", "test_settings_b"}
	cleanup := func() { _, _ = pool.Exec(context.Background(), "DELETE FROM settings WHERE key = ANY($1)", keys) }
	cleanup()
	t.Cleanup(cleanup)

	store := settings.NewPostgresStore(pool)
	got, err := store.Load(ctx, keys)
	if err != nil || len(got) != 0 {
		t.Fatalf("Load before saving = %v, %v; want nothing", got, err)
	}

	if err := store.Save(ctx, map[string]json.RawMessage{"test_settings_a": json.RawMessage(`[":2055"]`)}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := store.Save(ctx, map[string]json.RawMessage{
		"test_settings_a": json.RawMessage(`[":9995"]`),
		"test_settings_b": json.RawMessage(`7`),
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err = store.Load(ctx, keys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if string(got["test_settings_a"]) != `[":9995"]` || string(got["test_settings_b"]) != `7` || len(got) != 2 {
		t.Errorf("Load = %s", got)
	}

	// A value that isn't JSON is rejected, and nothing in that save is
	// stored.
	err = store.Save(ctx, map[string]json.RawMessage{
		"test_settings_a": json.RawMessage(`[":1"]`),
		"test_settings_b": json.RawMessage(`not json`),
	})
	if err == nil {
		t.Fatal("Save stored invalid JSON")
	}
	got, _ = store.Load(ctx, keys)
	if string(got["test_settings_a"]) != `[":9995"]` {
		t.Errorf("a failed save changed a value: %s", got["test_settings_a"])
	}

	// The service reads back what it saved.
	svc := settings.New(settings.Options{Store: store})
	if err := svc.Load(ctx); err != nil {
		t.Fatalf("service Load: %v", err)
	}
}
