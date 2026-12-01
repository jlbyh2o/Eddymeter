package namesync_test

import (
	"context"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/jlbyh2o/Eddymeter/internal/namesync"
	"github.com/jlbyh2o/Eddymeter/internal/query"
	"github.com/jlbyh2o/Eddymeter/internal/query/querytest"
	chstore "github.com/jlbyh2o/Eddymeter/internal/store/clickhouse"
)

// source is a Watch whose rows a test can change.
type source[T any] struct {
	mu      sync.Mutex
	rows    []T
	changed chan struct{}
}

func newSource[T any](rows ...T) *source[T] {
	return &source[T]{rows: rows, changed: make(chan struct{})}
}

func (s *source[T]) watch() ([]T, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.rows), s.changed
}

func (s *source[T]) set(rows ...T) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = rows
	close(s.changed)
	s.changed = make(chan struct{})
}

// testDatabase is the database these tests use, next to the test database
// named in EDDYMETER_TEST_CLICKHOUSE_URL. The tests in package query
// create stand-in dictionaries with the same names, so sharing a database
// with them would race.
const testDatabaseSuffix = "_namesync"

// setupClickHouse creates and migrates this package's test database and
// returns a connection to it and the options it was opened with.
func setupClickHouse(t *testing.T) (driver.Conn, *clickhouse.Options) {
	t.Helper()
	raw := os.Getenv("EDDYMETER_TEST_CLICKHOUSE_URL")
	if raw == "" {
		t.Skip("EDDYMETER_TEST_CLICKHOUSE_URL is not set")
	}
	ctx := context.Background()
	base, err := chstore.OpenConn(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = base.Close() }()
	var db string
	if err := base.QueryRow(ctx, "SELECT currentDatabase()").Scan(&db); err != nil {
		t.Fatal(err)
	}
	db += testDatabaseSuffix
	if err := base.Exec(ctx, "CREATE DATABASE IF NOT EXISTS "+db); err != nil {
		t.Fatal(err)
	}

	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + db
	sqlDB, err := chstore.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sqlDB.Close() }()
	if _, err := chstore.Migrate(ctx, sqlDB); err != nil {
		t.Fatal(err)
	}
	conn, err := chstore.OpenConn(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	opts, err := clickhouse.ParseDSN(u.String())
	if err != nil {
		t.Fatal(err)
	}
	return conn, opts
}

// testSources holds the names the tests start with.
type testSources struct {
	devices *source[namesync.Device]
	ifaces  *source[namesync.Interface]
	subnets *source[namesync.Subnet]
	labels  *source[namesync.Label]
	as      *source[namesync.AS]
}

func newTestSources() *testSources {
	p := netip.MustParsePrefix
	return &testSources{
		devices: newSource(
			namesync.Device{ID: 1, Name: "Main Router", Addr: netip.MustParseAddr("192.0.2.1"), DirectionFrom: "interfaces"},
			namesync.Device{ID: 2, Name: "Branch", Addr: netip.MustParseAddr("2001:db8::1"), DirectionFrom: "addresses"},
		),
		ifaces: newSource(
			namesync.Interface{DeviceID: 1, IfIndex: 1, Name: "ether1", Description: "ISP Uplink", Role: "wan"},
			namesync.Interface{DeviceID: 1, IfIndex: 2, Name: "ether2", Description: "LAN", Role: "lan"},
			namesync.Interface{DeviceID: 1, IfIndex: 4, Name: "mgmt", Role: "ignore"},
			namesync.Interface{DeviceID: 1, IfIndex: 6, Name: "spare"},
			namesync.Interface{DeviceID: 2, IfIndex: 1, Name: "ether1", Role: "wan"},
			namesync.Interface{DeviceID: 2, IfIndex: 5, Name: "vlan20", Role: "lan"},
		),
		subnets: newSource(
			namesync.Subnet{Prefix: p("10.0.0.0/8"), LabelID: 13},
			namesync.Subnet{Prefix: p("10.0.20.0/24"), LabelID: 12, Internal: true},
			namesync.Subnet{Prefix: p("2001:db8::/32"), LabelID: 13},
			namesync.Subnet{Prefix: p("2001:db8:20::/48"), LabelID: 12, Internal: true},
			// IPv4-mapped input is stored as IPv4.
			namesync.Subnet{Prefix: p("::ffff:10.0.50.0/120"), LabelID: 14},
		),
		labels: newSource(
			namesync.Label{ID: 12, Name: "Accounting"},
			namesync.Label{ID: 13, Name: "Office"},
			namesync.Label{ID: 14, Name: "Guest WiFi"},
		),
		as: newSource(
			namesync.AS{Number: 13335, Name: "Cloudflare"},
			namesync.AS{Number: 15169, Name: "Google"},
			namesync.AS{Number: 64500, Name: `O'Brien \ Net`},
		),
	}
}

// runSyncer runs a Syncer until stop is called or the test ends, and waits
// for its first sync of every dictionary.
func runSyncer(t *testing.T, conn driver.Conn, opts *clickhouse.Options, src *testSources) (s *namesync.Syncer, stop func()) {
	t.Helper()
	s = namesync.New(namesync.Options{
		Conn:     conn,
		Username: opts.Auth.Username,
		Password: opts.Auth.Password,
		Sources: namesync.Sources{
			Devices: src.devices.watch, Interfaces: src.ifaces.watch, Subnets: src.subnets.watch,
			Labels: src.labels.watch, ASNames: src.as.watch,
		},
		Logger:   slog.New(slog.DiscardHandler),
		Debounce: 10 * time.Millisecond,
		RetryMin: 10 * time.Millisecond,
		RetryMax: 100 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	stop = sync.OnceFunc(func() {
		cancel()
		<-done
	})
	t.Cleanup(stop)
	waitSynced(t, s, time.Time{})
	return s, stop
}

// waitSynced waits until the dictionaries (all if none are given) have
// synced after since.
func waitSynced(t *testing.T, s *namesync.Syncer, since time.Time, dicts ...string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		done := true
		for _, st := range s.Status() {
			if len(dicts) > 0 && !slices.Contains(dicts, st.Dictionary) {
				continue
			}
			if !st.SyncedAt.After(since) {
				done = false
				if time.Now().After(deadline) {
					t.Fatalf("%s not synced: %+v", st.Dictionary, st)
				}
			}
		}
		if done {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// lookup runs a query that returns one string.
func lookup(t *testing.T, conn driver.Conn, q string) string {
	t.Helper()
	var out string
	if err := conn.QueryRow(context.Background(), "SELECT toString("+q+")").Scan(&out); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return out
}

func checkLookups(t *testing.T, conn driver.Conn, want map[string]string) {
	t.Helper()
	keys := slices.Sorted(func(yield func(string) bool) {
		for k := range want {
			if !yield(k) {
				return
			}
		}
	})
	for _, q := range keys {
		if got := lookup(t, conn, q); got != want[q] {
			t.Errorf("%s = %q, want %q", q, got, want[q])
		}
	}
}

func subnetOf(addr string) string {
	return "dictGetUInt32('dict_subnets', 'label_id', toIPv6('" + addr + "'))"
}

func TestClickHouseDictionaries(t *testing.T) {
	conn, opts := setupClickHouse(t)
	src := newTestSources()
	s, stop := runSyncer(t, conn, opts, src)

	checkLookups(t, conn, map[string]string{
		"dictGetString('dict_devices', 'name', toUInt64(1))":                "Main Router",
		"dictGetString('dict_devices', 'name', toUInt64(3))":                "",
		"dictGetString('dict_devices', 'direction_from', toUInt64(1))":      "interfaces",
		"dictGetString('dict_devices', 'direction_from', toUInt64(2))":      "addresses",
		"dictGetString('dict_devices', 'direction_from', toUInt64(3))":      "",
		"dictGetIPv6('dict_devices', 'address', toUInt64(1))":               "::ffff:192.0.2.1",
		"dictGetIPv6('dict_devices', 'address', toUInt64(2))":               "2001:db8::1",
		"dictGetIPv6('dict_devices', 'address', toUInt64(3))":               "::",
		"dictGetUInt8('dict_subnets', 'scope', toIPv6('::ffff:10.0.20.5'))": "1",
		"dictGetUInt8('dict_subnets', 'scope', toIPv6('::ffff:10.1.2.3'))":  "2",
		"dictGetUInt8('dict_subnets', 'scope', toIPv6('::ffff:11.0.0.1'))":  "0",
		// The built-in internal networks, unless a label has the same one
		// (10.0.0.0/8 above).
		"dictGetUInt8('dict_subnets', 'scope', toIPv6('::ffff:192.168.5.5'))":                                        "1",
		"dictGetUInt8('dict_subnets', 'scope', toIPv6('ff02::fb'))":                                                  "1",
		subnetOf("::ffff:192.168.5.5"):                                                                               "0",
		"dictGetString('dict_interfaces', 'name', (toUInt32(1), toUInt32(1)))":                                       "ether1",
		"dictGetString('dict_interfaces', 'description', (toUInt32(1), toUInt32(1)))":                                "ISP Uplink",
		"dictGetString('dict_interfaces', 'role', (toUInt32(1), toUInt32(4)))":                                       "ignore",
		"dictGetString('dict_interfaces', 'role', (toUInt32(1), toUInt32(6)))":                                       "",
		"dictGetString('dict_interfaces', 'role', (toUInt32(1), toUInt32(9)))":                                       "",
		"dictGetString('dict_labels', 'name', toUInt64(12))":                                                         "Accounting",
		"dictGetString('dict_as_names', 'name', toUInt64(64500))":                                                    `O'Brien \ Net`,
		"dictGetString('dict_as_names', 'name', toUInt64(1))":                                                        "",
		subnetOf("::ffff:10.0.20.5"):                                                                                 "12", // longest prefix wins
		subnetOf("::ffff:10.1.2.3"):                                                                                  "13",
		subnetOf("::ffff:10.0.50.9"):                                                                                 "14", // from the IPv4-mapped prefix
		subnetOf("::ffff:11.0.0.1"):                                                                                  "0",
		subnetOf("2001:db8:20::1"):                                                                                   "12",
		subnetOf("2001:db8:1::1"):                                                                                    "13",
		subnetOf("2001:db9::1"):                                                                                      "0",
		"dictGetUInt32('dict_subnets', 'label_id', toIPv4('10.0.20.5'))":                                             "12",
		"(SELECT count() FROM system.dictionaries WHERE database = currentDatabase() AND startsWith(name, 'dict_'))": "5",
	})

	// The password is in the dictionary's source but hidden from SHOW CREATE.
	if opts.Auth.Password != "" {
		var create string
		if err := conn.QueryRow(context.Background(), "SHOW CREATE DICTIONARY dict_devices").Scan(&create); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(create, "PASSWORD '"+opts.Auth.Password+"'") || !strings.Contains(create, "[HIDDEN]") {
			t.Errorf("SHOW CREATE shows the password: %s", create)
		}
	}

	// Renames and removals reach the dictionaries.
	before := time.Now()
	src.devices.set(namesync.Device{ID: 1, Name: "Core"})
	src.ifaces.set(namesync.Interface{DeviceID: 1, IfIndex: 1, Name: "ether1", Description: "Fiber", Role: "wan"})
	src.subnets.set(
		namesync.Subnet{Prefix: netip.MustParsePrefix("10.0.0.0/8"), LabelID: 13},
		namesync.Subnet{Prefix: netip.MustParsePrefix("10.0.20.0/24"), LabelID: 12},
	)
	src.labels.set(namesync.Label{ID: 12, Name: "Finance"}, namesync.Label{ID: 13, Name: "Office"})
	src.as.set(namesync.AS{Number: 13335, Name: "Cloudflare, Inc."})
	waitSynced(t, s, before)

	checkLookups(t, conn, map[string]string{
		"dictGetString('dict_devices', 'name', toUInt64(1))":                          "Core",
		"dictGetString('dict_devices', 'name', toUInt64(2))":                          "",
		"dictGetString('dict_interfaces', 'description', (toUInt32(1), toUInt32(1)))": "Fiber",
		"dictGetString('dict_interfaces', 'role', (toUInt32(1), toUInt32(2)))":        "",
		"dictGetString('dict_labels', 'name', toUInt64(12))":                          "Finance",
		"dictGetString('dict_labels', 'name', toUInt64(14))":                          "",
		"dictGetString('dict_as_names', 'name', toUInt64(13335))":                     "Cloudflare, Inc.",
		"dictGetString('dict_as_names', 'name', toUInt64(64500))":                     "",
		subnetOf("::ffff:10.0.50.9"):                                                  "13", // the /24 is gone; the /8 matches
		subnetOf("2001:db8:20::1"):                                                    "0",
	})
	for _, st := range s.Status() {
		if st.Error != "" {
			t.Errorf("status %+v", st)
		}
	}

	// A restart recreates the dictionaries and keeps the names.
	stop()
	runSyncer(t, conn, opts, src)
	if got := lookup(t, conn, "dictGetString('dict_devices', 'name', toUInt64(1))"); got != "Core" {
		t.Errorf("after restart: %q", got)
	}
}

// flowRow is one test flow; its ID is stored in bytes.
type flowRow struct {
	id                  uint64
	device, inIf, outIf uint32
	src, dst            string
	srcAS, dstAS        uint32
}

var flowRows = []flowRow{
	{id: 1, device: 1, inIf: 2, outIf: 1, src: "10.0.20.15", dst: "203.0.113.5", dstAS: 13335},
	{id: 2, device: 1, inIf: 1, outIf: 2, src: "203.0.113.5", dst: "10.0.20.15", srcAS: 13335},
	{id: 3, device: 1, inIf: 2, outIf: 1, src: "10.0.30.7", dst: "198.51.100.77", dstAS: 15169},
	{id: 4, device: 2, inIf: 5, outIf: 1, src: "2001:db8:20::10", dst: "2001:4860::8888", dstAS: 15169},
	{id: 5, device: 1, inIf: 4, outIf: 1, src: "10.0.20.16", dst: "198.51.100.200", dstAS: 13335},
	{id: 6, device: 1, inIf: 2, outIf: 2, src: "10.0.20.16", dst: "10.0.50.3"},
}

func insertFlows(t *testing.T, conn driver.Conn) {
	t.Helper()
	ctx := context.Background()
	if err := conn.Exec(ctx, "TRUNCATE TABLE flows"); err != nil {
		t.Fatal(err)
	}
	batch, err := conn.PrepareBatch(ctx, "INSERT INTO flows (time_received, device_id, in_if, out_if, src_addr, dst_addr, src_as, dst_as, bytes, packets)")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, r := range flowRows {
		src := netip.AddrFrom16(netip.MustParseAddr(r.src).As16())
		dst := netip.AddrFrom16(netip.MustParseAddr(r.dst).As16())
		if err := batch.Append(now, r.device, r.inIf, r.outIf, src, dst, r.srcAS, r.dstAS, r.id, uint64(1)); err != nil {
			t.Fatal(err)
		}
	}
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
}

// matching compiles a filter and returns the IDs of the flows it matches.
func matching(t *testing.T, conn driver.Conn, eng *query.Engine, filter string) []uint64 {
	t.Helper()
	ctx := context.Background()
	res, err := eng.Analyze(ctx, filter)
	if err != nil || !res.OK() {
		t.Fatalf("Analyze(%q): %v %v", filter, err, res.Problems)
	}
	compiled, err := eng.Compile(ctx, res.Filter)
	if err != nil {
		t.Fatalf("Compile(%q): %v", filter, err)
	}
	rows, err := conn.Query(clickhouse.Context(ctx, clickhouse.WithParameters(compiled.Params)),
		"SELECT bytes FROM flows WHERE "+compiled.Where+" ORDER BY bytes")
	if err != nil {
		t.Fatalf("%s: %v", compiled.Where, err)
	}
	defer rows.Close()
	var ids []uint64
	for rows.Next() {
		var id uint64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return ids
}

// The query engine's compiled SQL works against the synced dictionaries,
// and renames change the results for flows stored earlier.
func TestClickHouseQueriesUseSyncedNames(t *testing.T) {
	conn, opts := setupClickHouse(t)
	src := newTestSources()
	s, _ := runSyncer(t, conn, opts, src)
	insertFlows(t, conn)

	eng := query.NewEngine(query.Sources{
		ASNames: querytest.ASNames{13335: "Cloudflare", 15169: "Google"},
		Labels: querytest.Labels{
			{ID: 12, Name: "Accounting", Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.20.0/24")}},
			{ID: 13, Name: "Office", Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}},
		},
	})
	tests := []struct {
		filter string
		want   []uint64
	}{
		{`src.subnet = "Accounting"`, []uint64{1, 4, 5, 6}}, // IPv4 and IPv6 networks
		{`src.subnet = Office`, []uint64{3}},
		{`direction = outbound`, []uint64{1, 3, 4}},
		{`direction = inbound`, []uint64{2}},
		{`direction = ignored`, []uint64{5}},
		{`direction = internal`, []uint64{6}},
		{`internal.host = 10.0.20.15`, []uint64{1, 2}},
		{`internal.subnet = Accounting`, []uint64{1, 2, 4, 6}},
		{`remote.as contains "cloud"`, []uint64{1, 2}},
		{`remote.as contains "goog"`, []uint64{3, 4}},
	}
	for _, tc := range tests {
		if got := matching(t, conn, eng, tc.filter); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.filter, got, tc.want)
		}
	}

	// Renaming an AS and changing an interface's role apply to the flows
	// already stored.
	before := time.Now()
	src.as.set(namesync.AS{Number: 13335, Name: "Edge Networks"}, namesync.AS{Number: 15169, Name: "Google"})
	ifaces, _ := src.ifaces.watch()
	for i := range ifaces {
		if ifaces[i].DeviceID == 1 && ifaces[i].IfIndex == 4 {
			ifaces[i].Role = "lan"
		}
	}
	src.ifaces.set(ifaces...)
	waitSynced(t, s, before, query.DictASNames, query.DictInterfaces)
	for _, tc := range []struct {
		filter string
		want   []uint64
	}{
		{`remote.as contains "cloud"`, nil},
		{`remote.as contains "edge"`, []uint64{1, 2, 5}},
		{`direction = outbound`, []uint64{1, 3, 4, 5}},
	} {
		if got := matching(t, conn, eng, tc.filter); !slices.Equal(got, tc.want) {
			t.Errorf("after the changes, %s: %v, want %v", tc.filter, got, tc.want)
		}
	}
}
