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
	// most a year. Longer history belongs in rollup tables.
	MaxFlowRetentionDays = 365
)

// flowTTLPattern matches the flows table TTL as ClickHouse reports it in
// system.tables.engine_full.
var flowTTLPattern = regexp.MustCompile(`\bTTL time_received \+ toIntervalDay\((\d+)\)`)

// SetFlowRetention keeps raw flow records for the given number of days by
// changing the flows table TTL. It does nothing if the TTL already matches.
//
// Existing parts are re-evaluated in the background; records that are now
// past retention are deleted, whole days at a time, by ClickHouse's merges.
func SetFlowRetention(ctx context.Context, db *sql.DB, days int) error {
	if days < 1 || days > MaxFlowRetentionDays {
		return fmt.Errorf("flow retention must be between 1 and %d days, got %d", MaxFlowRetentionDays, days)
	}
	current, err := flowRetentionDays(ctx, db)
	if err != nil {
		return err
	}
	if current == days {
		return nil
	}
	//nolint:gosec // days is a validated integer, and DDL can't take query parameters.
	query := "ALTER TABLE flows MODIFY TTL time_received + INTERVAL " + strconv.Itoa(days) + " DAY"
	if _, err := db.ExecContext(ctx, query); err != nil {
		return fmt.Errorf("set flow retention: %w", err)
	}
	return nil
}

// flowRetentionDays returns the flows table's current TTL in days, or 0 if
// the table has no TTL in the form SetFlowRetention writes.
func flowRetentionDays(ctx context.Context, db *sql.DB) (int, error) {
	var engine string
	err := db.QueryRowContext(ctx,
		"SELECT engine_full FROM system.tables WHERE database = currentDatabase() AND name = 'flows'",
	).Scan(&engine)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errors.New("read flow retention: the flows table does not exist")
	}
	if err != nil {
		return 0, fmt.Errorf("read flow retention: %w", err)
	}
	m := flowTTLPattern.FindStringSubmatch(engine)
	if m == nil {
		return 0, nil
	}
	days, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, nil //nolint:nilerr // An unparsable TTL is treated like a missing one and replaced.
	}
	return days, nil
}
