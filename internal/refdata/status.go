package refdata

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Dataset names.
const (
	DatasetASN     = "asn"
	DatasetCountry = "country"
	DatasetIANA    = "iana"
)

// State describes the outcome of the most recent update check.
type State string

// States of a dataset.
const (
	// StatePending means no update has been attempted yet.
	StatePending State = "pending"
	// StateOK means the last update check succeeded (or found nothing newer).
	StateOK State = "ok"
	// StateOffline means the last update could not reach the internet.
	StateOffline State = "offline"
	// StateRejected means the source refused the configured credentials,
	// or they are missing.
	StateRejected State = "rejected"
	// StateError means the last update failed for another reason, such as a
	// missing or corrupt file.
	StateError State = "error"
)

// Status describes one reference dataset.
type Status struct {
	// Name identifies the dataset: DatasetASN, DatasetCountry, or
	// DatasetIANA.
	Name string `json:"name"`
	// Description says what the dataset provides.
	Description string `json:"description"`
	// Source names where the data comes from, such as "DB-IP Lite": the
	// source of the loaded data, or if none is loaded, the configured one.
	Source string `json:"source"`
	// SourceID identifies the source, such as SourceDBIPLite or "iana".
	SourceID string `json:"sourceId"`
	// Version identifies the loaded data: a month (YYYY-MM) for DB-IP, a
	// date (YYYY-MM-DD) for the other sources. Empty when nothing is
	// loaded.
	Version string `json:"version"`
	// Loaded reports whether lookups can use the dataset. Lookups in a
	// dataset that is not loaded return "unknown".
	Loaded bool `json:"loaded"`
	// State is the outcome of the most recent update check.
	State State `json:"state"`
	// Message explains a failed update check.
	Message string `json:"message,omitempty"`
	// UpdatedAt is when the data last changed.
	UpdatedAt time.Time `json:"updatedAt,omitzero"`
	// CheckedAt is when an update was last attempted.
	CheckedAt time.Time `json:"checkedAt,omitzero"`
}

// StatusStore persists dataset status so it survives restarts and can be
// shown in the UI.
type StatusStore interface {
	LoadStatus(ctx context.Context) ([]Status, error)
	SaveStatus(ctx context.Context, s Status) error
}

// PostgresStore keeps dataset status in PostgreSQL's reference_data table.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore returns a StatusStore backed by pool. The schema must
// already be migrated.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

// LoadStatus returns every stored dataset status. Loaded is always false;
// it describes the running process, not stored state.
func (s *PostgresStore) LoadStatus(ctx context.Context) ([]Status, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT name, source, version, status, message, updated_at, checked_at
		FROM reference_data ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("load reference data status: %w", err)
	}
	statuses, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Status, error) {
		var st Status
		var updated, checked *time.Time
		err := row.Scan(&st.Name, &st.Source, &st.Version, &st.State, &st.Message, &updated, &checked)
		if updated != nil {
			st.UpdatedAt = updated.UTC()
		}
		if checked != nil {
			st.CheckedAt = checked.UTC()
		}
		return st, err
	})
	if err != nil {
		return nil, fmt.Errorf("load reference data status: %w", err)
	}
	return statuses, nil
}

// SaveStatus inserts or replaces the status of one dataset.
func (s *PostgresStore) SaveStatus(ctx context.Context, st Status) error {
	if st.Name == "" {
		return errors.New("save reference data status: empty dataset name")
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO reference_data (name, source, version, status, message, updated_at, checked_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (name) DO UPDATE SET
			source = excluded.source,
			version = excluded.version,
			status = excluded.status,
			message = excluded.message,
			updated_at = excluded.updated_at,
			checked_at = excluded.checked_at`,
		st.Name, st.Source, st.Version, string(st.State), st.Message, nullTime(st.UpdatedAt), nullTime(st.CheckedAt))
	if err != nil {
		return fmt.Errorf("save reference data status: %w", err)
	}
	return nil
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
