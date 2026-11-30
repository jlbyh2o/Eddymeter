package ingest

import (
	"net/netip"
	"sync"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// fakeTable is a DeviceTable backed by a map.
type fakeTable struct {
	mu         sync.Mutex
	entries    map[netip.Addr]fakeEntry
	lookups    int
	discovered []netip.Addr
}

type fakeEntry struct {
	id     uint32
	status ExporterStatus
}

func (t *fakeTable) LookupExporter(addr netip.Addr) (uint32, ExporterStatus) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lookups++
	e, ok := t.entries[addr]
	if !ok {
		return 0, ExporterUnknown
	}
	return e.id, e.status
}

func (t *fakeTable) ExporterDiscovered(addr netip.Addr) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.discovered = append(t.discovered, addr)
}

// collectSink records the batches pushed to it.
type collectSink struct {
	mu      sync.Mutex
	batches [][]flow.Record
}

func (s *collectSink) Push(records []flow.Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches = append(s.batches, records)
}

func (s *collectSink) records() []flow.Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []flow.Record
	for _, b := range s.batches {
		out = append(out, b...)
	}
	return out
}

var (
	approvedAddr = netip.MustParseAddr("192.0.2.1")
	pendingAddr  = netip.MustParseAddr("192.0.2.2")
	ignoredAddr  = netip.MustParseAddr("192.0.2.3")
	unknownAddr  = netip.MustParseAddr("2001:db8::4")
)

func newFakeTable() *fakeTable {
	return &fakeTable{entries: map[netip.Addr]fakeEntry{
		approvedAddr: {id: 7, status: ExporterApproved},
		pendingAddr:  {status: ExporterPending},
		ignoredAddr:  {status: ExporterIgnored},
	}}
}

func rec(exporter netip.Addr, port uint16) flow.Record {
	return flow.Record{ExporterAddr: exporter, SrcPort: port}
}

func TestGateKeepsApprovedDevices(t *testing.T) {
	table := newFakeTable()
	next := &collectSink{}
	g := NewGate(table, next)

	g.Push([]flow.Record{rec(approvedAddr, 1), rec(approvedAddr, 2), rec(approvedAddr, 3)})

	got := next.records()
	if len(got) != 3 {
		t.Fatalf("passed %d records, want 3", len(got))
	}
	for i, r := range got {
		if r.DeviceID != 7 || r.SrcPort != uint16(i+1) {
			t.Errorf("record %d: DeviceID %d, SrcPort %d; want 7, %d", i, r.DeviceID, r.SrcPort, i+1)
		}
	}
	if table.lookups != 1 {
		t.Errorf("%d lookups for a single-exporter batch, want 1", table.lookups)
	}
	if s := g.Stats(); s != (GateStats{Passed: 3}) {
		t.Errorf("stats %+v, want 3 passed", s)
	}
}

func TestGateDropsOtherExportersAndCounts(t *testing.T) {
	table := newFakeTable()
	next := &collectSink{}
	g := NewGate(table, next)

	g.Push([]flow.Record{
		rec(pendingAddr, 1),
		rec(approvedAddr, 2),
		rec(ignoredAddr, 3),
		rec(ignoredAddr, 4),
		rec(unknownAddr, 5),
		rec(approvedAddr, 6),
		rec(unknownAddr, 7),
	})

	got := next.records()
	if len(got) != 2 || got[0].SrcPort != 2 || got[1].SrcPort != 6 {
		t.Fatalf("passed %+v, want the approved records 2 and 6", got)
	}
	want := GateStats{Passed: 2, Pending: 1, Ignored: 2, Unknown: 2}
	if s := g.Stats(); s != want {
		t.Errorf("stats %+v, want %+v", s, want)
	}
	if len(table.discovered) == 0 {
		t.Errorf("the unknown exporter was not reported")
	}
	for _, addr := range table.discovered {
		if addr != unknownAddr {
			t.Errorf("discovered %v, want only %v", addr, unknownAddr)
		}
	}
}

func TestGateDoesNotPushEmptyBatches(t *testing.T) {
	next := &collectSink{}
	g := NewGate(newFakeTable(), next)
	g.Push([]flow.Record{rec(pendingAddr, 1), rec(unknownAddr, 2)})
	g.Push(nil)
	if len(next.batches) != 0 {
		t.Errorf("pushed %d batches, want none", len(next.batches))
	}
}

func TestGateIgnoresRecordsWithoutExporter(t *testing.T) {
	table := newFakeTable()
	g := NewGate(table, &collectSink{})
	g.Push([]flow.Record{{}})
	if len(table.discovered) != 0 {
		t.Errorf("discovered %v, want nothing for an invalid address", table.discovered)
	}
	if s := g.Stats(); s.Unknown != 1 {
		t.Errorf("stats %+v, want 1 unknown", s)
	}
}

func TestGateSeesTableChanges(t *testing.T) {
	table := newFakeTable()
	next := &collectSink{}
	g := NewGate(table, next)

	g.Push([]flow.Record{rec(pendingAddr, 1)})
	table.mu.Lock()
	table.entries[pendingAddr] = fakeEntry{id: 9, status: ExporterApproved}
	table.mu.Unlock()
	g.Push([]flow.Record{rec(pendingAddr, 2)})

	got := next.records()
	if len(got) != 1 || got[0].DeviceID != 9 || got[0].SrcPort != 2 {
		t.Errorf("passed %+v, want only the record sent after approval, with DeviceID 9", got)
	}
}
