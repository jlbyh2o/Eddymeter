package explore_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/jlbyh2o/Eddymeter/internal/explore"
	"github.com/jlbyh2o/Eddymeter/internal/query"
	"github.com/jlbyh2o/Eddymeter/internal/query/querytest"
	chstore "github.com/jlbyh2o/Eddymeter/internal/store/clickhouse"
)

// testRow is one flow record of the test data.
type testRow struct {
	at                  time.Duration // after base
	device, inIf, outIf uint32
	src, dst, natDst    string
	srcPort, dstPort    uint16
	protocol            uint8
	srcAS, dstAS        uint32
	service             uint16
	bytes               uint64
}

// Interfaces in the stand-in dictionary (device 1): 1 ether1 (wan),
// 2 ether2 (lan), 3 bridge-lan (lan), 4 mgmt (ignore), 6 spare (no role).
var testRows = []testRow{
	// Outbound: the internal host is the source.
	{at: time.Minute, device: 1, inIf: 2, outIf: 1, src: "10.0.20.15", dst: "203.0.113.5", srcPort: 52000, dstPort: 443,
		protocol: 6, dstAS: 13335, service: 443, bytes: 1000},
	// Inbound through NAT: the internal host is the post-NAT destination.
	{at: 2 * time.Minute, device: 1, inIf: 1, outIf: 2, src: "203.0.113.5", dst: "198.51.100.7", natDst: "10.0.20.15",
		srcPort: 443, dstPort: 40000, protocol: 6, srcAS: 13335, service: 443, bytes: 3000},
	{at: 2 * time.Minute, device: 1, inIf: 2, outIf: 1, src: "10.0.20.16", dst: "198.51.100.9", srcPort: 50000, dstPort: 80,
		protocol: 6, dstAS: 64500, service: 80, bytes: 500},
	// Internal, router, ignored, and unknown.
	{at: 10 * time.Minute, device: 1, inIf: 2, outIf: 3, src: "10.0.20.15", dst: "10.0.60.5", srcPort: 50001, dstPort: 445,
		protocol: 6, service: 445, bytes: 200},
	{at: 30 * time.Minute, device: 1, inIf: 2, outIf: 0, src: "10.0.20.15", dst: "10.0.20.1", srcPort: 53000, dstPort: 53,
		protocol: 17, service: 53, bytes: 100},
	{at: 5 * time.Minute, device: 1, inIf: 4, outIf: 1, src: "10.0.99.1", dst: "198.51.100.200", protocol: 1, bytes: 7000},
	{at: 59 * time.Minute, device: 1, inIf: 6, outIf: 1, src: "10.0.20.99", dst: "198.51.100.8", protocol: 1, bytes: 50},
	// Outside the range [base, base+1h).
	{at: -time.Second, device: 1, inIf: 2, outIf: 1, src: "10.0.20.15", dst: "203.0.113.5", protocol: 6, bytes: 99999},
	{at: time.Hour, device: 1, inIf: 2, outIf: 1, src: "10.0.20.15", dst: "203.0.113.5", protocol: 6, bytes: 99999},
}

const (
	totalCounted = 1000 + 3000 + 500 + 200 + 100 + 50
	totalAll     = totalCounted + 7000
)

var testSources = query.Sources{
	ASNames: querytest.ASNames{13335: "Cloudflare", 64500: "Example Net"},
	Devices: querytest.Devices{{ID: 1, Name: "Main Router", Addr: netip.MustParseAddr("192.0.2.1")}},
	Labels: querytest.Labels{
		{ID: 12, Name: "Accounting", Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.20.0/24")}},
		{ID: 13, Name: "Office", Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}},
	},
	Countries: query.EmbeddedCountries(),
}

// testDB creates (if needed) a database of its own for these tests, so the
// stand-in dictionaries don't collide with other packages' tests that
// share the test database, and returns its URL.
func testDB(t *testing.T, suffix string) string {
	t.Helper()
	raw := os.Getenv("EDDYMETER_TEST_CLICKHOUSE_URL")
	if raw == "" {
		t.Skip("EDDYMETER_TEST_CLICKHOUSE_URL is not set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.Trim(u.Path, "/")
	if name == "" {
		name = "default"
	}
	name += "_explore" + suffix
	db, err := chstore.Open(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	exec(t, db, "CREATE DATABASE IF NOT EXISTS "+name)
	u.Path = "/" + name
	return u.String()
}

func exec(t *testing.T, db *sql.DB, stmts ...string) {
	t.Helper()
	for _, s := range stmts {
		if _, err := db.ExecContext(context.Background(), s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

// setup returns a connection to a fresh test database with the flows table,
// the test rows, and, if dicts is set, stand-in dictionaries that follow the
// contract in query's Dict constants. base is the start of the test data.
func setup(t *testing.T, suffix string, dicts bool) (driver.Conn, time.Time) {
	t.Helper()
	ctx := context.Background()
	u := testDB(t, suffix)
	db, err := chstore.Open(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := chstore.Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	exec(t, db, "TRUNCATE TABLE flows", "TRUNCATE TABLE flows_hourly")
	conn, err := chstore.OpenConn(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	opts, err := clickhouse.ParseDSN(u)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{query.DictDevices, query.DictInterfaces, query.DictSubnets, query.DictLabels, query.DictASNames} {
		exec(t, db, "DROP DICTIONARY IF EXISTS "+name)
	}
	if dicts {
		createDictionaries(t, db, opts.Auth)
	}
	base := time.Now().UTC().Truncate(time.Hour).Add(-2 * time.Hour)
	insertRows(t, conn, base)
	return conn, base
}

func createDictionaries(t *testing.T, db *sql.DB, auth clickhouse.Auth) {
	t.Helper()
	dict := func(name, columns, key, layout, rows string) {
		src := "src_" + name
		exec(t, db,
			"DROP TABLE IF EXISTS "+src,
			"CREATE TABLE "+src+" ("+columns+") ENGINE = Memory",
			"INSERT INTO "+src+" VALUES "+rows,
			"CREATE DICTIONARY "+name+" ("+columns+") PRIMARY KEY "+key+" "+
				fmt.Sprintf("SOURCE(CLICKHOUSE(TABLE '%s' DB '%s' USER '%s' PASSWORD '%s'))", src, auth.Database, auth.Username, auth.Password)+
				" LAYOUT("+layout+") LIFETIME(0)",
		)
	}
	dict(query.DictDevices, "device_id UInt64, name String DEFAULT '', address IPv6 DEFAULT '::', direction_from String DEFAULT ''",
		"device_id", "HASHED()", "(1, 'Main Router', '::ffff:192.0.2.1', 'interfaces')")
	dict(query.DictInterfaces,
		"device_id UInt32, if_index UInt32, name String DEFAULT '', description String DEFAULT '', role String DEFAULT ''",
		"device_id, if_index", "COMPLEX_KEY_HASHED()",
		"(1, 1, 'ether1', 'ISP Uplink', 'wan'), (1, 2, 'ether2', 'LAN', 'lan'), (1, 3, 'bridge-lan', '', 'lan'), "+
			"(1, 4, 'mgmt', '', 'ignore'), (1, 6, 'spare', '', '')")
	dict(query.DictSubnets, "prefix String, label_id UInt32 DEFAULT 0, scope UInt8 DEFAULT 0", "prefix", "IP_TRIE()",
		"('10.0.0.0/8', 13, 1), ('10.0.20.0/24', 12, 1)")
	dict(query.DictLabels, "label_id UInt64, name String DEFAULT ''", "label_id", "HASHED()", "(12, 'Accounting'), (13, 'Office')")
	dict(query.DictASNames, "asn UInt64, name String DEFAULT ''", "asn", "HASHED()", "(13335, 'Cloudflare'), (64500, 'Example Net')")
}

func insertRows(t *testing.T, conn driver.Conn, base time.Time) {
	t.Helper()
	batch, err := conn.PrepareBatch(context.Background(), "INSERT INTO flows"+
		" (time_received, device_id, in_if, out_if, src_addr, dst_addr, nat_dst_addr,"+
		" src_port, dst_port, protocol, src_as, dst_as, bytes, packets, service_port)")
	if err != nil {
		t.Fatal(err)
	}
	addr := func(s string) netip.Addr {
		if s == "" {
			return netip.IPv6Unspecified()
		}
		return netip.AddrFrom16(netip.MustParseAddr(s).As16())
	}
	for _, r := range testRows {
		err := batch.Append(base.Add(r.at), r.device, r.inIf, r.outIf, addr(r.src), addr(r.dst), addr(r.natDst),
			r.srcPort, r.dstPort, r.protocol, r.srcAS, r.dstAS, r.bytes, uint64(1), r.service)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := batch.Send(); err != nil {
		t.Fatal(err)
	}
}

func newService(conn driver.Conn, base time.Time) *explore.Service {
	return explore.New(explore.Options{
		Conn:    conn,
		Engine:  query.NewEngine(testSources),
		Sources: testSources,
		Now:     func() time.Time { return base.Add(2 * time.Hour) },
	})
}

func filter(t *testing.T, text string) *query.Filter {
	t.Helper()
	res, err := query.NewEngine(testSources).Analyze(context.Background(), text)
	if err != nil || !res.OK() {
		t.Fatalf("Analyze(%q): %v %v", text, err, res.Problems)
	}
	return res.Filter
}

func run(t *testing.T, svc *explore.Service, req explore.Request) *explore.Result {
	t.Helper()
	res, err := svc.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	// Lists are never null in JSON.
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"times", "rows", "notices", "unknown_devices"} {
		if strings.Contains(string(b), `"`+key+`":null`) {
			t.Fatalf("%s is null: %s", key, b)
		}
	}
	return res
}

func sum(xs []float64) float64 {
	s := 0.0
	for _, x := range xs {
		s += x
	}
	return s
}

func labels(res *explore.Result) []string {
	var out []string
	for _, r := range res.Rows {
		var parts []string
		for _, v := range r.Values {
			parts = append(parts, v.Label)
		}
		out = append(out, fmt.Sprintf("%s=%d", strings.Join(parts, "|"), r.Bytes))
	}
	if res.Other != nil {
		out = append(out, fmt.Sprintf("Other=%d", res.Other.Bytes))
	}
	return out
}

func TestReports(t *testing.T) {
	conn, base := setup(t, "", true)
	svc := newService(conn, base)
	hour := explore.Request{From: base, To: base.Add(time.Hour), Metric: explore.MetricBytes}

	t.Run("total counts each record once, without ignored interfaces", func(t *testing.T) {
		res := run(t, svc, hour)
		if res.Total.Bytes != totalCounted || len(res.Rows) != 1 || res.Rows[0].Bytes != totalCounted || res.Other != nil {
			t.Fatalf("total %d, rows %v", res.Total.Bytes, labels(res))
		}
		if res.Step != 60 || len(res.Times) != 60 || res.Times[0] != base.UnixMilli() {
			t.Fatalf("step %d, %d times, first %d", res.Step, len(res.Times), res.Times[0])
		}
		if s := sum(res.Rows[0].Series); s != totalCounted {
			t.Fatalf("series sums to %v", s)
		}
		if res.Rows[0].Series[2] != 3500 {
			t.Fatalf("bucket 2 = %v, want 3500", res.Rows[0].Series[2])
		}
		if len(res.UnknownDevices) != 1 || res.UnknownDevices[0].Name != "Main Router" {
			t.Fatalf("unknown devices %v", res.UnknownDevices)
		}
	})

	t.Run("include ignored counts every record", func(t *testing.T) {
		req := hour
		req.IncludeIgnored = true
		if res := run(t, svc, req); res.Total.Bytes != totalAll {
			t.Fatalf("total %d, want %d", res.Total.Bytes, totalAll)
		}
		req.GroupBy = []string{"direction"}
		res := run(t, svc, req)
		got := strings.Join(labels(res), " ")
		if want := "Ignored=7000 Inbound=3000 Outbound=1500 Internal=200 Router=100 Unknown=50"; got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	})

	t.Run("group by direction", func(t *testing.T) {
		req := hour
		req.GroupBy = []string{"direction"}
		res := run(t, svc, req)
		got := strings.Join(labels(res), " ")
		if want := "Inbound=3000 Outbound=1500 Internal=200 Router=100 Unknown=50"; got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
		r := res.Rows[0]
		if math.Abs(r.Percent-3000.0/totalCounted*100) > 1e-9 || r.Values[0].Filter != "direction = inbound" ||
			r.Values[0].Exclude != "direction != inbound" {
			t.Fatalf("row %+v", r)
		}
		if len(res.Notices) != 1 || res.Notices[0].Code != explore.NoticeUnknownRoles {
			t.Fatalf("notices %v", res.Notices)
		}
	})

	t.Run("internet usage by internal host, with NAT and Other", func(t *testing.T) {
		req := hour
		req.Filter = filter(t, "direction in (outbound, inbound)")
		req.GroupBy = []string{"internal.host"}
		req.Limit = 1
		res := run(t, svc, req)
		got := strings.Join(labels(res), " ")
		if want := "10.0.20.15 (Accounting)=4000 Other=500"; got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
		v := res.Rows[0].Values[0]
		if v.Value != "10.0.20.15" || v.Name != "Accounting" || v.Filter != "internal.host = 10.0.20.15" {
			t.Fatalf("value %+v", v)
		}
		if s := res.Rows[0].Series; s[1] != 1000 || s[2] != 3000 || sum(s) != 4000 {
			t.Fatalf("series %v", s)
		}
		if s := res.Other.Series; s[2] != 500 || sum(s) != 500 {
			t.Fatalf("other series %v", s)
		}
		if res.Total.Bytes != 4500 || math.Abs(res.Other.Percent-500.0/4500*100) > 1e-9 {
			t.Fatalf("total %d, other %+v", res.Total.Bytes, res.Other)
		}
	})

	t.Run("several dimensions and names", func(t *testing.T) {
		req := hour
		req.Filter = filter(t, `remote.as = "Cloudflare"`)
		req.GroupBy = []string{"remote.as", "service", "direction"}
		res := run(t, svc, req)
		got := strings.Join(labels(res), " ")
		if want := "AS13335 Cloudflare|443 (HTTPS)|Inbound=3000 AS13335 Cloudflare|443 (HTTPS)|Outbound=1000"; got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
		if s := res.Rows[1].Series; s[1] != 1000 || sum(s) != 1000 {
			t.Fatalf("series %v", s)
		}
	})

	t.Run("interfaces and devices", func(t *testing.T) {
		req := hour
		req.GroupBy = []string{"in.if", "device"}
		res := run(t, svc, req)
		got := strings.Join(labels(res), " ")
		if want := "ifIndex 1|Main Router=3000 ifIndex 2|Main Router=1800 ifIndex 6|Main Router=50"; got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
		if f := res.Rows[0].Values[0].Filter; f != "in.if = 1" {
			t.Fatalf("filter %q", f)
		}
		if f := res.Rows[0].Values[1].Filter; f != `device = "Main Router"` {
			t.Fatalf("filter %q", f)
		}
	})

	t.Run("bits per second", func(t *testing.T) {
		req := hour
		req.Metric = explore.MetricBPS
		res := run(t, svc, req)
		if want := float64(totalCounted) * 8 / 3600; math.Abs(res.Total.Value-want) > 1e-9 {
			t.Fatalf("total %v, want %v", res.Total.Value, want)
		}
		if got := res.Rows[0].Series[2]; got != 3500*8/60.0 {
			t.Fatalf("bucket 2 = %v", got)
		}
	})

	t.Run("packets and flows", func(t *testing.T) {
		req := hour
		req.Metric = explore.MetricFlows
		req.GroupBy = []string{"protocol"}
		res := run(t, svc, req)
		if res.Rows[0].Values[0].Label != "TCP" || res.Rows[0].Value != 4 || res.Rows[1].Values[0].Label != "ICMP" {
			t.Fatalf("rows %+v", res.Rows)
		}
	})

	t.Run("a partial range rounds buckets", func(t *testing.T) {
		req := hour
		req.From = base.Add(90 * time.Second)
		req.Metric = explore.MetricBPS
		res := run(t, svc, req)
		// The first bucket starts at base+1m and covers 30 s of the range.
		if res.Times[0] != base.Add(time.Minute).UnixMilli() || res.Rows[0].Series[0] != 0 {
			t.Fatalf("times[0] %d, series %v", res.Times[0], res.Rows[0].Series[:3])
		}
	})

	t.Run("values are parameters", func(t *testing.T) {
		req := hour
		req.Filter = filter(t, `remote.as contains "x' OR 1=1 --\\" or remote.as contains "example"`)
		req.GroupBy = []string{"remote.as"}
		got := strings.Join(labels(run(t, svc, req)), " ")
		if want := "AS64500 Example Net=500"; got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	})

	t.Run("limits", func(t *testing.T) {
		tight := explore.New(explore.Options{
			Conn: conn, Engine: query.NewEngine(testSources), Sources: testSources,
			Now:    func() time.Time { return base.Add(2 * time.Hour) },
			Limits: explore.Limits{MaxRowsToGroupBy: 1},
		})
		req := hour
		req.GroupBy = []string{"src.addr"}
		if _, err := tight.Run(context.Background(), req); !errors.Is(err, explore.ErrTooManyGroups) {
			t.Fatalf("err = %v, want ErrTooManyGroups", err)
		}
	})
}

func TestRequestValidation(t *testing.T) {
	conn, base := setup(t, "", true)
	svc := newService(conn, base)
	ok := explore.Request{From: base, To: base.Add(time.Hour)}
	for name, mod := range map[string]func(*explore.Request){
		"metric":  func(r *explore.Request) { r.Metric = "watts" },
		"limit":   func(r *explore.Request) { r.Limit = explore.MaxLimit + 1 },
		"range":   func(r *explore.Request) { r.From, r.To = r.To, r.From },
		"future":  func(r *explore.Request) { r.From, r.To = base.Add(3*time.Hour), base.Add(4*time.Hour) },
		"too old": func(r *explore.Request) { r.From, r.To = base.Add(-400*24*time.Hour), base.Add(-390*24*time.Hour) },
		"too old for raw fields": func(r *explore.Request) {
			r.From, r.To, r.GroupBy = base.Add(-100*24*time.Hour), base.Add(-90*24*time.Hour), []string{"src.port"}
		},
		"group":     func(r *explore.Request) { r.GroupBy = []string{"bytes"} },
		"either":    func(r *explore.Request) { r.GroupBy = []string{"addr"} },
		"twice":     func(r *explore.Request) { r.GroupBy = []string{"service", "SERVICE"} },
		"too many":  func(r *explore.Request) { r.GroupBy = []string{"service", "protocol", "device", "direction", "in.if"} },
		"no fields": func(r *explore.Request) { r.GroupBy = []string{"nope"} },
	} {
		t.Run(name, func(t *testing.T) {
			req := ok
			mod(&req)
			_, err := svc.Run(context.Background(), req)
			var rerr *explore.RequestError
			if !errors.As(err, &rerr) {
				t.Fatalf("err = %v, want a RequestError", err)
			}
		})
	}

	t.Run("filter errors", func(t *testing.T) {
		req := ok
		req.Filter = &query.Filter{Expr: &query.Cmp{Field: "src.port", Op: query.OpEq,
			Values: []query.Value{{Kind: query.KindNum, Num: 70000}}}}
		_, err := svc.Run(context.Background(), req)
		var perr *query.ProblemsError
		if !errors.As(err, &perr) {
			t.Fatalf("err = %v, want a ProblemsError", err)
		}
	})

	t.Run("a range older than raw retention is clamped for raw-only fields", func(t *testing.T) {
		req := ok
		req.From = base.Add(-40 * 24 * time.Hour)
		req.GroupBy = []string{"src.port"}
		res := run(t, svc, req)
		if res.Notices[0].Code != explore.NoticeRangeClamped || !res.From.Equal(base.Add(2*time.Hour-30*24*time.Hour)) ||
			res.Resolution != explore.ResolutionRaw || !strings.Contains(res.Notices[0].Message, "Source port") {
			t.Fatalf("from %v, resolution %s, notices %v", res.From, res.Resolution, res.Notices)
		}
		if res.Step != 3*3600 {
			t.Fatalf("step %d", res.Step)
		}
	})
}

// Before the name dictionaries exist, reports run as if they were empty:
// every interface is unassigned, so traffic is router or unknown and every
// record is counted, and nothing has a subnet label or a name.
func TestReportsWithoutDictionaries(t *testing.T) {
	conn, base := setup(t, "_nodict", false)
	svc := newService(conn, base)
	req := explore.Request{From: base, To: base.Add(time.Hour), Metric: explore.MetricBytes, GroupBy: []string{"direction"}}
	res := run(t, svc, req)
	if got, want := strings.Join(labels(res), " "), "Unknown=11750 Router=100"; got != want || res.Total.Bytes != totalAll {
		t.Fatalf("got %s (total %d), want %s", got, res.Total.Bytes, want)
	}
	if len(res.Notices) != 1 || res.Notices[0].Code != explore.NoticeRolesUnavailable || len(res.UnknownDevices) != 0 {
		t.Fatalf("notices %v, unknown devices %v", res.Notices, res.UnknownDevices)
	}

	req.GroupBy = []string{"internal.host", "src.subnet"}
	res = run(t, svc, req)
	if got, want := strings.Join(labels(res), " "), "(none)|(no label)=11850"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if len(res.Notices) != 2 || res.Notices[1].Code != explore.NoticeNamesUnavailable {
		t.Fatalf("notices %v", res.Notices)
	}

	req.GroupBy = nil
	req.Filter = filter(t, `remote.as contains "cloud" or src.subnet = Accounting`)
	if res := run(t, svc, req); res.Total.Bytes != 0 {
		t.Fatalf("total %d", res.Total.Bytes)
	}
}

func TestStepFor(t *testing.T) {
	for _, c := range []struct {
		d, want time.Duration
	}{
		{15 * time.Minute, time.Minute},
		{time.Hour, time.Minute},
		{24 * time.Hour, 5 * time.Minute},
		{7 * 24 * time.Hour, time.Hour},
		{30 * 24 * time.Hour, 3 * time.Hour},
		{365 * 24 * time.Hour, 48 * time.Hour},
		{10000 * 24 * time.Hour, 7 * 24 * time.Hour},
	} {
		if got := explore.StepFor(c.d); got != c.want {
			t.Errorf("StepFor(%v) = %v, want %v", c.d, got, c.want)
		}
	}
}
