package postgres

import (
	"context"
	"testing"
)

func TestLoadSetting(t *testing.T) {
	ctx := context.Background()
	pool, err := Open(ctx, testURL(t))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer pool.Close()
	if _, err := Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	const key = "test_load_setting"
	if _, err := pool.Exec(ctx, "DELETE FROM settings WHERE key = $1", key); err != nil {
		t.Fatalf("delete: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM settings WHERE key = $1", key) })

	days := 30
	found, err := LoadSetting(ctx, pool, key, &days)
	if err != nil || found || days != 30 {
		t.Fatalf("missing setting: found=%v days=%d err=%v, want not found and days unchanged", found, days, err)
	}

	if _, err := pool.Exec(ctx, "INSERT INTO settings (key, value) VALUES ($1, '90')", key); err != nil {
		t.Fatalf("insert: %v", err)
	}
	found, err = LoadSetting(ctx, pool, key, &days)
	if err != nil || !found || days != 90 {
		t.Fatalf("saved setting: found=%v days=%d err=%v, want 90", found, days, err)
	}

	if _, err := pool.Exec(ctx, `UPDATE settings SET value = '"ninety"' WHERE key = $1`, key); err != nil {
		t.Fatalf("update: %v", err)
	}
	if _, err := LoadSetting(ctx, pool, key, &days); err == nil {
		t.Error("LoadSetting decoded a string into an int without error")
	}
}
