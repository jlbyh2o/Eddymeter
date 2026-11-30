package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore stores users and sessions in PostgreSQL, in the tables
// created by the migrations in internal/store/postgres.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore returns a store that uses pool.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

var _ Store = (*PostgresStore)(nil)

const userColumns = "id, username, display_name, role, created_at, last_login_at, totp_secret IS NOT NULL"

// lockUsers serializes changes that must check the set of users, such as
// creating the first admin or removing an admin. The lock mode conflicts
// with itself and with other writes to users but still allows reads.
const lockUsers = "LOCK TABLE users IN SHARE ROW EXCLUSIVE MODE"

const uniqueViolation = "23505"

func scanUser(row pgx.Row, extra ...any) (User, error) {
	var u User
	var role string
	dest := append([]any{&u.ID, &u.Username, &u.DisplayName, &role, &u.CreatedAt, &u.LastLoginAt, &u.TwoFactorEnabled}, extra...)
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, err
	}
	u.Role = Role(role)
	u.CreatedAt = u.CreatedAt.UTC()
	if u.LastLoginAt != nil {
		t := u.LastLoginAt.UTC()
		u.LastLoginAt = &t
	}
	return u, nil
}

// CountUsers implements Store.
func (s *PostgresStore) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, "SELECT count(*) FROM users").Scan(&n)
	return n, err
}

// CreateFirstUser implements Store.
func (s *PostgresStore) CreateFirstUser(ctx context.Context, u NewUserRecord) (User, error) {
	var user User
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockUsers); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM users)").Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrSetupComplete
		}
		var err error
		user, err = insertUser(ctx, tx, u)
		return err
	})
	return user, err
}

// CreateUser implements Store.
func (s *PostgresStore) CreateUser(ctx context.Context, u NewUserRecord) (User, error) {
	return insertUser(ctx, s.pool, u)
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func insertUser(ctx context.Context, q querier, u NewUserRecord) (User, error) {
	user, err := scanUser(q.QueryRow(ctx,
		`INSERT INTO users (username, display_name, password_hash, role, created_at, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $5)
		 RETURNING `+userColumns,
		u.Username, u.DisplayName, u.PasswordHash, string(u.Role), u.CreatedAt))
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == uniqueViolation {
		return User{}, ErrUsernameTaken
	}
	return user, err
}

// UserByUsername implements Store.
func (s *PostgresStore) UserByUsername(ctx context.Context, username string) (User, string, error) {
	var hash string
	u, err := scanUser(s.pool.QueryRow(ctx,
		"SELECT "+userColumns+", password_hash FROM users WHERE username = $1", username), &hash)
	return u, hash, err
}

// UserByID implements Store.
func (s *PostgresStore) UserByID(ctx context.Context, id int64) (User, string, error) {
	var hash string
	u, err := scanUser(s.pool.QueryRow(ctx,
		"SELECT "+userColumns+", password_hash FROM users WHERE id = $1", id), &hash)
	return u, hash, err
}

// ListUsers implements Store.
func (s *PostgresStore) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+userColumns+" FROM users ORDER BY username")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

// UpdateUser implements Store.
func (s *PostgresStore) UpdateUser(ctx context.Context, id int64, update UserUpdate) (User, error) {
	var user User
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if update.Role != nil && *update.Role != RoleAdmin {
			if err := ensureOtherAdmin(ctx, tx, id); err != nil {
				return err
			}
		}
		var role *string
		if update.Role != nil {
			r := string(*update.Role)
			role = &r
		}
		var err error
		user, err = scanUser(tx.QueryRow(ctx,
			`UPDATE users SET
			   display_name = coalesce($2, display_name),
			   role = coalesce($3, role),
			   updated_at = now()
			 WHERE id = $1
			 RETURNING `+userColumns,
			id, update.DisplayName, role))
		return err
	})
	return user, err
}

// ensureOtherAdmin locks the users table and returns ErrLastAdmin if id is
// the only admin. It returns ErrNotFound if id does not exist.
func ensureOtherAdmin(ctx context.Context, tx pgx.Tx, id int64) error {
	if _, err := tx.Exec(ctx, lockUsers); err != nil {
		return err
	}
	var role string
	err := tx.QueryRow(ctx, "SELECT role FROM users WHERE id = $1", id).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if Role(role) != RoleAdmin {
		return nil
	}
	var others int
	err = tx.QueryRow(ctx, "SELECT count(*) FROM users WHERE role = 'admin' AND id <> $1", id).Scan(&others)
	if err != nil {
		return err
	}
	if others == 0 {
		return ErrLastAdmin
	}
	return nil
}

// SetPasswordHash implements Store.
func (s *PostgresStore) SetPasswordHash(ctx context.Context, id int64, hash string) error {
	tag, err := s.pool.Exec(ctx,
		"UPDATE users SET password_hash = $2, updated_at = now() WHERE id = $1", id, hash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteUser implements Store.
func (s *PostgresStore) DeleteUser(ctx context.Context, id int64) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := ensureOtherAdmin(ctx, tx, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM users WHERE id = $1", id)
		return err
	})
}

// RecordLogin implements Store.
func (s *PostgresStore) RecordLogin(ctx context.Context, id int64, at time.Time) error {
	_, err := s.pool.Exec(ctx, "UPDATE users SET last_login_at = $2 WHERE id = $1", id, at)
	return err
}

// CreateSession implements Store.
func (s *PostgresStore) CreateSession(ctx context.Context, sess Session) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at)
		 VALUES ($1, $2, $3, $4, $5)`,
		sess.TokenHash, sess.UserID, sess.CreatedAt, sess.LastSeenAt, sess.ExpiresAt)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// SessionByHash implements Store.
func (s *PostgresStore) SessionByHash(ctx context.Context, tokenHash []byte) (Session, User, error) {
	sess := Session{TokenHash: tokenHash}
	user, err := scanUser(s.pool.QueryRow(ctx,
		`SELECT u.id, u.username, u.display_name, u.role, u.created_at, u.last_login_at,
		        u.totp_secret IS NOT NULL, s.user_id, s.created_at, s.last_seen_at, s.expires_at
		 FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = $1`, tokenHash),
		&sess.UserID, &sess.CreatedAt, &sess.LastSeenAt, &sess.ExpiresAt)
	if err != nil {
		return Session{}, User{}, err
	}
	return sess, user, nil
}

// TouchSession implements Store.
func (s *PostgresStore) TouchSession(ctx context.Context, tokenHash []byte, at time.Time) error {
	_, err := s.pool.Exec(ctx, "UPDATE sessions SET last_seen_at = $2 WHERE token_hash = $1", tokenHash, at)
	return err
}

// DeleteSession implements Store.
func (s *PostgresStore) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM sessions WHERE token_hash = $1", tokenHash)
	return err
}

// DeleteUserSessions implements Store.
func (s *PostgresStore) DeleteUserSessions(ctx context.Context, userID int64, keep []byte) error {
	_, err := s.pool.Exec(ctx,
		"DELETE FROM sessions WHERE user_id = $1 AND ($2::bytea IS NULL OR token_hash <> $2)", userID, keep)
	return err
}

// DeleteExpiredSessions implements Store.
func (s *PostgresStore) DeleteExpiredSessions(ctx context.Context, now, idleSince time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx,
		"DELETE FROM sessions WHERE expires_at <= $1 OR last_seen_at <= $2", now, idleSince)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
