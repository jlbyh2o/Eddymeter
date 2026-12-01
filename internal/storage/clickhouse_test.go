package storage

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/store/clickhouse"
)

func TestDays(t *testing.T) {
	today := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	now := today.Add(6 * time.Hour)
	d := func(offset int, first time.Duration) time.Time { return today.AddDate(0, 0, offset).Add(first) }
	partitions := []partition{
		{day: d(0, 0), bytes: 50, first: d(0, 0), last: d(0, 5*time.Hour)},
		{day: d(-9, 0), bytes: 900, first: d(-9, 2*time.Hour), last: d(-9, 24*time.Hour-time.Second)}, // outside the window
		{day: d(-1, 0), bytes: 100, first: d(-1, 59*time.Minute), last: d(-1, 23*time.Hour)},
		{day: d(-2, 0), bytes: 70, first: d(-2, 61*time.Minute), last: d(-2, 24*time.Hour-time.Second)}, // started late
		{day: d(-3, 0), bytes: 60, first: d(-3, 0), last: d(-3, 22*time.Hour)},                          // stopped early
	}
	hourlyRows := map[string]uint64{"2026-11-27": 2, "2026-11-28": 3, "2026-11-29": 4, "2026-11-30": 1}
	hourly := TableUsage{Bytes: 1000, Rows: 100} // 10 bytes per row

	got, sample := days(partitions, hourlyRows, hourly, today, now)
	want := []Day{
		{Date: "2026-11-27", FlowBytes: 60, HourlyBytes: 20, Complete: false},
		{Date: "2026-11-28", FlowBytes: 70, HourlyBytes: 30, Complete: false},
		{Date: "2026-11-29", FlowBytes: 100, HourlyBytes: 40, Complete: true},
		{Date: "2026-11-30", FlowBytes: 50, HourlyBytes: 10, Complete: false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("days = %+v, want %+v", got, want)
	}
	wantSample := Sample{FlowBytes: 1180, HourlyBytes: 100, Span: 9*24*time.Hour + 4*time.Hour}
	if sample != wantSample {
		t.Errorf("sample = %+v, want %+v", sample, wantSample)
	}

	if !anyComplete(partitions, d(-7, 0), today) || anyComplete(partitions[:1], d(-7, 0), today) {
		t.Error("anyComplete is wrong")
	}

	got, sample = days(nil, nil, TableUsage{}, today, now)
	if got != nil || sample != (Sample{}) {
		t.Errorf("without data: days = %v, sample = %+v", got, sample)
	}
}

// openTestDB returns a connection to a migrated database of its own, so
// these tests can empty the flow tables without disturbing tests in other
// packages that share the test database. It skips the test if
// FLOWALYZER_TEST_CLICKHOUSE_URL is not set.
func openTestDB(t *testing.T) *sql.DB {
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
	admin, err := clickhouse.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	name += "_storage"
	_, err = admin.ExecContext(ctx, "CREATE DATABASE IF NOT EXISTS "+name)
	_ = admin.Close()
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	db, err := clickhouse.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := clickhouse.Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	for _, table := range []string{flowsTable, hourlyTable} {
		if _, err := db.ExecContext(ctx, "TRUNCATE TABLE "+table); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// insertMinutes inserts one flow per minute from start, for n minutes.
// Flows of the same hour share a key in the hourly rollup; extraBytes
// makes an insert differ from an earlier one, which would otherwise be
// deduplicated.
func insertMinutes(t *testing.T, db *sql.DB, start time.Time, n int, extraBytes int) {
	t.Helper()
	_, err := db.ExecContext(context.Background(), `
		INSERT INTO flows (time_received, flow_start, flow_end, device_id, in_if, out_if,
			src_addr, dst_addr, src_port, dst_port, protocol, bytes, packets)
		SELECT toDateTime(?, 'UTC') + number * 60 AS t, t, t, 1, 2, 1,
			toIPv6('::ffff:192.0.2.1'), toIPv6('::ffff:198.51.100.7'), 40000 + number % 1000, 443, 6,
			1000 + number + ?, 1 + number % 7
		FROM numbers(?)`, start.Unix(), extraBytes, n)
	if err != nil {
		t.Fatal(err)
	}
}

func TestReadClickHouse(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	// Without flows.
	empty, err := ReadClickHouse(ctx, db, time.Now())
	if err != nil {
		t.Fatalf("ReadClickHouse: %v", err)
	}
	if empty.Flows != (TableUsage{}) || empty.Hourly != (TableUsage{}) || len(empty.Days) != 0 ||
		empty.Sample != (Sample{}) {
		t.Errorf("empty usage = %+v", empty)
	}
	if empty.Disk == nil || empty.Disk.TotalBytes == 0 || empty.Disk.FreeBytes > empty.Disk.TotalBytes ||
		empty.Disk.Path == "" {
		t.Errorf("disk = %+v", empty.Disk)
	}
	if empty.Growth().Known() {
		t.Errorf("growth without flows = %+v", empty.Growth())
	}

	now := time.Now().UTC()
	today := now.Truncate(24 * time.Hour)
	// Two whole days, a day that started at 05:00, and today so far.
	insertMinutes(t, db, today.AddDate(0, 0, -3), 24*60, 0)
	insertMinutes(t, db, today.AddDate(0, 0, -2), 24*60, 0)
	insertMinutes(t, db, today.AddDate(0, 0, -1).Add(5*time.Hour), 19*60, 0)
	todayMinutes := max(int(now.Sub(today)/time.Minute), 1)
	insertMinutes(t, db, today, todayMinutes, 0)
	// A second batch for one day adds rollup rows that are summed only
	// when parts merge; they don't count as more hourly data.
	insertMinutes(t, db, today.AddDate(0, 0, -2), 24*60, 1)

	got, err := ReadClickHouse(ctx, db, now)
	if err != nil {
		t.Fatalf("ReadClickHouse: %v", err)
	}
	if want := uint64(4*24*60 - 5*60 + todayMinutes); got.Flows.Rows != want {
		t.Errorf("flow rows = %d, want %d", got.Flows.Rows, want)
	}
	if got.Flows.Bytes == 0 || got.Hourly.Rows == 0 || got.Hourly.Bytes == 0 || got.Disk == nil {
		t.Errorf("usage = %+v", got)
	}
	var dates []string
	var complete []bool
	var flowBytes uint64
	for _, d := range got.Days {
		dates = append(dates, d.Date)
		complete = append(complete, d.Complete)
		flowBytes += d.FlowBytes
		if d.FlowBytes == 0 || d.HourlyBytes == 0 {
			t.Errorf("day %+v", d)
		}
	}
	wantDates := []string{
		today.AddDate(0, 0, -3).Format(time.DateOnly), today.AddDate(0, 0, -2).Format(time.DateOnly),
		today.AddDate(0, 0, -1).Format(time.DateOnly), today.Format(time.DateOnly),
	}
	if !reflect.DeepEqual(dates, wantDates) || !reflect.DeepEqual(complete, []bool{true, true, false, false}) {
		t.Fatalf("days = %v, complete %v", dates, complete)
	}
	if got.Days[0].HourlyBytes != got.Days[1].HourlyBytes {
		t.Errorf("hourly bytes of two days with the same keys: %d and %d", got.Days[0].HourlyBytes, got.Days[1].HourlyBytes)
	}
	if flowBytes != got.Flows.Bytes || got.Sample.FlowBytes != got.Flows.Bytes {
		t.Errorf("day sizes add up to %d, sample %d, table %d", flowBytes, got.Sample.FlowBytes, got.Flows.Bytes)
	}
	if wantSpan := now.Sub(today.AddDate(0, 0, -3)); got.Sample.Span != wantSpan {
		t.Errorf("sample span = %v, want %v", got.Sample.Span, wantSpan)
	}

	g := got.Growth()
	if g.Method != MethodMedian || g.CompleteDays != 2 || g.FlowBytesPerDay == 0 || g.HourlyBytesPerDay == 0 {
		t.Errorf("growth = %+v", g)
	}
}
