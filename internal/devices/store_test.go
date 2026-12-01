package devices_test

import (
	"context"
	"errors"
	"math"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/devices/devicestest"
	"github.com/jlbyh2o/Eddymeter/internal/store/postgres"
)

// The same behavior is checked against the in-memory store and, when
// EDDYMETER_TEST_POSTGRES_URL is set, against PostgreSQL.

func TestMemoryStore(t *testing.T) {
	testStore(t, func(*testing.T) devices.Store { return devicestest.NewStore() })
}

func openTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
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
	return pool
}

func truncate(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), "TRUNCATE devices RESTART IDENTITY CASCADE"); err != nil {
		t.Fatalf("truncate: %v", err)
	}
}

func TestPostgresStore(t *testing.T) {
	pool := openTestPool(t)
	testStore(t, func(t *testing.T) devices.Store {
		truncate(t, pool)
		return devices.NewPostgresStore(pool)
	})
}

func TestPostgresRecordDoesNotConsumeIDs(t *testing.T) {
	pool := openTestPool(t)
	truncate(t, pool)
	ctx := context.Background()
	store := devices.NewPostgresStore(pool)
	for range 5 {
		if _, err := store.Record(ctx, []devices.Sighting{sighting(exporterA, start)}, start); err != nil {
			t.Fatalf("Record: %v", err)
		}
	}
	if _, err := store.Record(ctx, []devices.Sighting{sighting(exporterB, start)}, start); err != nil {
		t.Fatalf("Record: %v", err)
	}
	list, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 2 || list[0].ID != 1 || list[1].ID != 2 {
		t.Errorf("devices %+v, want IDs 1 and 2", list)
	}
}

func TestPostgresRejectsOutOfRangeIDs(t *testing.T) {
	store := devices.NewPostgresStore(openTestPool(t))
	ctx := context.Background()
	const id = math.MaxInt32 + 1
	if _, err := store.Get(ctx, id); !errors.Is(err, devices.ErrNotFound) {
		t.Errorf("Get: %v, want ErrNotFound", err)
	}
	name := "x"
	if _, err := store.Update(ctx, id, devices.Update{Name: &name}, start); !errors.Is(err, devices.ErrNotFound) {
		t.Errorf("Update: %v, want ErrNotFound", err)
	}
	if err := store.Delete(ctx, id); !errors.Is(err, devices.ErrNotFound) {
		t.Errorf("Delete: %v, want ErrNotFound", err)
	}
}

func TestPostgresIDsFitClickHouse(t *testing.T) {
	pool := openTestPool(t)
	var maxValue int64
	err := pool.QueryRow(context.Background(),
		"SELECT seqmax FROM pg_sequence WHERE seqrelid = pg_get_serial_sequence('devices', 'id')::regclass").
		Scan(&maxValue)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if maxValue <= 0 || maxValue > math.MaxUint32 {
		t.Errorf("device IDs go up to %d, which doesn't fit a UInt32", maxValue)
	}
}

func sighting(addr netip.Addr, at time.Time) devices.Sighting {
	return devices.Sighting{Addr: addr, New: true, Protocol: "IPFIX", FirstSeen: at, LastSeen: at, PacketRate: 1.5, FlowRate: 20}
}

func testStore(t *testing.T, newStore func(*testing.T) devices.Store) {
	ctx := context.Background()
	now := start.Add(time.Minute)

	t.Run("record adds pending devices once", func(t *testing.T) {
		s := newStore(t)
		added, err := s.Record(ctx, []devices.Sighting{sighting(exporterA, start), sighting(exporterB, start)}, now)
		if err != nil || added != 2 {
			t.Fatalf("Record: %d, %v; want 2 added", added, err)
		}
		later := sighting(exporterA, start.Add(time.Hour))
		later.FirstSeen = start.Add(time.Hour)
		later.PacketRate = 3
		added, err = s.Record(ctx, []devices.Sighting{later}, now)
		if err != nil || added != 0 {
			t.Fatalf("second Record: %d, %v; want 0 added", added, err)
		}
		// An older sighting doesn't move LastSeen back.
		if _, err := s.Record(ctx, []devices.Sighting{{Addr: exporterA, LastSeen: start, FirstSeen: start}}, now); err != nil {
			t.Fatalf("third Record: %v", err)
		}

		list, err := s.List(ctx)
		if err != nil || len(list) != 2 {
			t.Fatalf("List: %+v, %v; want 2 devices", list, err)
		}
		a := list[0]
		if a.Addr != exporterA || a.Status != devices.StatusPending || a.Name != "" || a.Protocol != "IPFIX" {
			t.Errorf("device %+v, want a pending IPFIX device at %v", a, exporterA)
		}
		if !a.FirstSeen.Equal(start) || !a.LastSeen.Equal(start.Add(time.Hour)) || !a.CreatedAt.Equal(now) {
			t.Errorf("times first %v last %v created %v; want %v, %v, %v",
				a.FirstSeen, a.LastSeen, a.CreatedAt, start, start.Add(time.Hour), now)
		}
		if list[1].Addr != exporterB || list[1].ID <= a.ID {
			t.Errorf("second device %+v, want %v with a higher ID", list[1], exporterB)
		}
		got, err := s.Get(ctx, a.ID)
		if err != nil || got.Addr != exporterA {
			t.Errorf("Get: %+v, %v", got, err)
		}
	})

	t.Run("record adds only new sightings", func(t *testing.T) {
		s := newStore(t)
		other := sighting(exporterB, start)
		other.New = false
		added, err := s.Record(ctx, []devices.Sighting{other}, now)
		if err != nil || added != 0 {
			t.Fatalf("Record: %d, %v; want 0 added", added, err)
		}
		if list, _ := s.List(ctx); len(list) != 0 {
			t.Errorf("devices %+v, want none", list)
		}
	})

	t.Run("update", func(t *testing.T) {
		s := newStore(t)
		if _, err := s.Record(ctx, []devices.Sighting{sighting(exporterA, start), sighting(exporterB, start)}, now); err != nil {
			t.Fatalf("Record: %v", err)
		}
		list, _ := s.List(ctx)
		a, b := list[0], list[1]

		name, approved := "Core", devices.StatusApproved
		later := now.Add(time.Hour)
		d, err := s.Update(ctx, a.ID, devices.Update{Name: &name, Status: &approved}, later)
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		if d.Name != "Core" || d.Status != devices.StatusApproved || !d.UpdatedAt.Equal(later) || !d.CreatedAt.Equal(now) {
			t.Errorf("updated %+v", d)
		}

		vendor := devices.VendorMikroTik
		d, err = s.Update(ctx, a.ID, devices.Update{VendorHint: &vendor}, later)
		if err != nil {
			t.Fatalf("Update vendor hint: %v", err)
		}
		if d.VendorHint != devices.VendorMikroTik || d.Name != "Core" || d.Status != devices.StatusApproved {
			t.Errorf("after setting the vendor hint: %+v", d)
		}
		if got, _ := s.Get(ctx, a.ID); got.VendorHint != devices.VendorMikroTik {
			t.Errorf("stored vendor hint = %q", got.VendorHint)
		}
		if d, _ = s.Update(ctx, a.ID, devices.Update{Name: &name}, later); d.VendorHint != devices.VendorMikroTik {
			t.Errorf("renaming cleared the vendor hint: %+v", d)
		}

		if a.DirectionFrom != devices.DirectionFromInterfaces {
			t.Errorf("new device's direction setting = %q, want interfaces", a.DirectionFrom)
		}
		addresses := devices.DirectionFromAddresses
		if d, err = s.Update(ctx, a.ID, devices.Update{DirectionFrom: &addresses}, later); err != nil || d.DirectionFrom != addresses {
			t.Errorf("Update direction setting: %+v, %v", d, err)
		}
		if d, _ = s.Update(ctx, a.ID, devices.Update{Name: &name}, later); d.DirectionFrom != addresses || d.VendorHint != devices.VendorMikroTik {
			t.Errorf("renaming changed the direction setting: %+v", d)
		}
		if got, _ := s.Get(ctx, a.ID); got.DirectionFrom != addresses {
			t.Errorf("stored direction setting = %q", got.DirectionFrom)
		}

		dup := "core"
		if _, err := s.Update(ctx, b.ID, devices.Update{Name: &dup}, later); !errors.Is(err, devices.ErrNameTaken) {
			t.Errorf("duplicate name: %v, want ErrNameTaken", err)
		}
		ignored := devices.StatusIgnored
		if _, err := s.Update(ctx, a.ID, devices.Update{Status: &approved, IfStatus: &ignored}, later); !errors.Is(err, devices.ErrWrongStatus) {
			t.Errorf("IfStatus mismatch: %v, want ErrWrongStatus", err)
		}
		if _, err := s.Update(ctx, 999, devices.Update{Status: &ignored, IfStatus: &ignored}, later); !errors.Is(err, devices.ErrNotFound) {
			t.Errorf("missing device with IfStatus: %v, want ErrNotFound", err)
		}
		if _, err := s.Update(ctx, 999, devices.Update{Name: &name}, later); !errors.Is(err, devices.ErrNotFound) {
			t.Errorf("missing device: %v, want ErrNotFound", err)
		}
	})

	t.Run("delete", func(t *testing.T) {
		s := newStore(t)
		if _, err := s.Record(ctx, []devices.Sighting{sighting(exporterA, start)}, now); err != nil {
			t.Fatalf("Record: %v", err)
		}
		list, _ := s.List(ctx)
		if err := s.Delete(ctx, list[0].ID); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if err := s.Delete(ctx, list[0].ID); !errors.Is(err, devices.ErrNotFound) {
			t.Errorf("second Delete: %v, want ErrNotFound", err)
		}
		if _, err := s.Get(ctx, list[0].ID); !errors.Is(err, devices.ErrNotFound) {
			t.Errorf("Get after Delete: %v, want ErrNotFound", err)
		}
		// The exporter comes back as a new device.
		if added, err := s.Record(ctx, []devices.Sighting{sighting(exporterA, start)}, now); err != nil || added != 1 {
			t.Fatalf("Record after Delete: %d, %v", added, err)
		}
		list2, _ := s.List(ctx)
		if list2[0].ID == list[0].ID {
			t.Errorf("the device got its old ID %d back", list[0].ID)
		}
	})
}
