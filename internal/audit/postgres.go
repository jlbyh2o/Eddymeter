package audit

import (
	"context"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore stores entries in PostgreSQL's audit_log table, created by
// the migrations in internal/store/postgres.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore returns a store that uses pool.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

var _ Store = (*PostgresStore)(nil)

// Insert implements Store.
func (s *PostgresStore) Insert(ctx context.Context, e Entry) (int64, error) {
	var actorID *int64
	if e.ActorID != 0 {
		actorID = &e.ActorID
	}
	var addr *string
	if e.ClientAddr.IsValid() {
		a := e.ClientAddr.String()
		addr = &a
	}
	var id int64
	err := s.pool.QueryRow(ctx,
		`INSERT INTO audit_log (time, actor_id, actor_name, client_addr, action, target_type, target_id, summary)
		 VALUES ($1, $2, $3, $4::inet, $5, $6, $7, $8) RETURNING id`,
		e.Time, actorID, e.ActorName, addr, e.Action, e.TargetType, e.TargetID, e.Summary).Scan(&id)
	return id, err
}

// List implements Store.
func (s *PostgresStore) List(ctx context.Context, q Query) ([]Entry, error) {
	var where []string
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	if q.Actor != "" {
		where = append(where, "lower(actor_name) = "+arg(q.Actor))
	}
	if q.ActionPrefix != "" {
		where = append(where, "action LIKE "+arg(escapeLike(q.ActionPrefix)+"%")+` ESCAPE '\'`)
	}
	if !q.Since.IsZero() {
		where = append(where, "time >= "+arg(q.Since))
	}
	if !q.Until.IsZero() {
		where = append(where, "time < "+arg(q.Until))
	}
	if !q.Before.IsZero() {
		where = append(where, "(time, id) < ("+arg(q.Before.Time)+", "+arg(q.Before.ID)+")")
	}
	sql := `SELECT id, time, coalesce(actor_id, 0), actor_name, host(client_addr), action,
	               target_type, target_id, summary
	        FROM audit_log`
	if len(where) > 0 {
		sql += " WHERE " + strings.Join(where, " AND ")
	}
	sql += " ORDER BY time DESC, id DESC LIMIT " + arg(q.Limit)

	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Entry, error) {
		var e Entry
		var addr *string
		err := row.Scan(&e.ID, &e.Time, &e.ActorID, &e.ActorName, &addr, &e.Action,
			&e.TargetType, &e.TargetID, &e.Summary)
		if err != nil {
			return e, err
		}
		e.Time = e.Time.UTC()
		if addr != nil {
			e.ClientAddr, _ = netip.ParseAddr(*addr)
		}
		return e, nil
	})
}

// DeleteBefore implements Store.
func (s *PostgresStore) DeleteBefore(ctx context.Context, t time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, "DELETE FROM audit_log WHERE time < $1", t)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// escapeLike escapes the LIKE wildcards in s, with backslash as the escape
// character.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
