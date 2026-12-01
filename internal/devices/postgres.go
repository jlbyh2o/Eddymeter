package devices

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore stores devices in PostgreSQL, in the table created by the
// migrations in internal/store/postgres.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore returns a store that uses pool.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

var _ Store = (*PostgresStore)(nil)

const deviceColumns = `id, host(address), name, status, vendor_hint, direction_from, protocol,
	first_seen, last_seen, packet_rate, flow_rate, created_at, updated_at`

const uniqueViolation = "23505"

func scanDevice(row pgx.Row) (Device, error) {
	var (
		d      Device
		id     int64
		addr   string
		status string
		dir    string
	)
	err := row.Scan(&id, &addr, &d.Name, &status, &d.VendorHint, &dir, &d.Protocol,
		&d.FirstSeen, &d.LastSeen, &d.PacketRate, &d.FlowRate, &d.CreatedAt, &d.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Device{}, ErrNotFound
	}
	if err != nil {
		return Device{}, err
	}
	if id <= 0 || id > math.MaxUint32 {
		return Device{}, fmt.Errorf("device ID %d is out of range", id)
	}
	d.ID = uint32(id)
	if d.Addr, err = netip.ParseAddr(addr); err != nil {
		return Device{}, fmt.Errorf("device %d: %w", id, err)
	}
	d.Status = Status(status)
	d.DirectionFrom = DirectionFrom(dir)
	for _, t := range []*time.Time{&d.FirstSeen, &d.LastSeen, &d.CreatedAt, &d.UpdatedAt} {
		*t = t.UTC()
	}
	return d, nil
}

// List implements Store.
func (s *PostgresStore) List(ctx context.Context) ([]Device, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+deviceColumns+" FROM devices ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// validID reports whether id can be a stored device ID; the column is a
// PostgreSQL integer, so larger values would fail to encode.
func validID(id uint32) bool {
	return id > 0 && id <= math.MaxInt32
}

// Get implements Store.
func (s *PostgresStore) Get(ctx context.Context, id uint32) (Device, error) {
	if !validID(id) {
		return Device{}, ErrNotFound
	}
	return scanDevice(s.pool.QueryRow(ctx, "SELECT "+deviceColumns+" FROM devices WHERE id = $1", int64(id)))
}

// Record implements Store.
//
// Stored devices are updated and new ones inserted in separate statements,
// so that routine updates don't consume values from the ID sequence (an
// INSERT … ON CONFLICT does, even when it updates instead).
func (s *PostgresStore) Record(ctx context.Context, sightings []Sighting, now time.Time) (int, error) {
	if len(sightings) == 0 {
		return 0, nil
	}
	n := len(sightings)
	addrs := make([]string, n)
	protocols := make([]string, n)
	first := make([]time.Time, n)
	last := make([]time.Time, n)
	packetRates := make([]float64, n)
	flowRates := make([]float64, n)
	isNew := make([]bool, n)
	for i, sg := range sightings {
		addrs[i] = normalizeAddr(sg.Addr).String()
		protocols[i] = sg.Protocol
		first[i] = sg.FirstSeen
		last[i] = sg.LastSeen
		packetRates[i] = sg.PacketRate
		flowRates[i] = sg.FlowRate
		isNew[i] = sg.New
	}

	var added int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		const sightingsTable = `unnest($1::text[], $2::text[], $3::timestamptz[], $4::timestamptz[],
			$5::float8[], $6::float8[], $7::bool[])
			AS s (address, protocol, first_seen, last_seen, packet_rate, flow_rate, is_new)`
		args := []any{addrs, protocols, first, last, packetRates, flowRates, isNew}
		_, err := tx.Exec(ctx, `UPDATE devices d SET
				protocol = CASE WHEN s.protocol <> '' THEN s.protocol ELSE d.protocol END,
				last_seen = GREATEST(d.last_seen, s.last_seen),
				packet_rate = s.packet_rate,
				flow_rate = s.flow_rate
			FROM `+sightingsTable+`
			WHERE d.address = s.address::inet`, args...)
		if err != nil {
			return fmt.Errorf("update devices: %w", err)
		}
		tag, err := tx.Exec(ctx, `INSERT INTO devices
				(address, protocol, first_seen, last_seen, packet_rate, flow_rate, created_at, updated_at)
			SELECT s.address::inet, s.protocol, s.first_seen, s.last_seen, s.packet_rate, s.flow_rate, $8, $8
			FROM `+sightingsTable+`
			WHERE s.is_new AND NOT EXISTS (SELECT 1 FROM devices d WHERE d.address = s.address::inet)
			ON CONFLICT (address) DO NOTHING`, append(args, now)...)
		if err != nil {
			return fmt.Errorf("add devices: %w", err)
		}
		added = int(tag.RowsAffected())
		return nil
	})
	return added, err
}

// Update implements Store.
func (s *PostgresStore) Update(ctx context.Context, id uint32, update Update, now time.Time) (Device, error) {
	if !validID(id) {
		return Device{}, ErrNotFound
	}
	var status, ifStatus, dir *string
	if update.Status != nil {
		v := string(*update.Status)
		status = &v
	}
	if update.IfStatus != nil {
		v := string(*update.IfStatus)
		ifStatus = &v
	}
	if update.DirectionFrom != nil {
		v := string(*update.DirectionFrom)
		dir = &v
	}
	d, err := scanDevice(s.pool.QueryRow(ctx, `UPDATE devices SET
			name = COALESCE($2, name),
			status = COALESCE($3, status),
			vendor_hint = COALESCE($6, vendor_hint),
			direction_from = COALESCE($7, direction_from),
			updated_at = $4
		WHERE id = $1 AND ($5::text IS NULL OR status = $5)
		RETURNING `+deviceColumns,
		int64(id), update.Name, status, now, ifStatus, update.VendorHint, dir))
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == uniqueViolation {
		return Device{}, ErrNameTaken
	}
	if errors.Is(err, ErrNotFound) && ifStatus != nil {
		// Tell a missing device apart from one with another status.
		switch _, getErr := s.Get(ctx, id); {
		case getErr == nil:
			return Device{}, ErrWrongStatus
		case !errors.Is(getErr, ErrNotFound):
			return Device{}, getErr
		}
	}
	return d, err
}

// Delete implements Store.
func (s *PostgresStore) Delete(ctx context.Context, id uint32) error {
	if !validID(id) {
		return ErrNotFound
	}
	tag, err := s.pool.Exec(ctx, "DELETE FROM devices WHERE id = $1", int64(id))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
