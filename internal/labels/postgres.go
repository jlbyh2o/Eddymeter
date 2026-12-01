package labels

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore stores labels in PostgreSQL, in the tables created by the
// migrations in internal/store/postgres.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore returns a store that uses pool.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

var _ Store = (*PostgresStore)(nil)

const (
	uniqueViolation = "23505"
	nameConstraint  = "subnet_labels_name_key"
	cidrConstraint  = "subnet_label_cidrs_pkey"
)

// ListLabels implements Store.
func (s *PostgresStore) ListLabels(ctx context.Context) ([]Label, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT l.id, l.name, l.description, l.internal, l.created_at, l.updated_at,
		        coalesce(array_agg(c.cidr ORDER BY c.cidr) FILTER (WHERE c.cidr IS NOT NULL), '{}')
		 FROM subnet_labels l
		 LEFT JOIN subnet_label_cidrs c ON c.label_id = l.id
		 GROUP BY l.id
		 ORDER BY l.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Label, error) {
		var l Label
		var id int32
		err := row.Scan(&id, &l.Name, &l.Description, &l.Internal, &l.CreatedAt, &l.UpdatedAt, &l.CIDRs)
		l.ID = uint32(id) //nolint:gosec // identity values are positive
		l.CreatedAt, l.UpdatedAt = l.CreatedAt.UTC(), l.UpdatedAt.UTC()
		return l, err
	})
}

// CreateLabel implements Store.
func (s *PostgresStore) CreateLabel(ctx context.Context, nl NewLabel, now time.Time) (uint32, error) {
	var id int32
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx,
			`INSERT INTO subnet_labels (name, name_key, description, internal, created_at, updated_at)
			 VALUES ($1, $2, $3, $5, $4, $4) RETURNING id`,
			nl.Name, NameKey(nl.Name), nl.Description, now, nl.internal()).Scan(&id)
		if err != nil {
			return err
		}
		return insertCIDRs(ctx, tx, int64(id), nl.CIDRs)
	})
	if err != nil {
		return 0, s.mapError(ctx, err, 0, nl.Name, nl.CIDRs)
	}
	return uint32(id), nil //nolint:gosec // identity values are positive
}

// UpdateLabel implements Store.
func (s *PostgresStore) UpdateLabel(ctx context.Context, id uint32, u Update, now time.Time) error {
	var key *string
	if u.Name != nil {
		k := NameKey(*u.Name)
		key = &k
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE subnet_labels
			 SET name = coalesce($2, name), name_key = coalesce($3, name_key),
			     description = coalesce($4, description), internal = coalesce($6, internal),
			     updated_at = $5
			 WHERE id = $1`,
			int64(id), u.Name, key, u.Description, now, u.Internal)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if u.CIDRs == nil {
			return nil
		}
		if _, err := tx.Exec(ctx, "DELETE FROM subnet_label_cidrs WHERE label_id = $1", int64(id)); err != nil {
			return err
		}
		return insertCIDRs(ctx, tx, int64(id), u.CIDRs)
	})
	if err != nil {
		name := ""
		if u.Name != nil {
			name = *u.Name
		}
		return s.mapError(ctx, err, id, name, u.CIDRs)
	}
	return nil
}

// DeleteLabel implements Store.
func (s *PostgresStore) DeleteLabel(ctx context.Context, id uint32) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM subnet_labels WHERE id = $1", int64(id))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func insertCIDRs(ctx context.Context, tx pgx.Tx, id int64, cidrs []netip.Prefix) error {
	_, err := tx.Exec(ctx,
		"INSERT INTO subnet_label_cidrs (label_id, cidr) SELECT $1, unnest($2::cidr[])",
		id, cidrs)
	return err
}

// mapError turns unique violations into conflict errors. For a network
// conflict it looks up the other label that owns the network, so the
// message can name it. id is the label being changed, or 0 for a new one.
func (s *PostgresStore) mapError(ctx context.Context, err error, id uint32, name string, cidrs []netip.Prefix) error {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	if !ok || pgErr.Code != uniqueViolation {
		return err
	}
	switch pgErr.ConstraintName {
	case nameConstraint:
		return NameTaken(name)
	case cidrConstraint:
		var p netip.Prefix
		var owner string
		lookupErr := s.pool.QueryRow(ctx,
			`SELECT c.cidr, l.name FROM subnet_label_cidrs c
			 JOIN subnet_labels l ON l.id = c.label_id
			 WHERE c.cidr = ANY($1::cidr[]) AND c.label_id <> $2
			 ORDER BY c.cidr LIMIT 1`,
			cidrs, int64(id)).Scan(&p, &owner)
		if lookupErr != nil {
			return &ConflictError{Message: "a network belongs to another subnet label", Err: ErrCIDRTaken}
		}
		return CIDRTaken(p, owner)
	}
	return err
}
