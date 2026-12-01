package health

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/store/postgres"
)

func exerciseDismissals(t *testing.T, store DismissalStore, dev, other uint32, missing uint32) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	for _, p := range []netip.Prefix{lan2, lan1, lan2} {
		if err := store.DismissPrefix(ctx, dev, p, now); err != nil {
			t.Fatalf("DismissPrefix(%v): %v", p, err)
		}
	}
	if err := store.DismissPrefix(ctx, other, lan3, now); err != nil {
		t.Fatal(err)
	}
	got, err := store.DismissedPrefixes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got[dev], []netip.Prefix{lan1, lan2}) || !slices.Equal(got[other], []netip.Prefix{lan3}) {
		t.Errorf("DismissedPrefixes = %v", got)
	}
	for _, p := range []netip.Prefix{lan1, lan1, lan4} {
		if err := store.RestorePrefix(ctx, dev, p); err != nil {
			t.Fatalf("RestorePrefix(%v): %v", p, err)
		}
	}
	got, err = store.DismissedPrefixes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got[dev], []netip.Prefix{lan2}) || !slices.Equal(got[other], []netip.Prefix{lan3}) {
		t.Errorf("after restoring: %v", got)
	}
	if missing != 0 {
		if err := store.DismissPrefix(ctx, missing, lan1, now); !errors.Is(err, ErrNotFound) {
			t.Errorf("DismissPrefix for a missing device: %v, want ErrNotFound", err)
		}
	}
}

func TestMemoryDismissals(t *testing.T) {
	exerciseDismissals(t, &MemoryDismissals{}, 1, 2, 0)
}

func TestPostgresDismissals(t *testing.T) {
	url := os.Getenv("EDDYMETER_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("EDDYMETER_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	pool, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// Two devices of this test's own; deleting them deletes their
	// dismissals.
	var ids []uint32
	for _, addr := range []string{"192.0.2.241", "192.0.2.242"} {
		if _, err := pool.Exec(ctx, "DELETE FROM devices WHERE address = $1", addr); err != nil {
			t.Fatal(err)
		}
		var id int32
		err := pool.QueryRow(ctx,
			"INSERT INTO devices (address, first_seen, last_seen, created_at, updated_at) VALUES ($1, now(), now(), now(), now()) RETURNING id",
			addr).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, uint32(id))
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM devices WHERE id = ANY($1)", []int64{int64(ids[0]), int64(ids[1])})
	})
	var missing int32
	if err := pool.QueryRow(ctx, "SELECT coalesce(max(id), 0) + 1000 FROM devices").Scan(&missing); err != nil {
		t.Fatal(err)
	}
	store := NewPostgresDismissals(pool)
	exerciseDismissals(t, store, ids[0], ids[1], uint32(missing))

	if _, err := pool.Exec(ctx, "DELETE FROM devices WHERE id = $1", int64(ids[0])); err != nil {
		t.Fatal(err)
	}
	got, err := store.DismissedPrefixes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got[ids[0]]; ok {
		t.Errorf("a deleted device's dismissals remain: %v", got[ids[0]])
	}
}
