package auth

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// RequireTwoFactorKey is the settings table key of the two-factor policy.
const RequireTwoFactorKey = "auth.require_two_factor"

// TwoFactor implements Store.
func (s *PostgresStore) TwoFactor(ctx context.Context, userID int64) (TwoFactor, error) {
	var tf TwoFactor
	err := s.pool.QueryRow(ctx,
		`SELECT totp_secret, totp_pending_secret, totp_last_step,
		        (SELECT count(*) FROM recovery_codes WHERE user_id = u.id AND used_at IS NULL)
		 FROM users u WHERE id = $1`, userID).
		Scan(&tf.Secret, &tf.PendingSecret, &tf.LastStep, &tf.RecoveryCodesLeft)
	if errors.Is(err, pgx.ErrNoRows) {
		return TwoFactor{}, ErrNotFound
	}
	return tf, err
}

// SetPendingTOTP implements Store.
func (s *PostgresStore) SetPendingTOTP(ctx context.Context, userID int64, sealed []byte) error {
	tag, err := s.pool.Exec(ctx,
		"UPDATE users SET totp_pending_secret = $2, updated_at = now() WHERE id = $1", userID, sealed)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// EnableTOTP implements Store.
func (s *PostgresStore) EnableTOTP(ctx context.Context, userID int64, sealed []byte, step int64, codeHashes [][]byte) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var enabled bool
		err := tx.QueryRow(ctx,
			"SELECT totp_secret IS NOT NULL FROM users WHERE id = $1 FOR UPDATE", userID).Scan(&enabled)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if enabled {
			return ErrTwoFactorEnabled
		}
		_, err = tx.Exec(ctx,
			`UPDATE users SET totp_secret = $2, totp_pending_secret = NULL, totp_enabled_at = now(),
			   totp_last_step = $3, updated_at = now()
			 WHERE id = $1`, userID, sealed, step)
		if err != nil {
			return err
		}
		return replaceRecoveryCodes(ctx, tx, userID, codeHashes)
	})
}

func replaceRecoveryCodes(ctx context.Context, tx pgx.Tx, userID int64, codeHashes [][]byte) error {
	if _, err := tx.Exec(ctx, "DELETE FROM recovery_codes WHERE user_id = $1", userID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx,
		"INSERT INTO recovery_codes (user_id, code_hash) SELECT $1, unnest($2::bytea[])", userID, codeHashes)
	return err
}

// DisableTOTP implements Store.
func (s *PostgresStore) DisableTOTP(ctx context.Context, userID int64) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`UPDATE users SET totp_secret = NULL, totp_pending_secret = NULL, totp_enabled_at = NULL,
			   totp_last_step = 0, updated_at = now()
			 WHERE id = $1`, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		_, err = tx.Exec(ctx, "DELETE FROM recovery_codes WHERE user_id = $1", userID)
		return err
	})
}

// UseTOTPStep implements Store.
func (s *PostgresStore) UseTOTPStep(ctx context.Context, userID int64, step int64) (bool, error) {
	tag, err := s.pool.Exec(ctx,
		"UPDATE users SET totp_last_step = $2 WHERE id = $1 AND totp_secret IS NOT NULL AND totp_last_step < $2",
		userID, step)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// ReplaceRecoveryCodes implements Store.
func (s *PostgresStore) ReplaceRecoveryCodes(ctx context.Context, userID int64, codeHashes [][]byte) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var enabled bool
		err := tx.QueryRow(ctx,
			"SELECT totp_secret IS NOT NULL FROM users WHERE id = $1 FOR UPDATE", userID).Scan(&enabled)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !enabled {
			return ErrTwoFactorNotEnabled
		}
		return replaceRecoveryCodes(ctx, tx, userID, codeHashes)
	})
}

// UseRecoveryCode implements Store.
func (s *PostgresStore) UseRecoveryCode(ctx context.Context, userID int64, codeHash []byte, at time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx,
		"UPDATE recovery_codes SET used_at = $3 WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL",
		userID, codeHash, at)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// RequireTwoFactor implements Store.
func (s *PostgresStore) RequireTwoFactor(ctx context.Context) (bool, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1", RequireTwoFactorKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var required bool
	if err := json.Unmarshal(raw, &required); err != nil {
		// Fail closed: a damaged value keeps two-factor required.
		return true, nil
	}
	return required, nil
}

// SetRequireTwoFactor implements Store.
func (s *PostgresStore) SetRequireTwoFactor(ctx context.Context, required bool) error {
	raw, err := json.Marshal(required)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx,
		`INSERT INTO settings (key, value, updated_at) VALUES ($1, $2, now())
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		RequireTwoFactorKey, raw)
	return err
}
