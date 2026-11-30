package savedviews

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore stores views in PostgreSQL, in the saved_views table
// created by the migrations in internal/store/postgres.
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
	nameConstraint  = "saved_views_name_key"
	viewColumns     = "id, name, owner_id, shared, state, created_at, updated_at"
)

func scanView(row pgx.Row) (View, error) {
	var v View
	var state []byte
	err := row.Scan(&v.ID, &v.Name, &v.OwnerID, &v.Shared, &state, &v.CreatedAt, &v.UpdatedAt)
	v.State = state
	v.CreatedAt, v.UpdatedAt = v.CreatedAt.UTC(), v.UpdatedAt.UTC()
	return v, err
}

// ListViews implements Store.
func (s *PostgresStore) ListViews(ctx context.Context, userID int64) ([]View, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+viewColumns+` FROM saved_views
		 WHERE owner_id = $1 OR shared
		 ORDER BY name_key, id`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (View, error) { return scanView(row) })
}

// GetView implements Store.
func (s *PostgresStore) GetView(ctx context.Context, id int64) (View, error) {
	v, err := scanView(s.pool.QueryRow(ctx, `SELECT `+viewColumns+` FROM saved_views WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return View{}, ErrNotFound
	}
	return v, err
}

// CreateView implements Store. It locks the owner's user row while it
// counts their views, so concurrent saves can't exceed the limit.
func (s *PostgresStore) CreateView(ctx context.Context, nv NewView, limit int, now time.Time) (View, error) {
	var v View
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var n int
		err := tx.QueryRow(ctx,
			`SELECT (SELECT count(*) FROM saved_views WHERE owner_id = u.id)
			 FROM users u WHERE u.id = $1 FOR NO KEY UPDATE`, nv.OwnerID).Scan(&n)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if n >= limit {
			return ErrLimit
		}
		v, err = scanView(tx.QueryRow(ctx,
			`INSERT INTO saved_views (name, name_key, owner_id, shared, state, created_at, updated_at)
			 VALUES ($1, $2, $3, $4, $5::jsonb, $6, $6)
			 RETURNING `+viewColumns,
			nv.Name, NameKey(nv.Name), nv.OwnerID, nv.Shared, string(nv.State), now))
		return err
	})
	if err != nil {
		return View{}, mapError(err, nv.Name)
	}
	return v, nil
}

// UpdateView implements Store.
func (s *PostgresStore) UpdateView(ctx context.Context, id int64, check func(View) error, u Update, now time.Time) (View, error) {
	var name, key, state *string
	if u.Name != nil {
		k := NameKey(*u.Name)
		name, key = u.Name, &k
	}
	if u.State != nil {
		st := string(u.State)
		state = &st
	}
	var out View
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockAndCheck(ctx, tx, id, check); err != nil {
			return err
		}
		var err error
		out, err = scanView(tx.QueryRow(ctx,
			`UPDATE saved_views
			 SET name = coalesce($2, name), name_key = coalesce($3, name_key),
			     shared = coalesce($4, shared), state = coalesce($5::jsonb, state),
			     updated_at = $6
			 WHERE id = $1
			 RETURNING `+viewColumns,
			id, name, key, u.Shared, state, now))
		return err
	})
	if err != nil {
		n := ""
		if u.Name != nil {
			n = *u.Name
		}
		return View{}, mapError(err, n)
	}
	return out, nil
}

// DeleteView implements Store.
func (s *PostgresStore) DeleteView(ctx context.Context, id int64, check func(View) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockAndCheck(ctx, tx, id, check); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM saved_views WHERE id = $1", id)
		return err
	})
}

// lockAndCheck reads a view, locking it until tx ends, and runs check on it.
func lockAndCheck(ctx context.Context, tx pgx.Tx, id int64, check func(View) error) error {
	v, err := scanView(tx.QueryRow(ctx,
		`SELECT `+viewColumns+` FROM saved_views WHERE id = $1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return check(v)
}

// mapError turns a unique violation on the name into a conflict error.
func mapError(err error, name string) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok &&
		pgErr.Code == uniqueViolation && pgErr.ConstraintName == nameConstraint {
		return NameTaken(name)
	}
	return err
}
