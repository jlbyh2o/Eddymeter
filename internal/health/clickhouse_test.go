package health

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/jlbyh2o/Flowalyzer/internal/devices"
	"github.com/jlbyh2o/Flowalyzer/internal/interfaces"
	chstore "github.com/jlbyh2o/Flowalyzer/internal/store/clickhouse"
)

// testConn returns a connection to a database of these tests' own, with the
// flows tables and no rows, or skips the test without
// FLOWALYZER_TEST_CLICKHOUSE_URL. The database is separate so emptying its
// tables doesn't disturb other packages' tests.
func testConn(t *testing.T) driver.Conn {
	t.Helper()
	raw := os.Getenv("FLOWALYZER_TEST_CLICKHOUSE_URL")
	if raw == "" {
		t.Skip("FLOWALYZER_TEST_CLICKHOUSE_URL is not set")
	}
	ctx := context.Background()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.Trim(u.Path, "/")
	if name == "" {
		name = "default"
	}
	name += "_health"
	db, err := chstore.Open(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	exec(t, db, "CREATE DATABASE IF NOT EXISTS "+name)
	u.Path = "/" + name

	tdb, err := chstore.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tdb.Close() }()
	if _, err := chstore.Migrate(ctx, tdb); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	exec(t, tdb, "TRUNCATE TABLE flows", "TRUNCATE TABLE flows_hourly")
	conn, err := chstore.OpenConn(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func exec(t *testing.T, db *sql.DB, stmts ...string) {
	t.Helper()
	for _, s := range stmts {
		if _, err := db.ExecContext(context.Background(), s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

type row struct {
	at           time.Time
	device       uint32
	inIf, outIf  uint32
	src, dst     netip.Addr
	natDst       netip.Addr
	srcPort      uint16
	dstPort      uint16
	natDstPort   uint16
	bytes        uint64
	samplingRate uint32
	protocol     uint8
	flowStart    time.Time
}

func insert(t *testing.T, conn driver.Conn, rows []row) {
	t.Helper()
	batch, err := conn.PrepareBatch(context.Background(), "INSERT INTO flows"+
		" (time_received, device_id, in_if, out_if, src_addr, dst_addr, nat_dst_addr,"+
		" src_port, dst_port, nat_dst_port, protocol, bytes, packets, sampling_rate, flow_start)")
	if err != nil {
		t.Fatal(err)
	}
	v6 := func(a netip.Addr) netip.Addr {
		if !a.IsValid() {
			return netip.IPv6Unspecified()
		}
		return netip.AddrFrom16(a.As16())
	}
	for _, r := range rows {
		rate := r.samplingRate
		if rate == 0 {
			rate = 1
		}
		proto := r.protocol
		if proto == 0 {
			proto = 6
		}
		start := r.flowStart
		if start.IsZero() {
			start = r.at.Add(-30 * time.Second)
		}
		if err := batch.Append(r.at, r.device, r.inIf, r.outIf, v6(r.src), v6(r.dst), v6(r.natDst),
			r.srcPort, r.dstPort, r.natDstPort, proto, r.bytes, uint64(1), rate, start); err != nil {
			t.Fatal(err)
		}
	}
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
}

// conversations returns n distinct conversations from internal hosts to
// remote ones, as a router reports them outbound (in 2, out 1).
func conversations(n int, device uint32, at time.Time) []row {
	out := make([]row, n)
	for i := range out {
		out[i] = row{
			at: at, device: device, inIf: 2, outIf: 1,
			src:     netip.AddrFrom4([4]byte{10, 0, byte(i / 250), byte(i%250 + 1)}),
			dst:     netip.AddrFrom4([4]byte{203, 0, 113, byte(i % 200)}),
			srcPort: uint16(40000 + i), dstPort: 443, bytes: 1000,
		}
	}
	return out
}

type fakeDevices []devices.View

func (f fakeDevices) List(context.Context) ([]devices.View, error) { return f, nil }

type fakeInterfaces map[uint32][]interfaces.Interface

func (f fakeInterfaces) ListDevice(id uint32) []interfaces.Interface { return f[id] }

func iface(device, ifIndex uint32, name string, role interfaces.Role) interfaces.Interface {
	return interfaces.Interface{DeviceID: device, IfIndex: ifIndex, Name: name, Role: role}
}

func approved(id uint32, name string, lastSeen time.Time) devices.View {
	return devices.View{Device: devices.Device{
		ID: id, Name: name, Status: devices.StatusApproved,
		Addr: netip.AddrFrom4([4]byte{192, 0, 2, byte(id)}), LastSeen: lastSeen,
	}}
}

func kinds(hints []Hint) []HintKind {
	out := make([]HintKind, len(hints))
	for i, h := range hints {
		out[i] = h.Kind
	}
	return out
}

func hasKind(hints []Hint, k HintKind) *Hint {
	for i := range hints {
		if hints[i].Kind == k {
			return &hints[i]
		}
	}
	return nil
}

func TestChecksWithClickHouse(t *testing.T) {
	conn := testConn(t)
	now := time.Now().UTC()
	recent := now.Add(-10 * time.Minute).Truncate(time.Minute).Add(10 * time.Second)

	var rows []row
	// Router 1: outbound through LAN 2 to WAN 1, plus traffic on 6, which
	// has no role; its sampling rate changed from 1 to 100 hours ago.
	router := conversations(2000, 1, recent)
	for i := range router {
		router[i].samplingRate = 100
	}
	rows = append(rows, router...)
	rows = append(rows,
		row{at: recent, device: 1, inIf: 6, outIf: 1, src: netip.MustParseAddr("10.9.9.9"),
			dst: netip.MustParseAddr("198.51.100.1"), srcPort: 1, dstPort: 2, bytes: 500_000, samplingRate: 100},
		row{at: now.Add(-5 * time.Hour), device: 1, inIf: 2, outIf: 1, src: netip.MustParseAddr("10.0.0.1"),
			dst: netip.MustParseAddr("198.51.100.1"), bytes: 10, samplingRate: 1},
	)
	// Switch 2 reports the router's conversations too, half of them.
	sw := conversations(1000, 2, recent)
	for i := range sw {
		sw[i].inIf, sw[i].outIf = 7, 8
	}
	rows = append(rows, sw...)
	// The router also reports some inbound traffic through NAT that the
	// switch sees after NAT: the same conversation from the LAN side.
	rows = append(rows,
		row{at: recent, device: 1, inIf: 1, outIf: 2, src: netip.MustParseAddr("198.51.100.50"),
			dst: netip.MustParseAddr("192.0.2.200"), natDst: netip.MustParseAddr("10.0.5.5"),
			srcPort: 443, dstPort: 60000, natDstPort: 50000, bytes: 100, samplingRate: 100},
		row{at: recent, device: 2, inIf: 8, outIf: 7, src: netip.MustParseAddr("198.51.100.50"),
			dst: netip.MustParseAddr("10.0.5.5"), srcPort: 443, dstPort: 50000, bytes: 100},
	)
	// Device 3: every conversation twice, on two interface pairs, with no
	// WAN interface and two sampling rates.
	dup := conversations(800, 3, recent)
	for i := range dup {
		dup[i].inIf, dup[i].outIf = 1, 2
		dup[i].srcPort += 20000 // not the router's conversations
		if i%2 == 1 {
			dup[i].samplingRate = 512
		}
	}
	rows = append(rows, dup...)
	for _, r := range dup {
		r.inIf, r.outIf = 3, 2
		rows = append(rows, r)
	}
	// Device 6 reports every conversation twice with the same interfaces:
	// identical records, as from exporting both ingress and egress.
	same := conversations(400, 6, recent)
	for i := range same {
		same[i].srcPort += 30000
	}
	rows = append(rows, same...)
	rows = append(rows, same...)
	// Device 7 splits each conversation into two records with different
	// start times, as an active timeout does; and device 8 is sampled, so
	// equal records are different packets. Neither is a duplicate.
	split := conversations(400, 7, recent)
	sampled := conversations(400, 8, recent)
	for i := range split {
		split[i].srcPort += 40000
		sampled[i].srcPort += 50000
		sampled[i].samplingRate = 1000
		rows = append(rows, split[i], sampled[i], sampled[i])
		split[i].flowStart = recent.Add(-5 * time.Second)
		rows = append(rows, split[i])
	}
	// Device 4 is quiet and stopped sending a day ago.
	insert(t, conn, rows)

	views := fakeDevices{
		approved(1, "Edge Router", now),
		approved(2, "Core Switch", now),
		approved(3, "Lab Router", now),
		approved(4, "Old Router", now.Add(-26*time.Hour)),
		{Device: devices.Device{ID: 5, Status: devices.StatusPending, Addr: netip.MustParseAddr("192.0.2.5"), LastSeen: now}},
		approved(6, "Both Ways", now),
		approved(7, "Split", now),
		approved(8, "Sampled", now),
	}
	ifaces := fakeInterfaces{
		1: {iface(1, 1, "ether1", interfaces.RoleWAN), iface(1, 2, "bridge", interfaces.RoleLAN), iface(1, 6, "wlan9", "")},
		2: {iface(2, 7, "up", interfaces.RoleLAN), iface(2, 8, "down", interfaces.RoleLAN)},
		3: {iface(3, 1, "a", interfaces.RoleLAN), iface(3, 2, "b", interfaces.RoleLAN), iface(3, 3, "c", interfaces.RoleLAN)},
	}
	svc := New(Options{Devices: views, Interfaces: ifaces, Conn: conn})
	ctx := context.Background()

	start := time.Now()
	sums, err := svc.Summaries(ctx)
	if err != nil {
		t.Fatalf("Summaries: %v", err)
	}
	t.Logf("checks took %v", time.Since(start))
	if len(sums) != 7 {
		t.Errorf("summaries %+v, want the seven approved devices", sums)
	}
	if s := sums[4]; s.Status != StatusNotReceiving {
		t.Errorf("device 4: %+v, want not receiving", s)
	}
	for _, id := range []uint32{1, 2, 3} {
		if s := sums[id]; s.Status != StatusWarning || len(s.Reasons) == 0 {
			t.Errorf("device %d: %+v, want a warning", id, s)
		}
	}

	r1, err := svc.Report(ctx, 1)
	if err != nil {
		t.Fatalf("Report(1): %v", err)
	}
	if r1.ChecksFailed || r1.CheckedAt.IsZero() {
		t.Errorf("report 1: checks failed %v, checked at %v", r1.ChecksFailed, r1.CheckedAt)
	}
	if h := hasKind(r1.Hints, HintUnassignedInterfaces); h == nil || len(h.Interfaces) != 1 || h.Interfaces[0] != 6 ||
		h.Severity != SeverityWarning || !strings.Contains(h.Detail, "wlan9") {
		t.Errorf("report 1: unassigned hint %+v", h)
	}
	if h := hasKind(r1.Hints, HintOverlappingDevices); h == nil || h.OtherDeviceID != 2 {
		t.Errorf("report 1: overlap hint %+v; hints %v", h, kinds(r1.Hints))
	}
	if h := hasKind(r1.Hints, HintSamplingChanged); h == nil || !strings.Contains(h.Detail, "1 in 100") {
		t.Errorf("report 1: sampling hint %+v", h)
	}
	for _, k := range []HintKind{HintNoWAN, HintDuplicateRecords, HintSamplingMixed} {
		if hasKind(r1.Hints, k) != nil {
			t.Errorf("report 1 has %s; hints %v", k, kinds(r1.Hints))
		}
	}
	if len(r1.SamplingRates) != 2 || r1.SamplingRates[0].Rate != 100 || r1.SamplingRates[1].Rate != 1 ||
		r1.SamplingRates[0].Records != 2002 {
		t.Errorf("report 1: sampling rates %+v", r1.SamplingRates)
	}
	if len(r1.FlowRate) != 288 {
		t.Errorf("report 1: %d flow-rate points, want 288", len(r1.FlowRate))
	}
	var flows float64
	for _, p := range r1.FlowRate {
		if p.Time.After(now) || p.Time.Before(now.Add(-SamplingWindow)) {
			t.Errorf("flow-rate point at %v, outside the last day", p.Time)
		}
		flows += p.FlowsPerSecond * 300
	}
	// Every record but the current bucket's is counted over 300 seconds;
	// the test rows are all in full buckets.
	if flows < 2002 || flows > 2004 {
		t.Errorf("flow-rate history adds up to %v records, want 2003", flows)
	}

	// Every one of the switch's conversations is also the router's.
	r2, err := svc.Report(ctx, 2)
	if err != nil {
		t.Fatalf("Report(2): %v", err)
	}
	if h := hasKind(r2.Hints, HintOverlappingDevices); h == nil || h.OtherDeviceID != 1 || !strings.Contains(h.Title, "Edge Router") {
		t.Errorf("report 2: overlap hint %+v", h)
	}

	r3, err := svc.Report(ctx, 3)
	if err != nil {
		t.Fatalf("Report(3): %v", err)
	}
	for _, k := range []HintKind{HintNoWAN, HintDuplicateRecords, HintSamplingMixed} {
		if hasKind(r3.Hints, k) == nil {
			t.Errorf("report 3 lacks %s; hints %v", k, kinds(r3.Hints))
		}
	}
	if hasKind(r3.Hints, HintOverlappingDevices) != nil || hasKind(r3.Hints, HintSamplingChanged) != nil {
		t.Errorf("report 3: hints %v", kinds(r3.Hints))
	}

	for id, want := range map[uint32]bool{6: true, 7: false, 8: false} {
		r, err := svc.Report(ctx, id)
		if err != nil {
			t.Fatalf("Report(%d): %v", id, err)
		}
		if got := hasKind(r.Hints, HintDuplicateRecords) != nil; got != want {
			t.Errorf("device %d: duplicate hint %v, want %v; hints %v", id, got, want, kinds(r.Hints))
		}
	}

	// A pending device gets no checks.
	r5, err := svc.Report(ctx, 5)
	if err != nil || len(r5.Hints) != 0 || r5.FlowRate != nil || !r5.CheckedAt.IsZero() {
		t.Errorf("Report(5) = %+v, %v; want no checks", r5, err)
	}
	if _, err := svc.Report(ctx, 99); !errors.Is(err, ErrNotFound) {
		t.Errorf("Report(99) error %v, want ErrNotFound", err)
	}

	// Setting the role clears the hint right away, without new queries.
	ifaces[1][2].Role = interfaces.RoleLAN
	r1, err = svc.Report(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if hasKind(r1.Hints, HintUnassignedInterfaces) != nil {
		t.Errorf("unassigned hint after setting the role: %v", kinds(r1.Hints))
	}
}

func TestChecksQueryError(t *testing.T) {
	conn := testConn(t)
	// Without the rollup table, the checks fail; reports still work.
	if err := conn.Exec(context.Background(), "RENAME TABLE flows_hourly TO flows_hourly_hidden"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Exec(context.Background(), "RENAME TABLE flows_hourly_hidden TO flows_hourly"); err != nil {
			t.Error(err)
		}
	})
	now := time.Now().UTC()
	svc := New(Options{Devices: fakeDevices{approved(1, "R", now)}, Conn: conn, Logger: slog.New(slog.DiscardHandler)})
	r, err := svc.Report(context.Background(), 1)
	if err != nil {
		t.Fatalf("Report: %v", err)
	}
	if !r.ChecksFailed || r.Status != StatusWarning || len(r.Hints) != 0 || len(r.Reasons) != 1 {
		t.Errorf("report %+v, want a warning about the failed checks", r)
	}
	if len(r.FlowRate) != 288 {
		t.Errorf("%d flow-rate points, want 288", len(r.FlowRate))
	}
}
