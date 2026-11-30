package interfaces_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jlbyh2o/Flowalyzer/internal/interfaces"
	"github.com/jlbyh2o/Flowalyzer/internal/interfaces/interfacestest"
	"github.com/jlbyh2o/Flowalyzer/internal/store/postgres"
)

// The same behavior is checked against the in-memory store and, when
// FLOWALYZER_TEST_POSTGRES_URL is set, against PostgreSQL.

// storeHarness is a store plus ways to add and delete the devices its
// interfaces belong to.
type storeHarness struct {
	store        interfaces.Store
	addDevice    func(t *testing.T) uint32
	deleteDevice func(t *testing.T, id uint32)
}

func TestMemoryStore(t *testing.T) {
	testStore(t, func(*testing.T) storeHarness {
		s := interfacestest.NewStore()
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

// testSchema keeps this package's tables apart from other packages' tests,
// which may truncate the devices table while these tests run.
const testSchema = "interfaces_test"

func openTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("FLOWALYZER_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("FLOWALYZER_TEST_POSTGRES_URL is not set")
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
			store: interfaces.NewPostgresStore(pool),
			addDevice: func(t *testing.T) uint32 {
				n++
				var id uint32
				err := pool.QueryRow(ctx, `INSERT INTO devices (address, first_seen, last_seen, created_at, updated_at)
					VALUES ($1, now(), now(), now(), now()) RETURNING id`, fmt.Sprintf("192.0.2.%d", n)).Scan(&id)
				if err != nil {
					t.Fatalf("add device: %v", err)
				}
				return id
			},
			deleteDevice: func(t *testing.T, id uint32) {
				if _, err := pool.Exec(ctx, "DELETE FROM devices WHERE id = $1", int64(id)); err != nil {
					t.Fatalf("delete device: %v", err)
				}
			},
		}
	})
}

func TestPostgresCountersSaturate(t *testing.T) {
	pool := openTestPool(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, "TRUNCATE devices RESTART IDENTITY CASCADE"); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	var id uint32
	if err := pool.QueryRow(ctx, `INSERT INTO devices (address, first_seen, last_seen, created_at, updated_at)
		VALUES ('192.0.2.1', now(), now(), now(), now()) RETURNING id`).Scan(&id); err != nil {
		t.Fatalf("add device: %v", err)
	}
	store := interfaces.NewPostgresStore(pool)
	huge := activity(id, 1, start)
	huge.Stats.Bytes = math.MaxUint64
	for range 2 {
		if err := store.RecordActivity(ctx, []interfaces.Activity{huge}, start); err != nil {
			t.Fatalf("RecordActivity: %v", err)
		}
	}
	list, err := store.List(ctx)
	if err != nil || len(list) != 1 || list[0].Stats.Bytes != math.MaxInt64 {
		t.Errorf("List = %+v, %v; want bytes saturated", list, err)
	}
}

func activity(device, ifIndex uint32, at time.Time) interfaces.Activity {
	return interfaces.Activity{
		Key: interfaces.Key{DeviceID: device, IfIndex: ifIndex},
		Stats: interfaces.Stats{
			Flows: 10, Bytes: 1000, PublicBytes: 600, PrivateBytes: 300, ClassifiedFlows: 9,
		},
		FirstSeen: at, LastSeen: at,
	}
}

func testStore(t *testing.T, newHarness func(t *testing.T) storeHarness) {
	ctx := context.Background()
	key := func(d, i uint32) interfaces.Key { return interfaces.Key{DeviceID: d, IfIndex: i} }

	t.Run("record activity", func(t *testing.T) {
		h := newHarness(t)
		dev := h.addDevice(t)
		if err := h.store.RecordActivity(ctx, []interfaces.Activity{
			activity(dev, 1, start), activity(dev, 2, start), activity(dev+100, 1, start), // no such device
		}, start); err != nil {
			t.Fatalf("RecordActivity: %v", err)
		}
		// Later traffic adds up; LastSeen never moves backward and FirstSeen
		// stays.
		if err := h.store.RecordActivity(ctx, []interfaces.Activity{
			activity(dev, 1, start.Add(time.Minute)), activity(dev, 2, start.Add(-time.Minute)),
		}, start.Add(time.Minute)); err != nil {
			t.Fatalf("RecordActivity: %v", err)
		}
		list, err := h.store.List(ctx)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(list) != 2 {
			t.Fatalf("List = %+v, want 2 interfaces", list)
		}
		in := list[0]
		want := interfaces.Stats{Flows: 20, Bytes: 2000, PublicBytes: 1200, PrivateBytes: 600, ClassifiedFlows: 18}
		if in.Key() != key(dev, 1) || in.Stats != want {
			t.Errorf("interface 1 = %+v", in)
		}
		if !in.FirstSeen.Equal(start) || !in.LastSeen.Equal(start.Add(time.Minute)) ||
			!in.CreatedAt.Equal(start) || !in.UpdatedAt.Equal(start) {
			t.Errorf("interface 1 times: %+v", in)
		}
		if in.Role != "" || in.RoleSource != "" || in.Name != "" {
			t.Errorf("new interface has a name or role: %+v", in)
		}
		if got := list[1]; !got.LastSeen.Equal(start) {
			t.Errorf("interface 2 last seen moved backward to %v", got.LastSeen)
		}
	})

	t.Run("suggestions follow unless manual", func(t *testing.T) {
		h := newHarness(t)
		dev := h.addDevice(t)
		acts := []interfaces.Activity{activity(dev, 1, start), activity(dev, 2, start), activity(dev, 3, start)}
		if err := h.store.RecordActivity(ctx, acts, start); err != nil {
			t.Fatalf("RecordActivity: %v", err)
		}
		if _, err := h.store.SetRole(ctx, key(dev, 2), interfaces.RoleIgnore, start); err != nil {
			t.Fatalf("SetRole: %v", err)
		}
		wan := interfaces.Suggestion{Role: interfaces.RoleWAN, Reason: "because"}
		if err := h.store.SaveSuggestions(ctx, []interfaces.SuggestionUpdate{
			{Key: key(dev, 1), Suggestion: wan},
			{Key: key(dev, 2), Suggestion: wan},
			{Key: key(dev, 9), Suggestion: wan}, // missing
		}); err != nil {
			t.Fatalf("SaveSuggestions: %v", err)
		}
		list, err := h.store.List(ctx)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if got := list[0]; got.Role != interfaces.RoleWAN || got.RoleSource != interfaces.SourceSuggested ||
			got.Suggestion != wan {
			t.Errorf("suggested interface = %+v", got)
		}
		if got := list[1]; got.Role != interfaces.RoleIgnore || got.RoleSource != interfaces.SourceManual ||
			got.Suggestion != wan {
			t.Errorf("manual interface = %+v", got)
		}
		if got := list[2]; got.Role != "" || got.RoleSource != "" {
			t.Errorf("unsuggested interface = %+v", got)
		}

		// Withdrawing a suggestion unassigns an interface that followed it.
		if err := h.store.SaveSuggestions(ctx, []interfaces.SuggestionUpdate{
			{Key: key(dev, 1)}, {Key: key(dev, 2)},
		}); err != nil {
			t.Fatalf("SaveSuggestions: %v", err)
		}
		list, _ = h.store.List(ctx)
		if got := list[0]; got.Role != "" || got.RoleSource != "" || got.Suggestion != (interfaces.Suggestion{}) {
			t.Errorf("after withdrawing: %+v", got)
		}
		if got := list[1]; got.Role != interfaces.RoleIgnore || got.RoleSource != interfaces.SourceManual {
			t.Errorf("manual role after withdrawing: %+v", got)
		}
	})

	t.Run("set and clear role", func(t *testing.T) {
		h := newHarness(t)
		dev := h.addDevice(t)
		if err := h.store.RecordActivity(ctx, []interfaces.Activity{activity(dev, 1, start)}, start); err != nil {
			t.Fatalf("RecordActivity: %v", err)
		}
		lan := interfaces.Suggestion{Role: interfaces.RoleLAN, Reason: "private"}
		if err := h.store.SaveSuggestions(ctx, []interfaces.SuggestionUpdate{{Key: key(dev, 1), Suggestion: lan}}); err != nil {
			t.Fatalf("SaveSuggestions: %v", err)
		}
		later := start.Add(time.Hour)
		in, err := h.store.SetRole(ctx, key(dev, 1), interfaces.RoleWAN, later)
		if err != nil || in.Role != interfaces.RoleWAN || in.RoleSource != interfaces.SourceManual ||
			!in.UpdatedAt.Equal(later) {
			t.Errorf("SetRole = %+v, %v", in, err)
		}
		in, err = h.store.ClearRole(ctx, key(dev, 1), later)
		if err != nil || in.Role != interfaces.RoleLAN || in.RoleSource != interfaces.SourceSuggested {
			t.Errorf("ClearRole = %+v, %v; want the suggestion back", in, err)
		}
		if _, err := h.store.SetRole(ctx, key(dev, 5), interfaces.RoleWAN, later); !errors.Is(err, interfaces.ErrNotFound) {
			t.Errorf("SetRole of a missing interface: %v", err)
		}
		if _, err := h.store.ClearRole(ctx, key(dev, 5), later); !errors.Is(err, interfaces.ErrNotFound) {
			t.Errorf("ClearRole of a missing interface: %v", err)
		}
	})

	t.Run("names", func(t *testing.T) {
		h := newHarness(t)
		dev, other := h.addDevice(t), h.addDevice(t)
		acts := []interfaces.Activity{activity(dev, 1, start), activity(dev, 2, start), activity(other, 1, start)}
		if err := h.store.RecordActivity(ctx, acts, start); err != nil {
			t.Fatalf("RecordActivity: %v", err)
		}
		in, err := h.store.SetName(ctx, key(dev, 1), "ISP", start)
		if err != nil || in.Name != "ISP" {
			t.Fatalf("SetName = %+v, %v", in, err)
		}
		if _, err := h.store.SetName(ctx, key(dev, 2), "isp", start); !errors.Is(err, interfaces.ErrNameTaken) {
			t.Errorf("duplicate name on the same device: %v", err)
		}
		if _, err := h.store.SetName(ctx, key(other, 1), "ISP", start); err != nil {
			t.Errorf("same name on another device: %v", err)
		}
		// Renaming to its own name and removing names are fine.
		if _, err := h.store.SetName(ctx, key(dev, 1), "isp", start); err != nil {
			t.Errorf("changing the case of its own name: %v", err)
		}
		for _, i := range []uint32{1, 2} {
			if _, err := h.store.SetName(ctx, key(dev, i), "", start); err != nil {
				t.Errorf("removing a name: %v", err)
			}
		}
		if _, err := h.store.SetName(ctx, key(dev, 0), "x", start); !errors.Is(err, interfaces.ErrNotFound) {
			t.Errorf("SetName of ifIndex 0: %v", err)
		}
	})

	t.Run("accept suggestions", func(t *testing.T) {
		h := newHarness(t)
		dev, other := h.addDevice(t), h.addDevice(t)
		acts := []interfaces.Activity{
			activity(dev, 1, start), activity(dev, 2, start), activity(dev, 3, start), activity(other, 1, start),
		}
		if err := h.store.RecordActivity(ctx, acts, start); err != nil {
			t.Fatalf("RecordActivity: %v", err)
		}
		wan := interfaces.Suggestion{Role: interfaces.RoleWAN, Reason: "public"}
		if err := h.store.SaveSuggestions(ctx, []interfaces.SuggestionUpdate{
			{Key: key(dev, 1), Suggestion: wan}, {Key: key(dev, 2), Suggestion: wan}, {Key: key(other, 1), Suggestion: wan},
		}); err != nil {
			t.Fatalf("SaveSuggestions: %v", err)
		}
		n, err := h.store.AcceptSuggestions(ctx, dev, start)
		if err != nil || n != 2 {
			t.Errorf("AcceptSuggestions = %d, %v; want 2", n, err)
		}
		list, _ := h.store.List(ctx)
		for _, in := range list {
			wantManual := in.DeviceID == dev && in.IfIndex != 3
			if in.Confirmed() != wantManual {
				t.Errorf("interface %v confirmed = %v", in.Key(), in.Confirmed())
			}
		}
	})

	t.Run("apply SNMP", func(t *testing.T) {
		h := newHarness(t)
		dev, other := h.addDevice(t), h.addDevice(t)
		// Interface 1 carried flows; 2 and 3 are found only by SNMP.
		if err := h.store.RecordActivity(ctx, []interfaces.Activity{
			activity(dev, 1, start), activity(other, 1, start),
		}, start); err != nil {
			t.Fatalf("RecordActivity: %v", err)
		}
		if _, err := h.store.SetName(ctx, key(dev, 1), "Uplink", start); err != nil {
			t.Fatalf("SetName: %v", err)
		}
		found := []interfaces.SNMPData{
			{IfIndex: 1, Name: "ether1", Description: "to ISP", Speed: 1_000_000_000},
			{IfIndex: 2, Name: "ether2"},
			{IfIndex: 3, Name: "bridge", Description: "LAN"},
			{IfIndex: 0, Name: "ignored"},
		}
		later := start.Add(time.Hour)
		if err := h.store.ApplySNMP(ctx, dev, found, later); err != nil {
			t.Fatalf("ApplySNMP: %v", err)
		}
		list, err := h.store.List(ctx)
		if err != nil || len(list) != 4 {
			t.Fatalf("List = %+v, %v; want 4 interfaces", list, err)
		}
		if in := list[0]; in.Name != "Uplink" || in.SNMPName != "ether1" || in.SNMPDescription != "to ISP" ||
			in.SNMPSpeed != 1_000_000_000 || !in.FirstSeen.Equal(start) || in.Stats.Flows != 10 {
			t.Errorf("interface with flows = %+v", in)
		}
		in := list[1]
		if in.Key() != key(dev, 2) || in.SNMPName != "ether2" || in.SNMPDescription != "" || in.SNMPSpeed != 0 {
			t.Errorf("SNMP-only interface = %+v", in)
		}
		if !in.FirstSeen.IsZero() || !in.LastSeen.IsZero() || !in.CreatedAt.Equal(later) {
			t.Errorf("SNMP-only interface times = %+v", in)
		}
		if in := list[3]; in.DeviceID != other || in.SNMPName != "" {
			t.Errorf("other device's interface = %+v", in)
		}

		// Flows on an SNMP-only interface give it seen times.
		if err := h.store.RecordActivity(ctx, []interfaces.Activity{activity(dev, 2, later)}, later); err != nil {
			t.Fatalf("RecordActivity: %v", err)
		}
		// Interface 3 got a manual role; then a poll finds only interface 4.
		if _, err := h.store.SetRole(ctx, key(dev, 3), interfaces.RoleLAN, later); err != nil {
			t.Fatalf("SetRole: %v", err)
		}
		if err := h.store.ApplySNMP(ctx, dev, []interfaces.SNMPData{{IfIndex: 4, Name: "ether4"}}, later); err != nil {
			t.Fatalf("ApplySNMP: %v", err)
		}
		list, _ = h.store.List(ctx)
		var got []string
		for _, in := range list {
			if in.DeviceID == dev {
				got = append(got, fmt.Sprintf("%d:%s:%t", in.IfIndex, in.SNMPName, in.FirstSeen.IsZero()))
			}
		}
		// 1 and 2 carried flows and 3 has a manual role, so they stay, without
		// SNMP data.
		want := "1::false 2::false 3::true 4:ether4:true"
		if strings.Join(got, " ") != want {
			t.Errorf("after the second poll: %v, want %s", got, want)
		}
		if in := list[1]; !in.FirstSeen.Equal(later) || !in.LastSeen.Equal(later) {
			t.Errorf("seen times of interface 2 after flows: %+v", in)
		}

		// A device that no longer exists is skipped.
		h.deleteDevice(t, other)
		if err := h.store.ApplySNMP(ctx, other, found, later); err != nil {
			t.Errorf("ApplySNMP for a deleted device: %v", err)
		}
		list, _ = h.store.List(ctx)
		for _, in := range list {
			if in.DeviceID == other {
				t.Errorf("interface added to a deleted device: %+v", in)
			}
		}
	})

	t.Run("deleting a device deletes its interfaces", func(t *testing.T) {
		h := newHarness(t)
		dev, other := h.addDevice(t), h.addDevice(t)
		acts := []interfaces.Activity{activity(dev, 1, start), activity(other, 1, start)}
		if err := h.store.RecordActivity(ctx, acts, start); err != nil {
			t.Fatalf("RecordActivity: %v", err)
		}
		h.deleteDevice(t, dev)
		list, err := h.store.List(ctx)
		if err != nil || len(list) != 1 || list[0].DeviceID != other {
			t.Errorf("List = %+v, %v", list, err)
		}
		// Late activity for the deleted device is skipped.
		if err := h.store.RecordActivity(ctx, []interfaces.Activity{activity(dev, 1, start)}, start); err != nil {
			t.Errorf("RecordActivity for a deleted device: %v", err)
		}
	})
}
