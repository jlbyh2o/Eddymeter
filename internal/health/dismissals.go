package health

import (
	"context"
	"errors"
	"maps"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jlbyh2o/Eddymeter/internal/devices"
)

// DismissalStore keeps the prefixes admins dismissed from each device's
// internal-network suggestion (HintPublicLANPrefixes). Prefixes are
// normalized (see labels.NormalizePrefix).
type DismissalStore interface {
	// DismissedPrefixes returns each device's dismissed prefixes, sorted.
	DismissedPrefixes(ctx context.Context) (map[uint32][]netip.Prefix, error)
	// DismissPrefix records a dismissed prefix. Dismissing one twice is not
	// an error. It returns devices.ErrNotFound for a device that doesn't
	// exist.
	DismissPrefix(ctx context.Context, deviceID uint32, p netip.Prefix, now time.Time) error
	// RestorePrefix forgets a dismissed prefix, so it can be suggested
	// again. Restoring one that isn't dismissed is not an error.
	RestorePrefix(ctx context.Context, deviceID uint32, p netip.Prefix) error
}

// PostgresDismissals stores dismissed prefixes in PostgreSQL, in the table
// created by the migrations in internal/store/postgres. A device's
// dismissals are deleted with it.
type PostgresDismissals struct {
	pool *pgxpool.Pool
}

// NewPostgresDismissals returns a store that uses pool.
func NewPostgresDismissals(pool *pgxpool.Pool) *PostgresDismissals {
	return &PostgresDismissals{pool: pool}
}

var _ DismissalStore = (*PostgresDismissals)(nil)

// DismissedPrefixes implements DismissalStore.
func (s *PostgresDismissals) DismissedPrefixes(ctx context.Context) (map[uint32][]netip.Prefix, error) {
	rows, err := s.pool.Query(ctx, "SELECT device_id, prefix FROM device_dismissed_prefixes ORDER BY device_id, prefix")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint32][]netip.Prefix{}
	for rows.Next() {
		var (
			id int32
			p  netip.Prefix
		)
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		dev := uint32(id) //nolint:gosec // identity values are positive
		out[dev] = append(out[dev], p)
	}
	return out, rows.Err()
}

// DismissPrefix implements DismissalStore.
func (s *PostgresDismissals) DismissPrefix(ctx context.Context, deviceID uint32, p netip.Prefix, now time.Time) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO device_dismissed_prefixes (device_id, prefix, dismissed_at) VALUES ($1, $2, $3)
		 ON CONFLICT (device_id, prefix) DO NOTHING`,
		int64(deviceID), p, now)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23503" { // foreign_key_violation
		return devices.ErrNotFound
	}
	return err
}

// RestorePrefix implements DismissalStore.
func (s *PostgresDismissals) RestorePrefix(ctx context.Context, deviceID uint32, p netip.Prefix) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM device_dismissed_prefixes WHERE device_id = $1 AND prefix = $2", int64(deviceID), p)
	return err
}

// MemoryDismissals is a DismissalStore in memory, for tests. Every device
// exists.
type MemoryDismissals struct {
	mu sync.Mutex
	m  map[uint32]map[netip.Prefix]time.Time
}

var _ DismissalStore = (*MemoryDismissals)(nil)

// DismissedPrefixes implements DismissalStore.
func (s *MemoryDismissals) DismissedPrefixes(context.Context) (map[uint32][]netip.Prefix, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[uint32][]netip.Prefix, len(s.m))
	for id, set := range s.m {
		ps := slices.Collect(maps.Keys(set))
		slices.SortFunc(ps, comparePrefixes)
		out[id] = ps
	}
	return out, nil
}

// DismissPrefix implements DismissalStore.
func (s *MemoryDismissals) DismissPrefix(_ context.Context, deviceID uint32, p netip.Prefix, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[uint32]map[netip.Prefix]time.Time{}
	}
	if s.m[deviceID] == nil {
		s.m[deviceID] = map[netip.Prefix]time.Time{}
	}
	if _, ok := s.m[deviceID][p]; !ok {
		s.m[deviceID][p] = now
	}
	return nil
}

// RestorePrefix implements DismissalStore.
func (s *MemoryDismissals) RestorePrefix(_ context.Context, deviceID uint32, p netip.Prefix) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m[deviceID], p)
	if len(s.m[deviceID]) == 0 {
		delete(s.m, deviceID)
	}
	return nil
}

func comparePrefixes(a, b netip.Prefix) int {
	if c := a.Addr().Compare(b.Addr()); c != 0 {
		return c
	}
	return a.Bits() - b.Bits()
}
