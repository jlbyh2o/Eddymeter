package snmp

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

// PostgresStore stores SNMP settings in PostgreSQL, in the table created by
// the migrations in internal/store/postgres.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore returns a store that uses pool.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

var _ Store = (*PostgresStore)(nil)

const columns = `device_id, enabled, port, host(target), version, security_level, username,
	auth_protocol, priv_protocol, community, auth_key, priv_key,
	last_poll, last_success, last_error, last_count, sys_object_id, sys_descr, updated_at`

const foreignKeyViolation = "23503"

func scan(row pgx.Row) (Stored, error) {
	var (
		s                     Stored
		id, port              int64
		target                *string
		version, level        string
		auth, priv            string
		lastPoll, lastSuccess *time.Time
		count                 int64
	)
	err := row.Scan(&id, &s.Enabled, &port, &target, &version, &level, &s.Username,
		&auth, &priv, &s.Community, &s.AuthKey, &s.PrivKey,
		&lastPoll, &lastSuccess, &s.Status.LastError, &count,
		&s.Status.System.ObjectID, &s.Status.System.Descr, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Stored{}, ErrNotConfigured
	}
	if err != nil {
		return Stored{}, err
	}
	if id <= 0 || id > math.MaxUint32 || port <= 0 || port > math.MaxUint16 {
		return Stored{}, fmt.Errorf("SNMP settings of device %d are out of range", id)
	}
	s.DeviceID, s.Port = uint32(id), uint16(port)
	if target != nil {
		if s.Target, err = netip.ParseAddr(*target); err != nil {
			return Stored{}, fmt.Errorf("SNMP settings of device %d: %w", id, err)
		}
	}
	s.Version, s.SecurityLevel = Version(version), SecurityLevel(level)
	s.AuthProtocol, s.PrivProtocol = AuthProtocol(auth), PrivProtocol(priv)
	if lastPoll != nil {
		s.Status.LastPoll = lastPoll.UTC()
	}
	if lastSuccess != nil {
		s.Status.LastSuccess = lastSuccess.UTC()
	}
	s.Status.Interfaces = int(count)
	s.UpdatedAt = s.UpdatedAt.UTC()
	return s, nil
}

// validID reports whether id can be a stored device ID.
func validID(id uint32) bool { return id > 0 && id <= math.MaxInt32 }

// Get implements Store.
func (p *PostgresStore) Get(ctx context.Context, deviceID uint32) (Stored, error) {
	if !validID(deviceID) {
		return Stored{}, ErrNotConfigured
	}
	return scan(p.pool.QueryRow(ctx, "SELECT "+columns+" FROM device_snmp WHERE device_id = $1", int64(deviceID)))
}

// List implements Store.
func (p *PostgresStore) List(ctx context.Context) ([]Stored, error) {
	rows, err := p.pool.Query(ctx, "SELECT "+columns+" FROM device_snmp ORDER BY device_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Stored
	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Save implements Store.
func (p *PostgresStore) Save(ctx context.Context, s Stored) error {
	if !validID(s.DeviceID) {
		return ErrNoDevice
	}
	var target *string
	if s.Target.IsValid() {
		t := s.Target.String()
		target = &t
	}
	_, err := p.pool.Exec(ctx, `INSERT INTO device_snmp (device_id, enabled, port, target, version,
			security_level, username, auth_protocol, priv_protocol, community, auth_key, priv_key, updated_at)
		VALUES ($1, $2, $3, $4::inet, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (device_id) DO UPDATE SET
			enabled = EXCLUDED.enabled, port = EXCLUDED.port, target = EXCLUDED.target,
			version = EXCLUDED.version, security_level = EXCLUDED.security_level,
			username = EXCLUDED.username, auth_protocol = EXCLUDED.auth_protocol,
			priv_protocol = EXCLUDED.priv_protocol, community = EXCLUDED.community,
			auth_key = EXCLUDED.auth_key, priv_key = EXCLUDED.priv_key, updated_at = EXCLUDED.updated_at,
			sys_object_id = '', sys_descr = ''`,
		int64(s.DeviceID), s.Enabled, int64(s.Port), target, string(s.Version), string(s.SecurityLevel),
		s.Username, string(s.AuthProtocol), string(s.PrivProtocol), s.Community, s.AuthKey, s.PrivKey,
		s.UpdatedAt)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == foreignKeyViolation {
		return ErrNoDevice
	}
	return err
}

// Delete implements Store.
func (p *PostgresStore) Delete(ctx context.Context, deviceID uint32) error {
	if !validID(deviceID) {
		return ErrNotConfigured
	}
	tag, err := p.pool.Exec(ctx, "DELETE FROM device_snmp WHERE device_id = $1", int64(deviceID))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotConfigured
	}
	return nil
}

// SaveStatus implements Store.
func (p *PostgresStore) SaveStatus(ctx context.Context, deviceID uint32, settingsUpdated time.Time, st Status) error {
	if !validID(deviceID) {
		return nil
	}
	nullTime := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	_, err := p.pool.Exec(ctx, `UPDATE device_snmp SET
			last_poll = $3, last_success = $4, last_error = $5, last_count = $6,
			sys_object_id = $7, sys_descr = $8
		WHERE device_id = $1 AND updated_at = $2`,
		int64(deviceID), settingsUpdated, nullTime(st.LastPoll), nullTime(st.LastSuccess),
		st.LastError, int64(max(st.Interfaces, 0)), st.System.ObjectID, st.System.Descr)
	return err
}
