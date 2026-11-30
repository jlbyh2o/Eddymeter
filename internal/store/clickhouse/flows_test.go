package clickhouse

import (
	"context"
	"database/sql"
	"net/netip"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

func TestMACToUint64(t *testing.T) {
	got := macToUint64([6]byte{0x00, 0x1a, 0x2b, 0x3c, 0x4d, 0xff})
	if want := uint64(0x001a2b3c4dff); got != want {
		t.Errorf("macToUint64 = %#x, want %#x", got, want)
	}
	if got := macToUint64([6]byte{}); got != 0 {
		t.Errorf("macToUint64(zero) = %#x, want 0", got)
	}
}

func TestToIPv6(t *testing.T) {
	tests := []struct {
		in   netip.Addr
		want string
	}{
		{netip.MustParseAddr("192.0.2.1"), "::ffff:192.0.2.1"},
		{netip.MustParseAddr("::ffff:192.0.2.1"), "::ffff:192.0.2.1"},
		{netip.MustParseAddr("2001:db8::1"), "2001:db8::1"},
		{netip.MustParseAddr("fe80::1%eth0"), "fe80::1"},
		{netip.Addr{}, "::"},
	}
	for _, tt := range tests {
		if got := toIPv6(tt.in).String(); got != tt.want {
			t.Errorf("toIPv6(%v) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

func TestOrTime(t *testing.T) {
	fallback := time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	valid := time.Date(2026, time.November, 30, 11, 59, 0, 0, time.UTC)
	tests := []struct {
		in, want time.Time
	}{
		{valid, valid},
		{time.Time{}, fallback},
		{time.Date(1800, time.January, 1, 0, 0, 0, 0, time.UTC), fallback},
		{time.Date(2500, time.January, 1, 0, 0, 0, 0, time.UTC), fallback},
		{time.Unix(0, 0), time.Unix(0, 0)},
	}
	for _, tt := range tests {
		if got := orTime(tt.in, fallback); !got.Equal(tt.want) {
			t.Errorf("orTime(%v) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestFlowTTLPattern(t *testing.T) {
	engine := "MergeTree PARTITION BY toYYYYMMDD(time_received) ORDER BY (device_id) " +
		"TTL time_received + toIntervalDay(45) SETTINGS ttl_only_drop_parts = 1"
	m := flowsTTL.pattern.FindStringSubmatch(engine)
	if m == nil || m[1] != "45" {
		t.Errorf("match = %q, want 45", m)
	}
}

// openTestFlows connects to the test database, applies migrations, and
// empties the flows table.
func openTestFlows(t *testing.T) (*sql.DB, driver.Conn) {
	t.Helper()
	url := testURL(t)
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	conn, err := OpenConn(ctx, url)
	if err != nil {
		t.Fatalf("OpenConn: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := db.ExecContext(ctx, "TRUNCATE TABLE flows"); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return db, conn
}

func TestInsertFlowsRoundTrip(t *testing.T) {
	_, conn := openTestFlows(t)
	ctx := context.Background()

	received := time.Now().UTC().Truncate(time.Second)
	v4 := flow.Record{
		TimeReceived:      received,
		FlowStart:         received.Add(-61 * time.Second).Add(250 * time.Millisecond),
		FlowEnd:           received.Add(-time.Second),
		ExporterAddr:      netip.MustParseAddr("192.0.2.254"),
		ObservationDomain: 7,
		DeviceID:          3,
		InIf:              5,
		OutIf:             1,
		SrcAddr:           netip.MustParseAddr("192.168.88.10"),
		DstAddr:           netip.MustParseAddr("198.51.100.20"),
		SrcPort:           52000,
		DstPort:           443,
		Protocol:          6,
		TCPFlags:          0x1b,
		NATSrcAddr:        netip.MustParseAddr("203.0.113.5"),
		NATDstAddr:        netip.MustParseAddr("198.51.100.20"),
		NATSrcPort:        40000,
		NATDstPort:        443,
		SrcVLAN:           20,
		SrcMAC:            [6]byte{0x00, 0x1a, 0x2b, 0x3c, 0x4d, 0x5e},
		DstMAC:            [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff},
		SrcAS:             0,
		DstAS:             64500,
		DstCountry:        "US",
		Bytes:             150000,
		Packets:           100,
		SamplingRate:      100,
		ServicePort:       443,
	}
	v6 := flow.Record{
		TimeReceived: received,
		ExporterAddr: netip.MustParseAddr("2001:db8::fe"),
		DeviceID:     3,
		InIf:         1,
		OutIf:        5,
		SrcAddr:      netip.MustParseAddr("2001:db8:1::20"),
		DstAddr:      netip.MustParseAddr("2001:db8:2::10"),
		SrcPort:      443,
		DstPort:      52001,
		Protocol:     17,
		SrcCountry:   "DE",
		Bytes:        1200,
		Packets:      1,
	}

	if err := NewFlowInserter(conn).InsertFlows(ctx, "", []flow.Record{v4, v6}); err != nil {
		t.Fatalf("InsertFlows: %v", err)
	}

	type row struct {
		timeReceived, flowStart, flowEnd                   time.Time
		exporter, src, dst, natSrc, natDst                 netip.Addr
		srcText, natDstText                                string
		obsDomain, deviceID, inIf, outIf, srcAS, dstAS, sr uint32
		srcPort, dstPort, natSrcPort, natDstPort, srcVLAN  uint16
		protocol, tcpFlags                                 uint8
		srcMAC, dstMAC, bytes, packets                     uint64
		srcCountry, dstCountry, srcMACText                 string
	}
	read := func(protocol uint8) row {
		t.Helper()
		var r row
		err := conn.QueryRow(ctx, `
			SELECT time_received, flow_start, flow_end,
			       exporter_addr, src_addr, dst_addr, nat_src_addr, nat_dst_addr,
			       toString(src_addr), toString(nat_dst_addr),
			       observation_domain, device_id, in_if, out_if, src_as, dst_as, sampling_rate,
			       src_port, dst_port, nat_src_port, nat_dst_port, src_vlan,
			       protocol, tcp_flags,
			       src_mac, dst_mac, bytes, packets,
			       src_country, dst_country, MACNumToString(src_mac)
			FROM flows WHERE protocol = ?`, protocol).Scan(
			&r.timeReceived, &r.flowStart, &r.flowEnd,
			&r.exporter, &r.src, &r.dst, &r.natSrc, &r.natDst,
			&r.srcText, &r.natDstText,
			&r.obsDomain, &r.deviceID, &r.inIf, &r.outIf, &r.srcAS, &r.dstAS, &r.sr,
			&r.srcPort, &r.dstPort, &r.natSrcPort, &r.natDstPort, &r.srcVLAN,
			&r.protocol, &r.tcpFlags,
			&r.srcMAC, &r.dstMAC, &r.bytes, &r.packets,
			&r.srcCountry, &r.dstCountry, &r.srcMACText,
		)
		if err != nil {
			t.Fatalf("read protocol %d: %v", protocol, err)
		}
		return r
	}
	mapped := func(s string) netip.Addr { return netip.AddrFrom16(netip.MustParseAddr(s).As16()) }

	got := read(6)
	if !got.timeReceived.Equal(received) || !got.flowStart.Equal(v4.FlowStart) || !got.flowEnd.Equal(v4.FlowEnd) {
		t.Errorf("times = %v %v %v, want %v %v %v", got.timeReceived, got.flowStart, got.flowEnd,
			received, v4.FlowStart, v4.FlowEnd)
	}
	if got.exporter != mapped("192.0.2.254") || got.src != mapped("192.168.88.10") ||
		got.dst != mapped("198.51.100.20") || got.natSrc != mapped("203.0.113.5") ||
		got.natDst != mapped("198.51.100.20") {
		t.Errorf("addresses = %v %v %v %v %v, want IPv4-mapped originals",
			got.exporter, got.src, got.dst, got.natSrc, got.natDst)
	}
	if got.srcText != "::ffff:192.168.88.10" || got.natDstText != "::ffff:198.51.100.20" {
		t.Errorf("toString = %s, %s; want IPv4-mapped text", got.srcText, got.natDstText)
	}
	if got.natSrcPort != 40000 || got.natDstPort != 443 {
		t.Errorf("NAT ports = %d, %d; want 40000, 443", got.natSrcPort, got.natDstPort)
	}
	if got.obsDomain != 7 || got.deviceID != 3 || got.inIf != 5 || got.outIf != 1 ||
		got.srcPort != 52000 || got.dstPort != 443 || got.tcpFlags != 0x1b || got.srcVLAN != 20 ||
		got.srcAS != 0 || got.dstAS != 64500 || got.dstCountry != "US" || got.srcCountry != "" {
		t.Errorf("fields = %+v", got)
	}
	if got.srcMACText != "00:1A:2B:3C:4D:5E" || got.dstMAC != 0xaabbccddeeff {
		t.Errorf("MACs = %s, %#x", got.srcMACText, got.dstMAC)
	}
	// Counts are stored as given, not scaled by sampling_rate.
	if got.bytes != 150000 || got.packets != 100 || got.sr != 100 {
		t.Errorf("bytes, packets, sampling_rate = %d, %d, %d; want 150000, 100, 100", got.bytes, got.packets, got.sr)
	}

	got = read(17)
	if got.src != netip.MustParseAddr("2001:db8:1::20") || got.dst != netip.MustParseAddr("2001:db8:2::10") {
		t.Errorf("IPv6 addresses = %v, %v", got.src, got.dst)
	}
	if got.natSrc != netip.IPv6Unspecified() || got.natDstText != "::" || got.natSrcPort != 0 {
		t.Errorf("missing NAT = %v, %s, %d; want ::, ::, 0", got.natSrc, got.natDstText, got.natSrcPort)
	}
	// Missing flow start and end times fall back to the receive time.
	if !got.flowStart.Equal(received) || !got.flowEnd.Equal(received) {
		t.Errorf("flow times = %v, %v; want %v", got.flowStart, got.flowEnd, received)
	}
	if got.srcMAC != 0 || got.srcCountry != "DE" || got.sr != 0 {
		t.Errorf("fields = %+v", got)
	}

	for protocol, want := range map[uint8]uint16{6: 443, 17: 0} {
		var port uint16
		if err := conn.QueryRow(ctx, "SELECT service_port FROM flows WHERE protocol = ?", protocol).Scan(&port); err != nil {
			t.Fatalf("read service_port: %v", err)
		}
		if port != want {
			t.Errorf("service_port for protocol %d = %d, want %d", protocol, port, want)
		}
	}
}

func TestInsertFlowsDeduplicatesRetries(t *testing.T) {
	_, conn := openTestFlows(t)
	ctx := context.Background()
	ins := NewFlowInserter(conn)

	recs := []flow.Record{
		{TimeReceived: time.Now().UTC(), SrcAddr: netip.MustParseAddr("192.0.2.1"), Bytes: 100, Packets: 1},
		{TimeReceived: time.Now().UTC(), SrcAddr: netip.MustParseAddr("192.0.2.2"), Bytes: 200, Packets: 2},
	}
	for range 2 {
		if err := ins.InsertFlows(ctx, "batch-a", recs); err != nil {
			t.Fatalf("InsertFlows: %v", err)
		}
	}
	if err := ins.InsertFlows(ctx, "batch-b", recs); err != nil {
		t.Fatalf("InsertFlows: %v", err)
	}

	count := func() uint64 {
		t.Helper()
		var n uint64
		if err := conn.QueryRow(ctx, "SELECT count() FROM flows").Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}
	if n := count(); n != 4 {
		t.Errorf("rows = %d, want 4 (a retried token is stored once, a new token again)", n)
	}

	// Without a token, identical batches are all stored.
	for range 2 {
		if err := ins.InsertFlows(ctx, "", recs); err != nil {
			t.Fatalf("InsertFlows: %v", err)
		}
	}
	if n := count(); n != 8 {
		t.Errorf("rows = %d, want 8 (inserts without a token are never deduplicated)", n)
	}
}

func TestSetFlowRetention(t *testing.T) {
	db, _ := openTestFlows(t)
	ctx := context.Background()
	t.Cleanup(func() { _ = SetFlowRetention(context.Background(), db, DefaultFlowRetentionDays) })

	if err := SetFlowRetention(ctx, db, DefaultFlowRetentionDays); err != nil {
		t.Fatalf("SetFlowRetention(default): %v", err)
	}
	if days, err := retentionDays(ctx, db, flowsTTL); err != nil || days != DefaultFlowRetentionDays {
		t.Fatalf("retention = %d, %v; want %d", days, err, DefaultFlowRetentionDays)
	}

	if err := SetFlowRetention(ctx, db, 7); err != nil {
		t.Fatalf("SetFlowRetention(7): %v", err)
	}
	if days, err := retentionDays(ctx, db, flowsTTL); err != nil || days != 7 {
		t.Errorf("retention = %d, %v; want 7", days, err)
	}

	// Setting the current value again is a no-op.
	if err := SetFlowRetention(ctx, db, 7); err != nil {
		t.Errorf("SetFlowRetention(7) again: %v", err)
	}

	for _, days := range []int{0, -1, MaxFlowRetentionDays + 1} {
		if err := SetFlowRetention(ctx, db, days); err == nil {
			t.Errorf("SetFlowRetention(%d) succeeded, want an error", days)
		}
	}
}

func TestHourlyTTLPattern(t *testing.T) {
	engine := "SummingMergeTree((bytes, packets, flows)) PARTITION BY toYYYYMM(hour) ORDER BY (device_id, hour) " +
		"TTL hour + toIntervalDay(400) SETTINGS ttl_only_drop_parts = 1"
	m := hourlyTTL.pattern.FindStringSubmatch(engine)
	if m == nil || m[1] != "400" {
		t.Errorf("match = %q, want 400", m)
	}
	if flowsTTL.pattern.MatchString(engine) {
		t.Error("the flows TTL pattern matches the hourly table")
	}
}

func TestSetHourlyRetention(t *testing.T) {
	db, _ := openTestFlows(t)
	ctx := context.Background()
	t.Cleanup(func() { _ = SetHourlyRetention(context.Background(), db, DefaultHourlyRetentionDays) })

	if days, err := retentionDays(ctx, db, hourlyTTL); err != nil || days != DefaultHourlyRetentionDays {
		t.Fatalf("retention = %d, %v; want %d after migrating", days, err, DefaultHourlyRetentionDays)
	}
	if err := SetHourlyRetention(ctx, db, 730); err != nil {
		t.Fatalf("SetHourlyRetention(730): %v", err)
	}
	if days, err := retentionDays(ctx, db, hourlyTTL); err != nil || days != 730 {
		t.Errorf("retention = %d, %v; want 730", days, err)
	}
	// The raw table's TTL is untouched.
	if days, err := retentionDays(ctx, db, flowsTTL); err != nil || days == 730 {
		t.Errorf("flow retention = %d, %v", days, err)
	}
	for _, days := range []int{0, MaxHourlyRetentionDays + 1} {
		if err := SetHourlyRetention(ctx, db, days); err == nil {
			t.Errorf("SetHourlyRetention(%d) succeeded, want an error", days)
		}
	}
}
