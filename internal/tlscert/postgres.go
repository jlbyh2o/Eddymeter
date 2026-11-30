package tlscert

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SettingsKey is the key of the certificate in the settings table.
const SettingsKey = "tls.certificate"

// PostgresStore keeps the certificate in the PostgreSQL settings table.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore returns a store that uses pool.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

var _ Store = (*PostgresStore)(nil)

// Load implements Store.
func (s *PostgresStore) Load(ctx context.Context) (Stored, bool, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1", SettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Stored{}, false, nil
	}
	if err != nil {
		return Stored{}, false, err
	}
	var stored Stored
	// A malformed value is returned as an empty certificate, which the
	// Manager cannot parse and so replaces.
	_ = json.Unmarshal(raw, &stored)
	return stored, true, nil
}

// Save implements Store.
func (s *PostgresStore) Save(ctx context.Context, stored Stored) error {
	raw, err := json.Marshal(stored) //nolint:gosec // Storing the key is the purpose of this store.
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx,
		`INSERT INTO settings (key, value, updated_at) VALUES ($1, $2, now())
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		SettingsKey, raw)
	return err
}
