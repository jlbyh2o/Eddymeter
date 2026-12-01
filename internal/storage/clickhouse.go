package storage

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Table names, as in the ClickHouse migrations.
const (
	flowsTable  = "flows"
	hourlyTable = "flows_hourly"
)

// windowDays is how many days back, before today, ReadClickHouse reports
// per-day sizes for: enough for MedianDays complete days.
const windowDays = MedianDays

// TableUsage is a table's size on disk.
type TableUsage struct {
	// Bytes is the compressed size of the table's active parts.
	Bytes uint64 `json:"bytes"`
	Rows  uint64 `json:"rows"`
}

// ClickHouseUsage is what ReadClickHouse measures.
type ClickHouseUsage struct {
	Flows  TableUsage
	Hourly TableUsage
	// OtherBytes is the size of the database's other tables, such as the
	// name tables.
	OtherBytes uint64
	// Days are the last days with flows, oldest first, up to windowDays
	// before today and today.
	Days []Day
	// Sample is all flow data received, for an estimate when no day is
	// complete.
	Sample Sample
	// Disk is nil when ClickHouse doesn't report the flows table's disks.
	Disk *Disk
}

// Growth estimates the daily growth of flow data from u.
func (u ClickHouseUsage) Growth() Growth { return EstimateGrowth(u.Days, u.Sample) }

// ReadClickHouse measures the flow tables in the connection's database at
// time now.
func ReadClickHouse(ctx context.Context, db *sql.DB, now time.Time) (ClickHouseUsage, error) {
	var out ClickHouseUsage
	if err := readTables(ctx, db, &out); err != nil {
		return out, err
	}
	partitions, err := readFlowPartitions(ctx, db)
	if err != nil {
		return out, err
	}
	now = now.UTC()
	today := now.Truncate(24 * time.Hour)
	from := today.AddDate(0, 0, -windowDays)
	if !anyComplete(partitions, from, today) {
		// The estimate extrapolates from all flows received, so it needs
		// the hourly rows of every day with flows.
		for _, p := range partitions {
			if p.day.Before(from) {
				from = p.day
			}
		}
	}
	var hourlyRows map[string]uint64
	if out.Hourly.Rows > 0 {
		hourlyRows, err = readHourlyRowsPerDay(ctx, db, from)
		if err != nil {
			return out, err
		}
	}
	out.Days, out.Sample = days(partitions, hourlyRows, out.Hourly, today, now)
	out.Disk, err = readDisk(ctx, db)
	if err != nil {
		return out, err
	}
	return out, nil
}

func readTables(ctx context.Context, db *sql.DB, out *ClickHouseUsage) error {
	rows, err := db.QueryContext(ctx, `
		SELECT table, sum(bytes_on_disk), sum(rows)
		FROM system.parts
		WHERE active AND database = currentDatabase()
		GROUP BY table`)
	if err != nil {
		return fmt.Errorf("read table sizes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			name        string
			bytes, nrow uint64
		)
		if err := rows.Scan(&name, &bytes, &nrow); err != nil {
			return fmt.Errorf("read table sizes: %w", err)
		}
		switch name {
		case flowsTable:
			out.Flows = TableUsage{Bytes: bytes, Rows: nrow}
		case hourlyTable:
			out.Hourly = TableUsage{Bytes: bytes, Rows: nrow}
		default:
			out.OtherBytes += bytes
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read table sizes: %w", err)
	}
	return nil
}

// partition is one daily partition of the flows table.
type partition struct {
	day   time.Time
	bytes uint64
	// first and last are the earliest and latest receive times in the
	// partition.
	first, last time.Time
}

// complete reports whether flows arrived for the whole of p's day: the day
// is over, and flows arrived in its first and last hours.
func (p partition) complete(today time.Time) bool {
	return p.day.Before(today) && p.first.Sub(p.day) < time.Hour &&
		p.day.Add(24*time.Hour).Sub(p.last) <= time.Hour
}

// anyComplete reports whether a partition from from to today is complete.
func anyComplete(partitions []partition, from, today time.Time) bool {
	for _, p := range partitions {
		if !p.day.Before(from) && p.complete(today) {
			return true
		}
	}
	return false
}

func readFlowPartitions(ctx context.Context, db *sql.DB) ([]partition, error) {
	// The flows table is partitioned by toYYYYMMDD(time_received), and
	// time_received is in UTC, so each partition is one UTC day. min_time
	// and max_time are the earliest and latest time_received in a part.
	rows, err := db.QueryContext(ctx, `
		SELECT partition, sum(bytes_on_disk), toUnixTimestamp(min(min_time)), toUnixTimestamp(max(max_time))
		FROM system.parts
		WHERE active AND database = currentDatabase() AND table = ?
		GROUP BY partition`, flowsTable)
	if err != nil {
		return nil, fmt.Errorf("read flow partitions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []partition
	for rows.Next() {
		var (
			id          string
			bytes       uint64
			first, last uint32
		)
		if err := rows.Scan(&id, &bytes, &first, &last); err != nil {
			return nil, fmt.Errorf("read flow partitions: %w", err)
		}
		day, err := time.Parse("20060102", id)
		if err != nil {
			continue // Not a daily partition.
		}
		out = append(out, partition{
			day: day, bytes: bytes,
			first: time.Unix(int64(first), 0).UTC(), last: time.Unix(int64(last), 0).UTC(),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read flow partitions: %w", err)
	}
	return out, nil
}

// readHourlyRowsPerDay counts the hourly rollup's rows per UTC day from
// from on, keyed by YYYY-MM-DD.
//
// The rollup sums rows with the same key only as parts merge, so recent
// days hold more rows than they will once merged. FINAL counts them as
// merged, which is what they settle to on disk.
func readHourlyRowsPerDay(ctx context.Context, db *sql.DB, from time.Time) (map[string]uint64, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT toString(toDate(hour)), count()
		FROM `+hourlyTable+` FINAL
		WHERE hour >= toDateTime(?, 'UTC')
		GROUP BY 1
		SETTINGS do_not_merge_across_partitions_select_final = 1`, from.Unix())
	if err != nil {
		return nil, fmt.Errorf("read hourly rows per day: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]uint64{}
	for rows.Next() {
		var (
			day string
			n   uint64
		)
		if err := rows.Scan(&day, &n); err != nil {
			return nil, fmt.Errorf("read hourly rows per day: %w", err)
		}
		out[day] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read hourly rows per day: %w", err)
	}
	return out, nil
}

// days returns the per-day sizes of the days from windowDays before today
// to today that have flows, and the sample of all flow data received.
//
// The rollup is partitioned by month, so a day's hourly size is estimated
// as its rows times the rollup's average size per row.
func days(partitions []partition, hourlyRows map[string]uint64, hourly TableUsage, today, now time.Time) ([]Day, Sample) {
	var bytesPerRow float64
	if hourly.Rows > 0 {
		bytesPerRow = float64(hourly.Bytes) / float64(hourly.Rows)
	}
	hourlyBytes := func(date string) uint64 { return uint64(float64(hourlyRows[date]) * bytesPerRow) }

	from := today.AddDate(0, 0, -windowDays)
	var (
		out    []Day
		sample Sample
		first  time.Time
	)
	for _, p := range partitions {
		sample.FlowBytes += p.bytes
		if first.IsZero() || p.first.Before(first) {
			first = p.first
		}
		if p.day.Before(from) || p.day.After(today) {
			continue
		}
		date := p.day.Format(time.DateOnly)
		out = append(out, Day{
			Date:        date,
			FlowBytes:   p.bytes,
			HourlyBytes: hourlyBytes(date),
			Complete:    p.complete(today),
		})
	}
	if !first.IsZero() {
		sample.Span = now.Sub(first)
		for date := range hourlyRows {
			if d, err := time.Parse(time.DateOnly, date); err == nil && !d.Before(first.Truncate(24*time.Hour)) {
				sample.HourlyBytes += hourlyBytes(date)
			}
		}
	}
	slices.SortFunc(out, func(a, b Day) int { return cmp.Compare(a.Date, b.Date) })
	return out, sample
}

// readDisk reads the free and total space of the disks in the flows
// table's storage policy.
func readDisk(ctx context.Context, db *sql.DB) (*Disk, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT path, free_space, total_space
		FROM system.disks
		WHERE name IN (
			SELECT arrayJoin(disks) FROM system.storage_policies
			WHERE policy_name = (
				SELECT storage_policy FROM system.tables
				WHERE database = currentDatabase() AND name = ?))
		ORDER BY name`, flowsTable)
	if err != nil {
		return nil, fmt.Errorf("read disk space: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var (
		disk  Disk
		paths []string
		// Disks on the same file system report the same space; count it
		// once.
		seen = map[[2]uint64]bool{}
	)
	for rows.Next() {
		var (
			path        string
			free, total uint64
		)
		if err := rows.Scan(&path, &free, &total); err != nil {
			return nil, fmt.Errorf("read disk space: %w", err)
		}
		paths = append(paths, path)
		if key := [2]uint64{free, total}; !seen[key] {
			seen[key] = true
			disk.FreeBytes += free
			disk.TotalBytes += total
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read disk space: %w", err)
	}
	if len(paths) == 0 || disk.TotalBytes == 0 {
		return nil, nil //nolint:nilnil // An unknown disk isn't an error.
	}
	disk.Path = strings.Join(paths, ", ")
	return &disk, nil
}
