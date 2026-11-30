package clickhouse

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
)

// Flow retention limits, in days.
const (
	// DefaultFlowRetentionDays is how long raw flow records are kept unless
	// the retention setting says otherwise.
	DefaultFlowRetentionDays = 30
	// MaxFlowRetentionDays is the longest retention SetFlowRetention accepts.
	// The flows table is partitioned by day, and ClickHouse slows down with
	// more than about a thousand partitions, so raw flows are kept for at
	// most a year. Longer history belongs in the hourly rollup.
	MaxFlowRetentionDays = 365

	// DefaultHourlyRetentionDays is how long the hourly rollup is kept
	// unless the hourly retention setting says otherwise.
	DefaultHourlyRetentionDays = 365
	// MaxHourlyRetentionDays is the longest retention SetHourlyRetention
	// accepts: ten years, which is 120 of the rollup's monthly partitions.
	MaxHourlyRetentionDays = 3650
)

// HourlyTable is the hourly rollup of the flows table, filled by a
// materialized view.
const HourlyTable = "flows_hourly"

// ttlTable describes a table whose TTL is a number of days after a time
// column.
type ttlTable struct {
	name, column, what string
	max                int
	// pattern matches the TTL as ClickHouse reports it in
	// system.tables.engine_full.
	pattern *regexp.Regexp
}

var (
	flowsTTL = ttlTable{
		name: "flows", column: "time_received", what: "flow retention", max: MaxFlowRetentionDays,
		pattern: regexp.MustCompile(`\bTTL time_received \+ toIntervalDay\((\d+)\)`),
	}
	hourlyTTL = ttlTable{
		name: HourlyTable, column: "hour", what: "hourly retention", max: MaxHourlyRetentionDays,
		pattern: regexp.MustCompile(`\bTTL hour \+ toIntervalDay\((\d+)\)`),
	}
)

// SetFlowRetention keeps raw flow records for the given number of days by
// changing the flows table TTL. It does nothing if the TTL already matches.
//
// Existing parts are re-evaluated in the background; records that are now
// past retention are deleted, whole days at a time, by ClickHouse's merges.
func SetFlowRetention(ctx context.Context, db *sql.DB, days int) error {
	return setRetention(ctx, db, flowsTTL, days)
}

// SetHourlyRetention keeps the hourly rollup for the given number of days by
// changing the flows_hourly table TTL. It does nothing if the TTL already
// matches. Expired data is deleted a whole month at a time.
func SetHourlyRetention(ctx context.Context, db *sql.DB, days int) error {
	return setRetention(ctx, db, hourlyTTL, days)
}

func setRetention(ctx context.Context, db *sql.DB, t ttlTable, days int) error {
	if days < 1 || days > t.max {
		return fmt.Errorf("%s must be between 1 and %d days, got %d", t.what, t.max, days)
	}
	current, err := retentionDays(ctx, db, t)
	if err != nil {
		return err
	}
	if current == days {
		return nil
	}
	//nolint:gosec // days is a validated integer, the names are constants, and DDL can't take query parameters.
	query := "ALTER TABLE " + t.name + " MODIFY TTL " + t.column + " + INTERVAL " + strconv.Itoa(days) + " DAY"
	if _, err := db.ExecContext(ctx, query); err != nil {
		return fmt.Errorf("set %s: %w", t.what, err)
	}
	return nil
}

// retentionDays returns a table's current TTL in days, or 0 if the table
// has no TTL in the form setRetention writes.
func retentionDays(ctx context.Context, db *sql.DB, t ttlTable) (int, error) {
	var engine string
	err := db.QueryRowContext(ctx,
		"SELECT engine_full FROM system.tables WHERE database = currentDatabase() AND name = ?", t.name,
	).Scan(&engine)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("read %s: the %s table does not exist", t.what, t.name)
	}
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", t.what, err)
	}
	m := t.pattern.FindStringSubmatch(engine)
	if m == nil {
		return 0, nil
	}
	days, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, nil //nolint:nilerr // An unparsable TTL is treated like a missing one and replaced.
	}
	return days, nil
}
