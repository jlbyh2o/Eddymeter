package snmp_test

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jlbyh2o/Eddymeter/internal/snmp"
	"github.com/jlbyh2o/Eddymeter/internal/snmp/snmptest"
	"github.com/jlbyh2o/Eddymeter/internal/store/postgres"
)

// The same behavior is checked against the in-memory store and, when
// EDDYMETER_TEST_POSTGRES_URL is set, against PostgreSQL.

type storeHarness struct {
	store        snmp.Store
	addDevice    func(t *testing.T) uint32
	deleteDevice func(t *testing.T, id uint32)
}

func TestMemoryStore(t *testing.T) {
	testStore(t, func(*testing.T) storeHarness {
		s := snmptest.NewStore()
		next := uint32(0)
		return storeHarness{
			store: s,
			addDevice: func(*testing.T) uint32 {
				next++
				s.AddDevice(next)
				return next
			},
			deleteDevice: func(_ *testing.T, id uint32) { s.DeleteDevice(id) },
		}
	})
}

// testSchema keeps this package's tables apart from other packages' tests.
const testSchema = "snmp_test"

func openTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("EDDYMETER_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("EDDYMETER_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	setup, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	_, err = setup.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+testSchema)
	setup.Close()
	if err != nil {
		t.Fatalf("create schema: %v", err)
	}
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	pool, err := postgres.Open(ctx, url+sep+"search_path="+testSchema)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return pool
}

func TestPostgresStore(t *testing.T) {
	pool := openTestPool(t)
	testStore(t, func(t *testing.T) storeHarness {
		ctx := context.Background()
		if _, err := pool.Exec(ctx, "TRUNCATE devices RESTART IDENTITY CASCADE"); err != nil {
			t.Fatalf("truncate: %v", err)
		}
		n := 0
		return storeHarness{
			store: snmp.NewPostgresStore(pool),
			addDevice: func(t *testing.T) uint32 {
				n++
				var id int64
				err := pool.QueryRow(ctx, `INSERT INTO devices (address, first_seen, last_seen, created_at, updated_at)
					VALUES ($1::inet, now(), now(), now(), now()) RETURNING id`,
					netip.AddrFrom4([4]byte{192, 0, 2, byte(n)}).String()).Scan(&id)
				if err != nil {
					t.Fatalf("add device: %v", err)
				}
				return uint32(id)
			},
			deleteDevice: func(t *testing.T, id uint32) {
				if _, err := pool.Exec(ctx, "DELETE FROM devices WHERE id = $1", int64(id)); err != nil {
					t.Fatalf("delete device: %v", err)
				}
			},
		}
	})
}

func testStore(t *testing.T, newHarness func(t *testing.T) storeHarness) {
	ctx := context.Background()
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	t.Run("save, get, and list", func(t *testing.T) {
		h := newHarness(t)
		dev, other := h.addDevice(t), h.addDevice(t)
		v3 := snmp.Stored{
			DeviceID: dev, Enabled: true, Port: 1161, Target: netip.MustParseAddr("2001:db8::1"),
			Version: snmp.V3, SecurityLevel: snmp.AuthPriv, Username: "eddymeter",
			AuthProtocol: snmp.AuthSHA512, PrivProtocol: snmp.PrivAES256C,
			AuthKey: []byte{1, 2, 3}, PrivKey: []byte{4, 5}, UpdatedAt: at,
		}
		v2 := snmp.Stored{DeviceID: other, Port: 161, Version: snmp.V2c, Community: []byte{9}, UpdatedAt: at}
		for _, s := range []snmp.Stored{v3, v2} {
			if err := h.store.Save(ctx, s); err != nil {
				t.Fatalf("Save: %v", err)
			}
		}
		got, err := h.store.Get(ctx, dev)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if got.Port != 1161 || got.Target != v3.Target || got.Username != "eddymeter" ||
			got.AuthProtocol != snmp.AuthSHA512 || got.PrivProtocol != snmp.PrivAES256C ||
			string(got.AuthKey) != "\x01\x02\x03" || string(got.PrivKey) != "\x04\x05" || got.Community != nil ||
			!got.Enabled || !got.UpdatedAt.Equal(at) || got.Status != (snmp.Status{}) {
			t.Errorf("Get = %+v", got)
		}
		list, err := h.store.List(ctx)
		if err != nil || len(list) != 2 || list[0].DeviceID != dev || list[1].Target.IsValid() ||
			string(list[1].Community) != "\x09" {
			t.Errorf("List = %+v, %v", list, err)
		}
		if _, err := h.store.Get(ctx, dev+100); !errors.Is(err, snmp.ErrNotConfigured) {
			t.Errorf("Get of an unconfigured device: %v", err)
		}
		if err := h.store.Save(ctx, snmp.Stored{DeviceID: dev + 100, Port: 161, Version: snmp.V2c, UpdatedAt: at}); !errors.Is(err, snmp.ErrNoDevice) {
			t.Errorf("Save for a missing device: %v", err)
		}
	})

	t.Run("status", func(t *testing.T) {
		h := newHarness(t)
		dev := h.addDevice(t)
		s := snmp.Stored{DeviceID: dev, Enabled: true, Port: 161, Version: snmp.V2c, Community: []byte{1}, UpdatedAt: at}
		if err := h.store.Save(ctx, s); err != nil {
			t.Fatal(err)
		}
		status := snmp.Status{LastPoll: at.Add(time.Minute), LastSuccess: at.Add(time.Minute), Interfaces: 12,
			System: snmp.System{ObjectID: "1.3.6.1.4.1.14988.1", Descr: "RouterOS RB5009UG+S+"}}
		if err := h.store.SaveStatus(ctx, dev, at, status); err != nil {
			t.Fatalf("SaveStatus: %v", err)
		}
		if got, _ := h.store.Get(ctx, dev); got.Status != status {
			t.Errorf("status = %+v, want %+v", got.Status, status)
		}
		// Saving the settings keeps the status, except what the device said
		// about itself: the new settings may reach another agent.
		s.UpdatedAt = at.Add(2 * time.Minute)
		if err := h.store.Save(ctx, s); err != nil {
			t.Fatal(err)
		}
		status.System = snmp.System{}
		if got, _ := h.store.Get(ctx, dev); got.Status != status {
			t.Errorf("status after saving = %+v", got.Status)
		}
		// A poll of the old settings doesn't record its outcome.
		if err := h.store.SaveStatus(ctx, dev, at, snmp.Status{LastPoll: at, LastError: "old"}); err != nil {
			t.Fatal(err)
		}
		if got, _ := h.store.Get(ctx, dev); got.Status != status {
			t.Errorf("a stale poll changed the status: %+v", got.Status)
		}
		failed := snmp.Status{LastPoll: at.Add(3 * time.Minute), LastSuccess: status.LastSuccess, LastError: "timeout",
			Interfaces: 12, System: snmp.System{ObjectID: "1.3.6.1.4.1.14988.1"}}
		if err := h.store.SaveStatus(ctx, dev, s.UpdatedAt, failed); err != nil {
			t.Fatal(err)
		}
		if got, _ := h.store.Get(ctx, dev); got.Status != failed {
			t.Errorf("status = %+v, want %+v", got.Status, failed)
		}
	})

	t.Run("delete", func(t *testing.T) {
		h := newHarness(t)
		dev, other := h.addDevice(t), h.addDevice(t)
		for _, id := range []uint32{dev, other} {
			if err := h.store.Save(ctx, snmp.Stored{DeviceID: id, Port: 161, Version: snmp.V2c, UpdatedAt: at}); err != nil {
				t.Fatal(err)
			}
		}
		if err := h.store.Delete(ctx, dev); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if err := h.store.Delete(ctx, dev); !errors.Is(err, snmp.ErrNotConfigured) {
			t.Errorf("second Delete: %v", err)
		}
		// Deleting a device deletes its settings.
		h.deleteDevice(t, other)
		if list, err := h.store.List(ctx); err != nil || len(list) != 0 {
			t.Errorf("List = %+v, %v", list, err)
		}
	})
}
