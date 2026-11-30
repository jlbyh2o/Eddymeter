package interfaces

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore stores interfaces in PostgreSQL, in the table created by
// the migrations in internal/store/postgres.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore returns a store that uses pool.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

var _ Store = (*PostgresStore)(nil)

const interfaceColumns = `device_id, ifindex, name, snmp_name, snmp_description, snmp_speed,
	role, role_source, suggested_role, suggestion_reason,
	flows, bytes, public_bytes, private_bytes, classified_flows,
	first_seen, last_seen, created_at, updated_at`

// PostgreSQL error codes.
const (
	uniqueViolation     = "23505"
	foreignKeyViolation = "23503"
)

func scanInterface(row pgx.Row) (Interface, error) {
	var (
		in                                    Interface
		deviceID, ifIndex                     int64
		snmpName, snmpDesc                    *string
		snmpSpeed                             *int64
		role, source, suggested               *string
		flows, bytes, public, private, classd int64
		firstSeen, lastSeen                   *time.Time
	)
	err := row.Scan(&deviceID, &ifIndex, &in.Name, &snmpName, &snmpDesc, &snmpSpeed,
		&role, &source, &suggested, &in.Suggestion.Reason,
		&flows, &bytes, &public, &private, &classd,
		&firstSeen, &lastSeen, &in.CreatedAt, &in.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Interface{}, ErrNotFound
	}
	if err != nil {
		return Interface{}, err
	}
	if deviceID <= 0 || deviceID > math.MaxUint32 || ifIndex <= 0 || ifIndex > math.MaxUint32 {
		return Interface{}, fmt.Errorf("interface %d/%d is out of range", deviceID, ifIndex)
	}
	in.DeviceID, in.IfIndex = uint32(deviceID), uint32(ifIndex)
	in.SNMPName, in.SNMPDescription = deref(snmpName), deref(snmpDesc)
	if snmpSpeed != nil {
		in.SNMPSpeed = uint64(max(*snmpSpeed, 0))
	}
	in.Role, in.RoleSource = Role(deref(role)), RoleSource(deref(source))
	in.Suggestion.Role = Role(deref(suggested))
	in.Stats = Stats{
		Flows:           uint64(max(flows, 0)),
		Bytes:           uint64(max(bytes, 0)),
		PublicBytes:     uint64(max(public, 0)),
		PrivateBytes:    uint64(max(private, 0)),
		ClassifiedFlows: uint64(max(classd, 0)),
	}
	// Interfaces found by SNMP that haven't carried flows have no seen
	// times.
	if firstSeen != nil {
		in.FirstSeen = *firstSeen
	}
	if lastSeen != nil {
		in.LastSeen = *lastSeen
	}
	for _, t := range []*time.Time{&in.FirstSeen, &in.LastSeen, &in.CreatedAt, &in.UpdatedAt} {
		*t = t.UTC()
	}
	return in, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// nullable returns nil for "", so it is stored as NULL.
func nullable[T ~string](v T) *string {
	if v == "" {
		return nil
	}
	s := string(v)
	return &s
}

// counter converts a count to a bigint, saturating at its maximum.
func counter(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

// validKey reports whether key can be stored: device IDs are PostgreSQL
// integers, and ifIndex 0 is never stored.
func validKey(key Key) bool {
	return key.DeviceID > 0 && key.DeviceID <= math.MaxInt32 && key.IfIndex > 0
}

// List implements Store.
func (s *PostgresStore) List(ctx context.Context) ([]Interface, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+interfaceColumns+" FROM interfaces ORDER BY device_id, ifindex")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Interface
	for rows.Next() {
		in, err := scanInterface(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// RecordActivity implements Store.
func (s *PostgresStore) RecordActivity(ctx context.Context, activity []Activity, now time.Time) error {
	n := len(activity)
	deviceIDs := make([]int64, 0, n)
	ifIndexes := make([]int64, 0, n)
	flows := make([]int64, 0, n)
	bytes := make([]int64, 0, n)
	public := make([]int64, 0, n)
	private := make([]int64, 0, n)
	classified := make([]int64, 0, n)
	first := make([]time.Time, 0, n)
	last := make([]time.Time, 0, n)
	for _, a := range activity {
		if !validKey(a.Key) {
			continue
		}
		deviceIDs = append(deviceIDs, int64(a.DeviceID))
		ifIndexes = append(ifIndexes, int64(a.IfIndex))
		flows = append(flows, counter(a.Stats.Flows))
		bytes = append(bytes, counter(a.Stats.Bytes))
		public = append(public, counter(a.Stats.PublicBytes))
		private = append(private, counter(a.Stats.PrivateBytes))
		classified = append(classified, counter(a.Stats.ClassifiedFlows))
		first = append(first, a.FirstSeen)
		last = append(last, a.LastSeen)
	}
	if len(deviceIDs) == 0 {
		return nil
	}
	// Counters saturate instead of overflowing. An interface added by SNMP
	// gets its first seen time from its first flows. Activity for deleted
	// devices is skipped; a device deleted between the check and the
	// insert makes the statement fail with a foreign key violation, so it
	// is tried once more.
	const query = `INSERT INTO interfaces AS i (device_id, ifindex, flows, bytes, public_bytes,
			private_bytes, classified_flows, first_seen, last_seen, created_at, updated_at)
		SELECT a.device_id, a.ifindex, a.flows, a.bytes, a.public_bytes, a.private_bytes,
			a.classified_flows, a.first_seen, a.last_seen, $10, $10
		FROM unnest($1::bigint[], $2::bigint[], $3::bigint[], $4::bigint[], $5::bigint[],
			$6::bigint[], $7::bigint[], $8::timestamptz[], $9::timestamptz[])
			AS a (device_id, ifindex, flows, bytes, public_bytes, private_bytes,
				classified_flows, first_seen, last_seen)
		WHERE EXISTS (SELECT 1 FROM devices d WHERE d.id = a.device_id)
		ON CONFLICT (device_id, ifindex) DO UPDATE SET
			flows = LEAST(i.flows::numeric + EXCLUDED.flows, 9223372036854775807)::bigint,
			bytes = LEAST(i.bytes::numeric + EXCLUDED.bytes, 9223372036854775807)::bigint,
			public_bytes = LEAST(i.public_bytes::numeric + EXCLUDED.public_bytes, 9223372036854775807)::bigint,
			private_bytes = LEAST(i.private_bytes::numeric + EXCLUDED.private_bytes, 9223372036854775807)::bigint,
			classified_flows = LEAST(i.classified_flows::numeric + EXCLUDED.classified_flows, 9223372036854775807)::bigint,
			first_seen = COALESCE(i.first_seen, EXCLUDED.first_seen),
			last_seen = GREATEST(i.last_seen, EXCLUDED.last_seen)`
	args := []any{deviceIDs, ifIndexes, flows, bytes, public, private, classified, first, last, now}
	_, err := s.pool.Exec(ctx, query, args...)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == foreignKeyViolation {
		_, err = s.pool.Exec(ctx, query, args...)
	}
	return err
}

// SaveSuggestions implements Store.
func (s *PostgresStore) SaveSuggestions(ctx context.Context, updates []SuggestionUpdate) error {
	n := len(updates)
	deviceIDs := make([]int64, 0, n)
	ifIndexes := make([]int64, 0, n)
	roles := make([]*string, 0, n)
	reasons := make([]string, 0, n)
	for _, u := range updates {
		if !validKey(u.Key) {
			continue
		}
		deviceIDs = append(deviceIDs, int64(u.DeviceID))
		ifIndexes = append(ifIndexes, int64(u.IfIndex))
		roles = append(roles, nullable(u.Suggestion.Role))
		reasons = append(reasons, u.Suggestion.Reason)
	}
	if len(deviceIDs) == 0 {
		return nil
	}
	// The CASE expressions read the row as it is when updated, so a manual
	// role set concurrently is kept.
	_, err := s.pool.Exec(ctx, `UPDATE interfaces i SET
			suggested_role = u.role,
			suggestion_reason = u.reason,
			role = CASE WHEN i.role_source = 'manual' THEN i.role ELSE u.role END,
			role_source = CASE
				WHEN i.role_source = 'manual' THEN 'manual'
				WHEN u.role IS NULL THEN NULL
				ELSE 'suggested' END
		FROM unnest($1::bigint[], $2::bigint[], $3::text[], $4::text[]) AS u (device_id, ifindex, role, reason)
		WHERE i.device_id = u.device_id AND i.ifindex = u.ifindex`,
		deviceIDs, ifIndexes, roles, reasons)
	return err
}

// maxSNMPString is the longest SNMP name or description stored, in bytes,
// as a safeguard; the poller already shortens them.
const maxSNMPString = 1024

// ApplySNMP implements Store.
func (s *PostgresStore) ApplySNMP(ctx context.Context, deviceID uint32, found []SNMPData, now time.Time) error {
	if deviceID == 0 || deviceID > math.MaxInt32 {
		return nil
	}
	n := len(found)
	ifIndexes := make([]int64, 0, n)
	names := make([]*string, 0, n)
	descs := make([]*string, 0, n)
	speeds := make([]*int64, 0, n)
	for _, f := range found {
		if f.IfIndex == 0 {
			continue
		}
		ifIndexes = append(ifIndexes, int64(f.IfIndex))
		names = append(names, nullable(truncate(f.Name, maxSNMPString)))
		descs = append(descs, nullable(truncate(f.Description, maxSNMPString)))
		var speed *int64
		if f.Speed > 0 {
			v := counter(f.Speed)
			speed = &v
		}
		speeds = append(speeds, speed)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Lock the device, so it can't be deleted halfway through, and skip
		// it if it is already gone.
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM devices WHERE id = $1 FOR KEY SHARE)`,
			int64(deviceID)).Scan(&exists); err != nil || !exists {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO interfaces AS i (device_id, ifindex, snmp_name,
				snmp_description, snmp_speed, created_at, updated_at)
			SELECT $1, f.ifindex, f.name, f.description, f.speed, $6, $6
			FROM unnest($2::bigint[], $3::text[], $4::text[], $5::bigint[])
				AS f (ifindex, name, description, speed)
			ON CONFLICT (device_id, ifindex) DO UPDATE SET
				snmp_name = EXCLUDED.snmp_name,
				snmp_description = EXCLUDED.snmp_description,
				snmp_speed = EXCLUDED.snmp_speed`,
			int64(deviceID), ifIndexes, names, descs, speeds, now); err != nil {
			return fmt.Errorf("save SNMP interfaces: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM interfaces
			WHERE device_id = $1 AND NOT (ifindex = ANY ($2::bigint[]))
				AND flows = 0 AND name = '' AND role_source IS DISTINCT FROM 'manual'`,
			int64(deviceID), ifIndexes); err != nil {
			return fmt.Errorf("remove interfaces SNMP no longer reports: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE interfaces
			SET snmp_name = NULL, snmp_description = NULL, snmp_speed = NULL
			WHERE device_id = $1 AND NOT (ifindex = ANY ($2::bigint[]))
				AND (snmp_name IS NOT NULL OR snmp_description IS NOT NULL OR snmp_speed IS NOT NULL)`,
			int64(deviceID), ifIndexes); err != nil {
			return fmt.Errorf("clear SNMP data: %w", err)
		}
		return nil
	})
}

// truncate shortens s to at most n bytes without splitting a character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func (s *PostgresStore) updateOne(ctx context.Context, key Key, set string, args ...any) (Interface, error) {
	if !validKey(key) {
		return Interface{}, ErrNotFound
	}
	in, err := scanInterface(s.pool.QueryRow(ctx, `UPDATE interfaces SET `+set+`
		WHERE device_id = $1 AND ifindex = $2
		RETURNING `+interfaceColumns,
		append([]any{int64(key.DeviceID), int64(key.IfIndex)}, args...)...))
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == uniqueViolation {
		return Interface{}, ErrNameTaken
	}
	return in, err
}

// SetName implements Store.
func (s *PostgresStore) SetName(ctx context.Context, key Key, name string, now time.Time) (Interface, error) {
	return s.updateOne(ctx, key, "name = $3, updated_at = $4", name, now)
}

// SetRole implements Store.
func (s *PostgresStore) SetRole(ctx context.Context, key Key, role Role, now time.Time) (Interface, error) {
	return s.updateOne(ctx, key, "role = $3, role_source = 'manual', updated_at = $4", string(role), now)
}

// ClearRole implements Store.
func (s *PostgresStore) ClearRole(ctx context.Context, key Key, now time.Time) (Interface, error) {
	return s.updateOne(ctx, key, `role = suggested_role,
		role_source = CASE WHEN suggested_role IS NULL THEN NULL ELSE 'suggested' END,
		updated_at = $3`, now)
}

// AcceptSuggestions implements Store.
func (s *PostgresStore) AcceptSuggestions(ctx context.Context, deviceID uint32, now time.Time) (int, error) {
	if deviceID == 0 || deviceID > math.MaxInt32 {
		return 0, nil
	}
	tag, err := s.pool.Exec(ctx, `UPDATE interfaces SET role_source = 'manual', updated_at = $2
		WHERE device_id = $1 AND role_source = 'suggested' AND flows > 0`, int64(deviceID), now)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}
