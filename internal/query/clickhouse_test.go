package query_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/jlbyh2o/Eddymeter/internal/query"
	chstore "github.com/jlbyh2o/Eddymeter/internal/store/clickhouse"
)

// testFlowsTable is a copy of the flows table, so these tests don't
// interfere with others that empty flows.
const testFlowsTable = "query_test_flows"

// testRow is one flow record of the integration test data. Its ID is stored
// in bytes.
type testRow struct {
	id                     uint64
	device, inIf, outIf    uint32
	src, dst               string
	natSrc, natDst         string
	srcPort, dstPort       uint16
	protocol, flags        uint8
	srcAS, dstAS           uint32
	srcCountry, dstCountry string
	srcVLAN                uint16
	srcMAC                 uint64
	service                uint16

	// Expected derived values.
	direction, internal, remote string
}

// testAddrFlowsTable holds the records of device 3, which derives direction
// from addresses.
const testAddrFlowsTable = "query_test_flows_addr"

// testAddrRows are records of device 3 ("Home", exporting from 192.168.1.1),
// which derives direction from addresses. Its interfaces: 5 br-lan (lan),
// 9 wg0 (ignore). Like softflowd, it mostly reports the capture interface as
// both input and output; like pmacct, some records have output 0. Labels:
// 198.18.0.0/15 (HQ public) is internal, 192.168.77.0/24 (Partner VPN) is
// not.
var testAddrRows = []testRow{
	{id: 1, device: 3, inIf: 5, outIf: 5, src: "192.168.1.20", dst: "203.0.113.5",
		direction: "outbound", internal: "192.168.1.20", remote: "203.0.113.5"},
	{id: 2, device: 3, inIf: 5, outIf: 5, src: "203.0.113.5", dst: "192.168.1.20",
		direction: "inbound", internal: "192.168.1.20", remote: "203.0.113.5"},
	// Inbound through NAT: the post-NAT destination decides.
	{id: 3, device: 3, inIf: 5, outIf: 5, src: "203.0.113.5", dst: "198.51.100.7", natDst: "192.168.1.30",
		direction: "inbound", internal: "192.168.1.30", remote: "203.0.113.5"},
	// To and from the device itself.
	{id: 4, device: 3, inIf: 5, outIf: 5, src: "192.168.1.20", dst: "192.168.1.1",
		direction: "router", internal: "192.168.1.20", remote: "192.168.1.1"},
	{id: 5, device: 3, inIf: 5, outIf: 5, src: "192.168.1.1", dst: "192.168.1.20",
		direction: "router", internal: "192.168.1.20", remote: "192.168.1.1"},
	{id: 6, device: 3, inIf: 5, outIf: 0, src: "192.168.1.1", dst: "9.9.9.9",
		direction: "router", internal: "192.168.1.1", remote: "9.9.9.9"},
	{id: 7, device: 3, inIf: 5, outIf: 0, src: "9.9.9.9", dst: "192.168.1.1",
		direction: "router", internal: "192.168.1.1", remote: "9.9.9.9"},
	{id: 8, device: 3, inIf: 5, outIf: 5, src: "192.168.1.20", dst: "192.168.1.21",
		direction: "internal", internal: "192.168.1.20", remote: "192.168.1.21"},
	{id: 9, device: 3, inIf: 5, outIf: 5, src: "203.0.113.5", dst: "198.51.100.7",
		direction: "transit", internal: "::", remote: "::"},
	// A public network labeled internal, and a private one labeled external.
	{id: 10, device: 3, inIf: 5, outIf: 5, src: "198.18.0.10", dst: "203.0.113.9",
		direction: "outbound", internal: "198.18.0.10", remote: "203.0.113.9"},
	{id: 11, device: 3, inIf: 5, outIf: 5, src: "192.168.1.20", dst: "192.168.77.5",
		direction: "outbound", internal: "192.168.1.20", remote: "192.168.77.5"},
	{id: 12, device: 3, inIf: 5, outIf: 5, src: "fd00::10", dst: "2001:4860::8888",
		direction: "outbound", internal: "fd00::10", remote: "2001:4860::8888"},
	{id: 13, device: 3, inIf: 5, outIf: 5, src: "fe80::1", dst: "fe80::2",
		direction: "internal", internal: "fe80::1", remote: "fe80::2"},
	// An interface marked ignore still applies.
	{id: 14, device: 3, inIf: 9, outIf: 0, src: "192.168.1.20", dst: "203.0.113.5",
		direction: "ignored", internal: "::", remote: "::"},
	{id: 15, device: 3, inIf: 5, outIf: 5, src: "169.254.10.1", dst: "203.0.113.5",
		direction: "outbound", internal: "169.254.10.1", remote: "203.0.113.5"},
	// Output 0 is not the device (pmacct records packets before routing),
	// and interfaces without a role don't make a record unknown.
	{id: 16, device: 3, inIf: 5, outIf: 0, src: "172.16.5.5", dst: "203.0.113.5",
		direction: "outbound", internal: "172.16.5.5", remote: "203.0.113.5"},
	{id: 17, device: 3, inIf: 77, outIf: 0, src: "203.0.113.5", dst: "10.1.2.3",
		direction: "inbound", internal: "10.1.2.3", remote: "203.0.113.5"},
	{id: 18, device: 3, inIf: 5, outIf: 5, src: "172.32.0.1", dst: "192.168.1.20",
		direction: "inbound", internal: "192.168.1.20", remote: "172.32.0.1"},
	// A private address outside the RFC 1918 ranges is external.
	{id: 19, device: 3, inIf: 5, outIf: 5, src: "100.64.0.9", dst: "203.0.113.5",
		direction: "transit", internal: "::", remote: "::"},
	// Multicast and broadcast stay on the local network.
	{id: 20, device: 3, inIf: 5, outIf: 5, src: "192.168.1.20", dst: "239.255.255.250",
		direction: "internal", internal: "192.168.1.20", remote: "239.255.255.250"},
	{id: 21, device: 3, inIf: 5, outIf: 5, src: "fe80::1", dst: "ff02::fb",
		direction: "internal", internal: "fe80::1", remote: "ff02::fb"},
	{id: 22, device: 3, inIf: 5, outIf: 5, src: "0.0.0.0", dst: "255.255.255.255",
		direction: "internal", internal: "0.0.0.0", remote: "255.255.255.255"},
}

// Interfaces in the test dictionary. Device 1: 1 ether1 (wan), 2 ether2
// (lan), 3 bridge-lan (lan), 4 mgmt (ignore), 6 spare (no role), 8 ether8
// (wan); ifIndex 7 isn't in the dictionary. Device 2: 1 ether1 (wan), 5
// vlan20 (lan).
var testRows = []testRow{
	{id: 1, device: 1, inIf: 2, outIf: 1, src: "10.0.20.15", dst: "203.0.113.5", natSrc: "198.51.100.7", natDst: "203.0.113.5",
		srcPort: 52000, dstPort: 443, protocol: 6, flags: 0x1b, dstAS: 13335, dstCountry: "US", service: 443,
		direction: "outbound", internal: "10.0.20.15", remote: "203.0.113.5"},
	// Inbound through NAT: the internal host is the post-NAT destination.
	{id: 2, device: 1, inIf: 1, outIf: 2, src: "203.0.113.5", dst: "198.51.100.7", natSrc: "203.0.113.5", natDst: "10.0.20.15",
		srcPort: 443, dstPort: 40000, protocol: 6, flags: 0x18, srcAS: 13335, srcCountry: "US", service: 443,
		direction: "inbound", internal: "10.0.20.15", remote: "203.0.113.5"},
	{id: 3, device: 1, inIf: 2, outIf: 3, src: "10.0.60.5", dst: "10.0.20.15", srcPort: 50000, dstPort: 445, protocol: 6, service: 445,
		direction: "internal", internal: "10.0.60.5", remote: "10.0.20.15"},
	// LAN to the router, and back.
	{id: 4, device: 1, inIf: 2, outIf: 0, src: "10.0.20.15", dst: "10.0.20.1", srcPort: 53000, dstPort: 53, protocol: 17, service: 53,
		direction: "router", internal: "10.0.20.15", remote: "10.0.20.1"},
	{id: 5, device: 1, inIf: 0, outIf: 2, src: "10.0.20.1", dst: "10.0.20.15", srcPort: 53, dstPort: 53000, protocol: 17, service: 53,
		direction: "router", internal: "10.0.20.15", remote: "10.0.20.1"},
	// Internet to the router, and the router to the internet.
	{id: 6, device: 1, inIf: 1, outIf: 0, src: "192.0.2.99", dst: "198.51.100.7", srcPort: 51000, dstPort: 22, protocol: 6, flags: 0x02,
		srcAS: 8075, srcCountry: "DE", service: 22,
		direction: "router", internal: "198.51.100.7", remote: "192.0.2.99"},
	{id: 7, device: 1, inIf: 0, outIf: 1, src: "198.51.100.7", dst: "192.0.2.123", srcPort: 123, dstPort: 123, protocol: 17,
		dstAS: 15169, dstCountry: "US", service: 123,
		direction: "router", internal: "198.51.100.7", remote: "192.0.2.123"},
	{id: 8, device: 1, inIf: 1, outIf: 8, src: "192.0.2.50", dst: "192.0.2.60", protocol: 47,
		direction: "transit", internal: "::", remote: "::"},
	{id: 9, device: 1, inIf: 4, outIf: 1, src: "10.0.99.1", dst: "198.51.100.200", protocol: 1,
		direction: "ignored", internal: "::", remote: "::"},
	{id: 10, device: 1, inIf: 7, outIf: 1, src: "10.0.20.99", dst: "198.51.100.8", srcPort: 40001, dstPort: 443, protocol: 6, dstAS: 15169,
		service: 443, direction: "unknown", internal: "::", remote: "::"},
	{id: 11, device: 1, inIf: 6, outIf: 2, src: "198.51.100.9", dst: "10.0.20.16", protocol: 1,
		direction: "unknown", internal: "::", remote: "::"},
	{id: 12, device: 2, inIf: 5, outIf: 1, src: "2001:db8:20::10", dst: "2001:4860::8888", srcPort: 50001, dstPort: 443, protocol: 17,
		dstAS: 15169, dstCountry: "US", service: 443,
		direction: "outbound", internal: "2001:db8:20::10", remote: "2001:4860::8888"},
	{id: 13, device: 1, inIf: 3, outIf: 1, src: "10.0.50.20", dst: "198.51.100.66", srcPort: 50002, dstPort: 8443, protocol: 6,
		dstAS: 64500, dstCountry: "IE", service: 8443,
		direction: "outbound", internal: "10.0.50.20", remote: "198.51.100.66"},
	{id: 14, device: 1, inIf: 0, outIf: 0, src: "127.0.0.1", dst: "127.0.0.1", protocol: 6,
		direction: "router", internal: "::", remote: "::"},
	{id: 15, device: 1, inIf: 2, outIf: 1, src: "10.0.30.7", dst: "198.51.100.77", srcPort: 50003, dstPort: 80, protocol: 6,
		srcVLAN: 20, srcMAC: 0x001122334455, service: 80,
		direction: "outbound", internal: "10.0.30.7", remote: "198.51.100.77"},
}

// setupClickHouse creates the stand-in dictionaries and test flows. It
// returns a connection whose default database holds them.
func setupClickHouse(t *testing.T) driver.Conn {
	t.Helper()
	url := os.Getenv("EDDYMETER_TEST_CLICKHOUSE_URL")
	if url == "" {
		t.Skip("EDDYMETER_TEST_CLICKHOUSE_URL is not set")
	}
	ctx := context.Background()
	db, err := chstore.Open(ctx, url)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := chstore.Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	conn, err := chstore.OpenConn(ctx, url)
	if err != nil {
		t.Fatalf("OpenConn: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	opts, err := clickhouse.ParseDSN(url)
	if err != nil {
		t.Fatal(err)
	}
	createDictionaries(t, db, opts.Auth)
	insertTestRows(t, db, conn)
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

// createDictionaries creates dictionaries that follow the contract in
// query's Dict constants, from small source tables.
func createDictionaries(t *testing.T, db *sql.DB, auth clickhouse.Auth) {
	t.Helper()
	source := func(table string) string {
		return fmt.Sprintf("SOURCE(CLICKHOUSE(TABLE '%s' DB '%s' USER '%s' PASSWORD '%s'))",
			table, auth.Database, auth.Username, auth.Password)
	}
	dict := func(name, columns, key, layout, rows string) {
		src := "query_test_src_" + name
		exec(t, db,
			"DROP DICTIONARY IF EXISTS "+name,
			"DROP TABLE IF EXISTS "+src,
			"CREATE TABLE "+src+" ("+columns+") ENGINE = Memory",
			"INSERT INTO "+src+" VALUES "+rows,
			"CREATE DICTIONARY "+name+" ("+columns+") PRIMARY KEY "+key+" "+source(src)+
				" LAYOUT("+layout+") LIFETIME(0)",
		)
	}
	dict(query.DictDevices, "device_id UInt64, name String DEFAULT '', address IPv6 DEFAULT '::', direction_from String DEFAULT ''",
		"device_id", "HASHED()",
		"(1, 'Main Router', '::ffff:192.0.2.1', 'interfaces'), (2, 'Branch', '::ffff:192.0.2.2', 'interfaces'), "+
			"(3, 'Home', '::ffff:192.168.1.1', 'addresses')")
	dict(query.DictInterfaces,
		"device_id UInt32, if_index UInt32, name String DEFAULT '', description String DEFAULT '', role String DEFAULT ''",
		"device_id, if_index", "COMPLEX_KEY_HASHED()",
		"(1, 1, 'ether1', 'ISP Uplink', 'wan'), (1, 2, 'ether2', 'LAN', 'lan'), (1, 3, 'bridge-lan', '', 'lan'), "+
			"(1, 4, 'mgmt', '', 'ignore'), (1, 6, 'spare', '', ''), (1, 8, 'ether8', 'Backup ISP', 'wan'), "+
			"(2, 1, 'ether1', 'Branch uplink', 'wan'), (2, 5, 'vlan20', '', 'lan'), "+
			"(3, 5, 'br-lan', '', 'lan'), (3, 9, 'wg0', '', 'ignore')")
	dict(query.DictSubnets, "prefix String, label_id UInt32 DEFAULT 0, scope UInt8 DEFAULT 0", "prefix", "IP_TRIE()",
		"('10.0.0.0/8', 13, 1), ('10.0.20.0/24', 12, 1), ('2001:db8:20::/48', 12, 1), ('::ffff:10.0.50.0/120', 14, 1), "+
			"('10.0.60.0/24', 15, 1), ('198.18.0.0/15', 16, 1), ('192.168.77.0/24', 17, 2)"+internalNetworkRows("10.0.0.0/8"))
	dict(query.DictLabels, "label_id UInt64, name String DEFAULT ''", "label_id", "HASHED()",
		"(12, 'Accounting'), (13, 'Office'), (14, 'Guest WiFi'), (15, 'Cameras'), (16, 'HQ public'), (17, 'Partner VPN')")
	dict(query.DictASNames, "asn UInt64, name String DEFAULT ''", "asn", "HASHED()",
		`(13335, 'Cloudflare'), (8075, 'Microsoft'), (15169, 'Google'), (64500, 'O\'Brien \\ Net')`)
}

// internalNetworkRows returns query.InternalNetworks as rows of the subnet
// dictionary's source, each starting with ", ", except the labeled ones.
func internalNetworkRows(labeled ...string) string {
	var b strings.Builder
	for _, p := range query.InternalNetworks() {
		if !slices.Contains(labeled, p.String()) {
			fmt.Fprintf(&b, ", ('%s', 0, %d)", p, query.ScopeInternal)
		}
	}
	return b.String()
}

func insertTestRows(t *testing.T, db *sql.DB, conn driver.Conn) {
	t.Helper()
	insertRowsInto(t, db, conn, testFlowsTable, testRows)
	insertRowsInto(t, db, conn, testAddrFlowsTable, testAddrRows)
}

func insertRowsInto(t *testing.T, db *sql.DB, conn driver.Conn, table string, testRows []testRow) {
	t.Helper()
	ctx := context.Background()
	exec(t, db,
		"DROP TABLE IF EXISTS "+table,
		"CREATE TABLE "+table+" AS flows",
	)
	batch, err := conn.PrepareBatch(ctx, "INSERT INTO "+table+
		" (time_received, device_id, in_if, out_if, src_addr, dst_addr, nat_src_addr, nat_dst_addr,"+
		" src_port, dst_port, protocol, tcp_flags, src_as, dst_as, src_country, dst_country,"+
		" src_vlan, src_mac, bytes, packets, service_port)")
	if err != nil {
		t.Fatal(err)
	}
	addr := func(s string) netip.Addr {
		if s == "" {
			return netip.IPv6Unspecified()
		}
		return netip.AddrFrom16(netip.MustParseAddr(s).As16())
	}
	now := time.Now().UTC()
	for _, r := range testRows {
		err := batch.Append(now, r.device, r.inIf, r.outIf, addr(r.src), addr(r.dst), addr(r.natSrc), addr(r.natDst),
			r.srcPort, r.dstPort, r.protocol, r.flags, r.srcAS, r.dstAS, r.srcCountry, r.dstCountry,
			r.srcVLAN, r.srcMAC, r.id, uint64(1), r.service)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
}

// ids runs a compiled filter and returns the matching row IDs.
func ids(t *testing.T, conn driver.Conn, s *query.SQL) []uint64 {
	t.Helper()
	return idsIn(t, conn, testFlowsTable, s)
}

// idsIn runs a compiled filter on a table and returns the matching row IDs.
func idsIn(t *testing.T, conn driver.Conn, table string, s *query.SQL) []uint64 {
	t.Helper()
	ctx := clickhouse.Context(context.Background(), clickhouse.WithParameters(s.Params))
	rows, err := conn.Query(ctx, "SELECT bytes FROM "+table+" WHERE "+s.Where+" ORDER BY bytes")
	if err != nil {
		t.Fatalf("query %s: %v", s.Where, err)
	}
	defer rows.Close()
	var out []uint64
	for rows.Next() {
		var id uint64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func allIDsExcept(except ...uint64) []uint64 {
	var out []uint64
	for _, r := range testRows {
		if !slices.Contains(except, r.id) {
			out = append(out, r.id)
		}
	}
	return out
}

// The derived expressions give the expected direction, roles, and hosts
// for every case.
func TestClickHouseDerivedFields(t *testing.T) {
	conn := setupClickHouse(t)
	checkDerivedFields(t, conn, testFlowsTable, testRows)
}

func checkDerivedFields(t *testing.T, conn driver.Conn, table string, testRows []testRow) {
	t.Helper()
	exprs := []string{}
	for _, f := range []string{"direction", "internal.host", "remote.host", "in.role", "out.role", "internal.subnet", "remote.as", "remote.country"} {
		e, ok := query.GroupExpr(f)
		if !ok {
			t.Fatalf("GroupExpr(%s)", f)
		}
		exprs = append(exprs, e)
	}
	rows, err := conn.Query(context.Background(), "SELECT bytes, "+strings.Join(exprs, ", ")+" FROM "+table+" ORDER BY bytes")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var (
			id                       uint64
			dir, inRole, outRole, cc string
			internal, remote         netip.Addr
			label, remoteAS          uint32
		)
		if err := rows.Scan(&id, &dir, &internal, &remote, &inRole, &outRole, &label, &remoteAS, &cc); err != nil {
			t.Fatal(err)
		}
		want := testRows[n]
		n++
		if id != want.id {
			t.Fatalf("row %d has id %d", n, id)
		}
		if dir != want.direction || internal.Unmap() != netip.MustParseAddr(want.internal).Unmap() ||
			remote.Unmap() != netip.MustParseAddr(want.remote).Unmap() {
			t.Errorf("row %d: direction %s, internal %s, remote %s; want %s, %s, %s",
				id, dir, internal.Unmap(), remote.Unmap(), want.direction, want.internal, want.remote)
		}
		t.Logf("row %d: %s in=%s out=%s internal=%s remote=%s label=%d remote.as=%d remote.country=%q",
			id, dir, inRole, outRole, internal.Unmap(), remote.Unmap(), label, remoteAS, cc)
	}
	if n != len(testRows) {
		t.Errorf("read %d rows, want %d", n, len(testRows))
	}
}

func TestClickHouseFilters(t *testing.T) {
	conn := setupClickHouse(t)
	eng := testEngine()
	tests := []struct {
		filter string
		want   []uint64
	}{
		{"", allIDsExcept()},
		{"direction = outbound", []uint64{1, 12, 13, 15}},
		{"direction = inbound", []uint64{2}},
		{"direction = internal", []uint64{3}},
		{"direction = router", []uint64{4, 5, 6, 7, 14}},
		{"direction = transit", []uint64{8}},
		{"direction = ignored", []uint64{9}},
		{"direction = unknown", []uint64{10, 11}},
		{"direction in (outbound, inbound)", []uint64{1, 2, 12, 13, 15}},
		{"direction != router", allIDsExcept(4, 5, 6, 7, 14)},
		{"in.role = router", []uint64{5, 7, 14}},
		{"in.role = unassigned", []uint64{10, 11}},
		{"out.role in (wan, ignore)", []uint64{1, 7, 8, 9, 10, 12, 13, 15}},
		{"internal.host = 10.0.20.15", []uint64{1, 2, 4, 5}},
		{"internal.host = none", []uint64{8, 9, 10, 11, 14}},
		{"internal.host within Accounting", []uint64{1, 2, 4, 5, 12}},
		{"remote.host = 203.0.113.5", []uint64{1, 2}},
		{"remote.host within 10.0.0.0/8", []uint64{3, 4, 5}},
		{"internal.subnet = Accounting", []uint64{1, 2, 4, 5, 12}},
		{"internal.subnet = Office", []uint64{15}},
		{`internal.subnet = "Guest WiFi"`, []uint64{13}},
		{"internal.subnet = none", []uint64{6, 7, 8, 9, 10, 11, 14}},
		{`direction in (outbound, inbound) and internal.subnet != "Guest WiFi"`, []uint64{1, 2, 12, 15}},
		{"direction = inbound and internal.subnet = Accounting", []uint64{2}},
		{"internal.subnet contains count", []uint64{1, 2, 4, 5, 12}},
		{"remote.as = Cloudflare", []uint64{1, 2}},
		{"remote.as = 15169", []uint64{7, 12}},
		{"remote.as contains micro", []uint64{6}},
		{`remote.as contains "'brien \\"`, []uint64{13}},
		{`remote.as = "O'Brien \\ Net"`, []uint64{13}},
		{"remote.as not contains o", allIDsExcept(1, 2, 6, 7, 12, 13)},
		{"remote.country = US", []uint64{1, 2, 7, 12}},
		{"remote.country in (Germany, Ireland)", []uint64{6, 13}},
		{"src.country = none", allIDsExcept(2, 6)},
		{"addr = 10.0.20.15", []uint64{1, 2, 3, 4, 5}},
		{"addr != 10.0.20.15", allIDsExcept(1, 2, 3, 4, 5)},
		{"src.addr within Accounting", []uint64{1, 4, 5, 10, 12}},
		{"src.addr within (10.0.20.0/24, 2001:db8::/32)", []uint64{1, 4, 5, 10, 12}},
		{"src.addr not within 10.0.0.0/8", []uint64{2, 6, 7, 8, 11, 12, 14}},
		{"dst.addr = 2001:4860::8888", []uint64{12}},
		{"src.subnet = Office", []uint64{9, 15}},
		{"src.subnet = Cameras", []uint64{3}},
		{"src.subnet != Cameras", allIDsExcept(3)},
		{"subnet = Cameras", []uint64{3}},
		{"dst.subnet = none", []uint64{1, 2, 6, 7, 8, 9, 10, 12, 13, 14, 15}},
		{"nat.dst.addr = none", allIDsExcept(1, 2)},
		{"nat.dst.addr = 10.0.20.15", []uint64{2}},
		{"service in (dns, https)", []uint64{1, 2, 4, 5, 10, 12}},
		{"service = 22", []uint64{6}},
		{"service >= 8000", []uint64{13}},
		{"port = 53", []uint64{4, 5}},
		{"port != 443", allIDsExcept(1, 2, 10, 12)},
		{"dst.port in (443, 8443) and protocol = tcp", []uint64{1, 10, 13}},
		{"protocol in (icmp, gre)", []uint64{8, 9, 11}},
		{"tcp.flags = syn", []uint64{6}},
		{"tcp.flags contains syn", []uint64{1, 6}},
		{"tcp.flags contains psh+ack", []uint64{1, 2}},
		{"in.if = ether1", []uint64{2, 6, 8}},
		{`in.if = "Main Router/ether1"`, []uint64{2, 6, 8}},
		{"in.if = vlan20", []uint64{12}},
		{"out.if = router", []uint64{4, 6, 14}},
		{"in.if = 7", []uint64{10}},
		{"if contains uplink", []uint64{1, 2, 6, 7, 8, 9, 10, 12, 13, 15}},
		{"if = ether2", []uint64{1, 2, 3, 4, 5, 11, 15}},
		{"device = Branch", []uint64{12}},
		{"device = 192.0.2.1", allIDsExcept(12)},
		{"device contains MAIN", allIDsExcept(12)},
		{"ip.version = 6", []uint64{12}},
		{"ip.version = 4", allIDsExcept(12)},
		{"src.vlan = 20", []uint64{15}},
		{"src.vlan = none", allIDsExcept(15)},
		{"vlan != 20", allIDsExcept(15)},
		{"src.mac = 00:11:22:33:44:55", []uint64{15}},
		{"bytes >= 13", []uint64{13, 14, 15}},
		{"packets > 1", nil},
		{"not (direction = router or direction = unknown) and protocol = tcp", []uint64{1, 2, 3, 13, 15}},
		{"service = sip or (protocol = udp and dst.port >= 10000 and dst.port <= 60000)", []uint64{5}},
	}
	for _, tt := range tests {
		t.Run(tt.filter, func(t *testing.T) {
			sql := compile(t, eng, tt.filter)
			if got := ids(t, conn, sql); !slices.Equal(got, tt.want) {
				t.Errorf("rows = %v, want %v\nWHERE %s\n%v", got, tt.want, sql.Where, sql.Params)
			}
		})
	}
}

// Device 3 derives direction from addresses.
func TestClickHouseDirectionFromAddresses(t *testing.T) {
	conn := setupClickHouse(t)
	checkDerivedFields(t, conn, testAddrFlowsTable, testAddrRows)

	eng := testEngine()
	tests := []struct {
		filter string
		want   []uint64
	}{
		{"direction = outbound", []uint64{1, 10, 11, 12, 15, 16}},
		{"direction = inbound", []uint64{2, 3, 17, 18}},
		{"direction = internal", []uint64{8, 13, 20, 21, 22}},
		{"direction = router", []uint64{4, 5, 6, 7}},
		{"direction = transit", []uint64{9, 19}},
		{"direction = ignored", []uint64{14}},
		{"direction = unknown", nil},
		{"internal.host = 192.168.1.20", []uint64{1, 2, 4, 5, 8, 11, 18, 20}},
		{"remote.host = 203.0.113.5", []uint64{1, 2, 3, 15, 16, 17}},
	}
	for _, tt := range tests {
		t.Run(tt.filter, func(t *testing.T) {
			sql := compile(t, eng, tt.filter)
			if got := idsIn(t, conn, testAddrFlowsTable, sql); !slices.Equal(got, tt.want) {
				t.Errorf("rows = %v, want %v\nWHERE %s\n%v", got, tt.want, sql.Where, sql.Params)
			}
		})
	}
}
