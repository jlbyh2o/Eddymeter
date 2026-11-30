package clickhouse

import (
	"context"
	"database/sql"
	"io/fs"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/pressly/goose/v3"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// openHourlyDB returns connections to a database of its own, migrated, so
// these tests can drop and rebuild the rollup without disturbing tests in
// other packages that share the test database.
func openHourlyDB(t *testing.T) (*sql.DB, driver.Conn) {
	t.Helper()
	ctx := context.Background()
	u, err := url.Parse(testURL(t))
	if err != nil {
		t.Fatal(err)
	}
	name := strings.Trim(u.Path, "/")
	if name == "" {
		name = "default"
	}
	admin, err := Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	name += "_hourly"
	_, err = admin.ExecContext(ctx, "CREATE DATABASE IF NOT EXISTS "+name)
	_ = admin.Close()
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	db, err := Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	conn, err := OpenConn(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	for _, table := range []string{"flows", HourlyTable} {
		if _, err := db.ExecContext(ctx, "TRUNCATE TABLE "+table); err != nil {
			t.Fatal(err)
		}
	}
	return db, conn
}

// hourlyTestRecords returns records over two hours, including two that
// differ only in the columns the rollup drops, so they share a rollup row.
func hourlyTestRecords(base time.Time) []flow.Record {
	rec := func(at time.Duration, src string, srcPort, dstPort uint16, bytes uint64) flow.Record {
		return flow.Record{
			TimeReceived: base.Add(at), DeviceID: 1, InIf: 2, OutIf: 1,
			SrcAddr: netip.MustParseAddr(src), DstAddr: netip.MustParseAddr("203.0.113.5"),
			SrcPort: srcPort, DstPort: dstPort, Protocol: 6, ServicePort: 443, DstAS: 13335, DstCountry: "US",
			Bytes: bytes, Packets: bytes / 100,
		}
	}
	return []flow.Record{
		rec(time.Minute, "10.0.0.1", 50000, 443, 1000),
		rec(59*time.Minute, "10.0.0.1", 50001, 443, 2000), // same rollup row as the first
		rec(30*time.Minute, "10.0.0.2", 50002, 443, 400),
		rec(61*time.Minute, "10.0.0.1", 50003, 443, 800),
	}
}

type hourTotals struct{ bytes, packets, flows uint64 }

// totalsByHour returns sums per hour, from the raw table or the rollup.
func totalsByHour(t *testing.T, conn driver.Conn, rollup bool) map[time.Time]hourTotals {
	t.Helper()
	q := "SELECT toStartOfHour(time_received) AS h, sum(bytes), sum(packets), count() FROM flows GROUP BY h"
	if rollup {
		q = "SELECT hour, sum(bytes), sum(packets), sum(flows) FROM " + HourlyTable + " GROUP BY hour"
	}
	rows, err := conn.Query(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[time.Time]hourTotals{}
	for rows.Next() {
		var (
			h time.Time
			v hourTotals
		)
		if err := rows.Scan(&h, &v.bytes, &v.packets, &v.flows); err != nil {
			t.Fatal(err)
		}
		out[h.UTC()] = v
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func checkRollupMatchesRaw(t *testing.T, conn driver.Conn, wantHours int) {
	t.Helper()
	raw, rolled := totalsByHour(t, conn, false), totalsByHour(t, conn, true)
	if len(raw) != wantHours || len(rolled) != len(raw) {
		t.Fatalf("raw %v, rollup %v; want %d hours", raw, rolled, wantHours)
	}
	for h, v := range raw {
		if rolled[h] != v {
			t.Errorf("hour %v: rollup %+v, raw %+v", h, rolled[h], v)
		}
	}
}

func TestHourlyRollupFollowsInserts(t *testing.T) {
	db, conn := openHourlyDB(t)
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Hour).Add(-3 * time.Hour)
	records := hourlyTestRecords(base)

	ins := NewFlowInserter(conn)
	if err := ins.InsertFlows(ctx, "batch-1", records); err != nil {
		t.Fatal(err)
	}
	// A retried batch is stored once in both tables.
	if err := ins.InsertFlows(ctx, "batch-1", records); err != nil {
		t.Fatal(err)
	}
	checkRollupMatchesRaw(t, conn, 2)

	// Records that differ only in dropped columns share a row once parts
	// are merged.
	if _, err := db.ExecContext(ctx, "OPTIMIZE TABLE "+HourlyTable+" FINAL"); err != nil {
		t.Fatal(err)
	}
	var n uint64
	if err := conn.QueryRow(ctx, "SELECT count() FROM "+HourlyTable).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("rollup rows = %d, want 3", n)
	}
	checkRollupMatchesRaw(t, conn, 2)
}

// The migration fills the rollup from records stored before it existed, and
// running its statements again rebuilds the rollup instead of adding the
// records twice.
func TestHourlyBackfillIsIdempotent(t *testing.T) {
	db, conn := openHourlyDB(t)
	ctx := context.Background()
	fsys, err := fs.Sub(migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.DialectClickHouse, db, fsys)
	if err != nil {
		t.Fatal(err)
	}
	// Go back to before the rollup, store some records, and upgrade.
	if _, err := provider.DownTo(ctx, 4); err != nil {
		t.Fatalf("DownTo: %v", err)
	}
	t.Cleanup(func() { _, _ = provider.Up(context.Background()) })
	base := time.Now().UTC().Truncate(time.Hour).Add(-50 * time.Hour)
	if err := NewFlowInserter(conn).InsertFlows(ctx, "", hourlyTestRecords(base)); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("Up: %v", err)
	}
	checkRollupMatchesRaw(t, conn, 2)

	// Run the migration's statements again, as after an interrupted run.
	text, err := fs.ReadFile(fsys, "00005_flows_hourly.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, _, _ := strings.Cut(string(text), "-- +goose Down")
	var lines []string
	for l := range strings.SplitSeq(up, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "--") {
			lines = append(lines, l)
		}
	}
	for stmt := range strings.SplitSeq(strings.Join(lines, "\n"), ";") {
		if s := strings.TrimSpace(stmt); s != "" {
			if _, err := db.ExecContext(ctx, s); err != nil {
				t.Fatalf("%s: %v", s, err)
			}
		}
	}
	checkRollupMatchesRaw(t, conn, 2)

	// The view is still in place.
	if err := NewFlowInserter(conn).InsertFlows(ctx, "", hourlyTestRecords(base.Add(5*time.Hour))); err != nil {
		t.Fatal(err)
	}
	checkRollupMatchesRaw(t, conn, 4)
}
