package devices_test

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/collector"
	"github.com/jlbyh2o/Flowalyzer/internal/decode"
	"github.com/jlbyh2o/Flowalyzer/internal/devices"
	"github.com/jlbyh2o/Flowalyzer/internal/devices/devicestest"
	"github.com/jlbyh2o/Flowalyzer/internal/flow"
	"github.com/jlbyh2o/Flowalyzer/internal/ingest"
)

var (
	exporterA = netip.MustParseAddr("192.0.2.10")
	exporterB = netip.MustParseAddr("2001:db8::20")
	start     = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
)

// fakeStats is a StatsSource with settable counters.
type fakeStats struct {
	mu   sync.Mutex
	snap collector.Snapshot
}

func (f *fakeStats) Snapshot() collector.Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return collector.Snapshot{Exporters: append([]collector.ExporterStats(nil), f.snap.Exporters...)}
}

func (f *fakeStats) set(exporters ...collector.ExporterStats) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snap.Exporters = exporters
}

// clock is a settable time source.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newService(t *testing.T, store devices.Store) (*devices.Service, *clock) {
	t.Helper()
	clk := &clock{now: start}
	s := devices.New(devices.Options{Store: store, Now: clk.Now})
	if err := s.Load(context.Background()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	return s, clk
}

func approve(t *testing.T, s *devices.Service, addr netip.Addr, name string) devices.View {
	t.Helper()
	ctx := context.Background()
	views, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, v := range views {
		if v.Addr == addr {
			approved, err := s.Approve(ctx, v.ID, name)
			if err != nil {
				t.Fatalf("Approve: %v", err)
			}
			return approved
		}
	}
	t.Fatalf("device %v not found", addr)
	return devices.View{}
}

func TestDiscoveredExporterBecomesPending(t *testing.T) {
	store := devicestest.NewStore()
	s, _ := newService(t, store)

	if _, status := s.LookupExporter(exporterA); status != ingest.ExporterUnknown {
		t.Fatalf("status %v before discovery, want unknown", status)
	}
	// Reporting an exporter only queues it; nothing is stored until Sync.
	s.ExporterDiscovered(exporterA)
	s.ExporterDiscovered(exporterA)
	if store.RecordCalls() != 0 {
		t.Fatal("ExporterDiscovered touched the store")
	}
	if err := s.Sync(context.Background()); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if _, status := s.LookupExporter(exporterA); status != ingest.ExporterPending {
		t.Fatalf("status %v after sync, want pending", status)
	}

	views, err := s.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(views) != 1 || views[0].Addr != exporterA || views[0].Status != devices.StatusPending {
		t.Fatalf("devices %+v, want one pending device at %v", views, exporterA)
	}
}

func TestLookupNormalizesAddresses(t *testing.T) {
	s, _ := newService(t, devicestest.NewStore())
	s.ExporterDiscovered(netip.AddrFrom16(exporterA.As16())) // IPv4-mapped
	if err := s.Sync(context.Background()); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if _, status := s.LookupExporter(exporterA); status != ingest.ExporterPending {
		t.Errorf("status %v for the IPv4 form, want pending", status)
	}
}

func TestApproveIgnoreAndUnignoreReachTheGate(t *testing.T) {
	ctx := context.Background()
	s, _ := newService(t, devicestest.NewStore())
	s.ExporterDiscovered(exporterA)
	if err := s.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	next := &sink{}
	gate := ingest.NewGate(s, next)
	gate.Push([]flow.Record{{ExporterAddr: exporterA}})
	if len(next.records) != 0 {
		t.Fatal("the gate passed a pending device's flows")
	}

	d := approve(t, s, exporterA, "  core-router ")
	if d.Name != "core-router" || d.Status != devices.StatusApproved {
		t.Fatalf("approved device %+v, want status approved and a trimmed name", d)
	}
	gate.Push([]flow.Record{{ExporterAddr: exporterA}})
	if len(next.records) != 1 || next.records[0].DeviceID != d.ID {
		t.Fatalf("records %+v, want one with DeviceID %d", next.records, d.ID)
	}

	if _, err := s.Unignore(ctx, d.ID); !errors.Is(err, devices.ErrNotIgnored) {
		t.Errorf("Unignore of an approved device: %v, want ErrNotIgnored", err)
	}
	if _, err := s.Ignore(ctx, d.ID); err != nil {
		t.Fatalf("Ignore: %v", err)
	}
	if _, status := s.LookupExporter(exporterA); status != ingest.ExporterIgnored {
		t.Errorf("status %v after Ignore, want ignored", status)
	}
	v, err := s.Unignore(ctx, d.ID)
	if err != nil {
		t.Fatalf("Unignore: %v", err)
	}
	if v.Status != devices.StatusPending || v.Name != "core-router" {
		t.Errorf("unignored device %+v, want pending with its name kept", v)
	}
	if _, status := s.LookupExporter(exporterA); status != ingest.ExporterPending {
		t.Errorf("status %v after Unignore, want pending", status)
	}

	if err := s.Delete(ctx, d.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, status := s.LookupExporter(exporterA); status != ingest.ExporterUnknown {
		t.Errorf("status %v after Delete, want unknown", status)
	}
	if err := s.Delete(ctx, d.ID); !errors.Is(err, devices.ErrNotFound) {
		t.Errorf("second Delete: %v, want ErrNotFound", err)
	}
}

func TestNamesAreValidatedAndUnique(t *testing.T) {
	ctx := context.Background()
	s, _ := newService(t, devicestest.NewStore())
	s.ExporterDiscovered(exporterA)
	s.ExporterDiscovered(exporterB)
	if err := s.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	a := approve(t, s, exporterA, "Edge")

	views, _ := s.List(ctx)
	var b devices.View
	for _, v := range views {
		if v.Addr == exporterB {
			b = v
		}
	}
	if _, err := s.Approve(ctx, b.ID, "edge"); !errors.Is(err, devices.ErrNameTaken) {
		t.Errorf("duplicate name: %v, want ErrNameTaken", err)
	}
	for _, name := range []string{"", "   ", "bad\x00name", string(make([]rune, devices.MaxNameLength+1))} {
		_, err := s.Rename(ctx, a.ID, name)
		if _, ok := errors.AsType[*devices.ValidationError](err); !ok {
			t.Errorf("Rename(%q): %v, want a ValidationError", name, err)
		}
	}
	if v, err := s.Rename(ctx, a.ID, "EDGE"); err != nil || v.Name != "EDGE" {
		t.Errorf("renaming to a different case of its own name: %+v, %v", v, err)
	}
	if _, err := s.Approve(ctx, 999, "x"); !errors.Is(err, devices.ErrNotFound) {
		t.Errorf("Approve of a missing device: %v, want ErrNotFound", err)
	}
}

func TestSetVendorHint(t *testing.T) {
	ctx := context.Background()
	s, _ := newService(t, devicestest.NewStore())
	s.ExporterDiscovered(exporterA)
	if err := s.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	a := approve(t, s, exporterA, "Edge")

	v, err := s.SetVendorHint(ctx, a.ID, "  mikrotik ")
	if err != nil || v.VendorHint != devices.VendorMikroTik {
		t.Fatalf("SetVendorHint: %+v, %v", v, err)
	}
	if v, err = s.SetVendorHint(ctx, a.ID, "Juniper"); err != nil || v.VendorHint != "Juniper" {
		t.Errorf("SetVendorHint(Juniper): %+v, %v", v, err)
	}
	if v, err = s.SetVendorHint(ctx, a.ID, ""); err != nil || v.VendorHint != "" {
		t.Errorf("clearing the vendor hint: %+v, %v", v, err)
	}
	for _, hint := range []string{"bad\x00vendor", string(make([]rune, devices.MaxNameLength+1)), "\xff"} {
		_, err := s.SetVendorHint(ctx, a.ID, hint)
		if _, ok := errors.AsType[*devices.ValidationError](err); !ok {
			t.Errorf("SetVendorHint(%q): %v, want a ValidationError", hint, err)
		}
	}
	if _, err := s.SetVendorHint(ctx, 999, devices.VendorMikroTik); !errors.Is(err, devices.ErrNotFound) {
		t.Errorf("SetVendorHint of a missing device: %v, want ErrNotFound", err)
	}
}

func TestSyncSavesCollectorActivity(t *testing.T) {
	ctx := context.Background()
	store := devicestest.NewStore()
	s, clk := newService(t, store)
	stats := &fakeStats{}
	s.SetStatsSource(stats)

	stats.set(collector.ExporterStats{
		Addr: exporterA, Version: decode.IPFIX, FirstSeen: start, LastSeen: start,
		Packets: 10, Records: 1000, PacketRate: 2, DecodeErrors: 1,
	}, collector.ExporterStats{
		// Something that sends junk to the flow port: the gate never sees
		// flows from it, so it isn't listed.
		Addr: exporterB, FirstSeen: start, LastSeen: start, Packets: 5, DecodeErrors: 5,
	})
	s.ExporterDiscovered(exporterA)
	if err := s.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	clk.advance(10 * time.Second)
	stats.set(collector.ExporterStats{
		Addr: exporterA, Version: decode.IPFIX, FirstSeen: start, LastSeen: clk.Now(),
		Packets: 30, Records: 1500, PacketRate: 2, DecodeErrors: 1,
		RejectedTemplates: 2, LastError: "can't decode a packet: short", LastErrorAt: start,
	})
	if err := s.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	stored, err := store.List(ctx)
	if err != nil || len(stored) != 1 {
		t.Fatalf("stored %+v, %v; want one device", stored, err)
	}
	d := stored[0]
	if d.Addr != exporterA || d.Protocol != "IPFIX" || !d.LastSeen.Equal(clk.Now()) || d.PacketRate != 2 || d.FlowRate != 50 {
		t.Errorf("stored %+v, want IPFIX, last seen now, 2 packets/s and 50 flows/s", d)
	}

	views, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	v := views[0]
	if v.Live == nil || v.Live.Packets != 30 || v.Live.Flows != 1500 || v.Live.DecodeErrors != 1 ||
		v.Live.RejectedTemplates != 2 || v.Live.LastError != "can't decode a packet: short" ||
		!v.Live.LastErrorAt.Equal(start) || !v.Live.Since.Equal(start) {
		t.Errorf("live stats %+v, want the collector's counters", v.Live)
	}
	if v.FlowRate != 50 || v.PacketRate != 2 {
		t.Errorf("rates %v/%v, want 2 packets/s and 50 flows/s", v.PacketRate, v.FlowRate)
	}

	// Once the collector forgets the exporter, the stored rates go stale.
	stats.set()
	clk.advance(time.Hour)
	views, _ = s.List(ctx)
	if v := views[0]; v.Live != nil || v.PacketRate != 0 || v.FlowRate != 0 {
		t.Errorf("idle device %+v, want no live stats and zero rates", v)
	}
}

func TestSyncReloadsDevicesStoredElsewhere(t *testing.T) {
	ctx := context.Background()
	store := devicestest.NewStore()
	s, _ := newService(t, store)
	// The device is stored but missing from the service's table, as after
	// a delete that raced with a sync.
	if _, err := store.Record(ctx, []devices.Sighting{{Addr: exporterA, New: true, FirstSeen: start, LastSeen: start}}, start); err != nil {
		t.Fatalf("Record: %v", err)
	}
	s.ExporterDiscovered(exporterA)
	if err := s.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if _, status := s.LookupExporter(exporterA); status != ingest.ExporterPending {
		t.Errorf("status %v, want pending", status)
	}
}

func TestSyncFailureRetriesDiscoveredExporters(t *testing.T) {
	ctx := context.Background()
	store := devicestest.NewStore()
	s, _ := newService(t, store)
	store.SetError(errors.New("database down"))
	s.ExporterDiscovered(exporterA)
	if err := s.Sync(ctx); err == nil {
		t.Fatal("Sync succeeded with a failing store")
	}
	store.SetError(nil)
	if err := s.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if _, status := s.LookupExporter(exporterA); status != ingest.ExporterPending {
		t.Errorf("status %v, want pending after the retry", status)
	}
}

func TestRunRecordsDiscoveredExportersPromptly(t *testing.T) {
	store := devicestest.NewStore()
	s := devices.New(devices.Options{Store: store, SyncInterval: time.Hour})
	if err := s.Load(context.Background()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()

	s.ExporterDiscovered(exporterB)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, status := s.LookupExporter(exporterB); status == ingest.ExporterPending {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the discovered exporter was not recorded")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type sink struct{ records []flow.Record }

func (s *sink) Push(records []flow.Record) { s.records = append(s.records, records...) }
