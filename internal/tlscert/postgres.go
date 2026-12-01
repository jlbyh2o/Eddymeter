package tlscert

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jlbyh2o/Flowalyzer/internal/secrets"
)

// SettingsKey is the key of the certificate in the settings table.
const SettingsKey = "tls.certificate"

// Associated data for the sealed private keys (see secrets.Box), so a key
// copied from one field to the other does not decrypt.
const (
	keyAssociatedData         = "tls:key"
	fallbackKeyAssociatedData = "tls:key:fallback"
)

// PostgresStore keeps the certificate in the PostgreSQL settings table,
// with its private key encrypted.
type PostgresStore struct {
	pool *pgxpool.Pool
	box  *secrets.Box
}

// NewPostgresStore returns a store that uses pool and encrypts private keys
// with box.
func NewPostgresStore(pool *pgxpool.Pool, box *secrets.Box) *PostgresStore {
	return &PostgresStore{pool: pool, box: box}
}

var _ Store = (*PostgresStore)(nil)

// record is the stored JSON value.
type record struct {
	Certificate string `json:"certificate"`
	// PrivateKey is a plaintext PEM key, written by versions before keys
	// were encrypted. Load encrypts it.
	PrivateKey string `json:"private_key,omitempty"`
	// SealedKey is the PEM key sealed with secrets.Box.
	SealedKey  []byte  `json:"sealed_private_key,omitempty"`
	SelfSigned bool    `json:"self_signed"`
	Fallback   *record `json:"self_signed_fallback,omitempty"`
}

// Load implements Store. A private key that cannot be decrypted is reported
// in Stored.KeyError, not as an error, so the Manager can serve a temporary
// certificate. A key stored in plaintext by an earlier version is encrypted.
func (s *PostgresStore) Load(ctx context.Context) (Stored, bool, error) {
	stored, plaintext, ok, err := s.loadFrom(ctx, s.pool)
	if err != nil || !ok {
		return Stored{}, ok, err
	}
	if plaintext {
		if err := s.Save(ctx, stored); err != nil {
			return Stored{}, false, fmt.Errorf("encrypt the stored TLS private key: %w", err)
		}
	}
	return stored, true, nil
}

// db is a connection pool or a transaction.
type db interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// loadFrom reads the stored certificate with q. plaintext reports a key
// stored unencrypted by an earlier version.
func (s *PostgresStore) loadFrom(ctx context.Context, q db) (stored Stored, plaintext, ok bool, err error) {
	var raw []byte
	err = q.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1", SettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Stored{}, false, false, nil
	}
	if err != nil {
		return Stored{}, false, false, err
	}
	var rec record
	// A malformed value is returned as an empty certificate, which the
	// Manager cannot parse and so replaces.
	_ = json.Unmarshal(raw, &rec)
	stored = s.fromRecord(rec, keyAssociatedData)
	if rec.Fallback != nil {
		fallback := s.fromRecord(*rec.Fallback, fallbackKeyAssociatedData)
		stored.Fallback = &fallback
	}
	plaintext = rec.PrivateKey != "" || (rec.Fallback != nil && rec.Fallback.PrivateKey != "")
	return stored, plaintext, true, nil
}

// RestoreUploaded stores an uploaded certificate chain and key from a
// configuration backup in tx, keeping the self-signed certificate in use as
// its fallback, as an upload does. Check them with CheckPair first. Call
// Manager.Reload after tx commits to start serving them.
func (s *PostgresStore) RestoreUploaded(ctx context.Context, tx pgx.Tx, certPEM, keyPEM string) error {
	cur, _, ok, err := s.loadFrom(ctx, tx)
	if err != nil {
		return fmt.Errorf("load TLS certificate: %w", err)
	}
	next := Stored{CertificatePEM: certPEM, PrivateKeyPEM: keyPEM}
	if ok {
		next.Fallback = fallbackOf(cur)
	}
	return s.saveTo(ctx, tx, next)
}

func (s *PostgresStore) fromRecord(rec record, associatedData string) Stored {
	stored := Stored{CertificatePEM: rec.Certificate, PrivateKeyPEM: rec.PrivateKey, SelfSigned: rec.SelfSigned}
	if len(rec.SealedKey) > 0 {
		key, err := s.box.Open(rec.SealedKey, []byte(associatedData))
		if err != nil {
			stored.KeyError = fmt.Errorf("the private key cannot be decrypted: %w", err)
			stored.sealedKey = string(rec.SealedKey)
		} else {
			stored.PrivateKeyPEM = string(key)
		}
	}
	return stored
}

func (s *PostgresStore) toRecord(stored Stored, associatedData string) (record, error) {
	rec := record{Certificate: stored.CertificatePEM, SelfSigned: stored.SelfSigned}
	if stored.PrivateKeyPEM != "" {
		sealed, err := s.box.Seal([]byte(stored.PrivateKeyPEM), []byte(associatedData))
		if err != nil {
			return record{}, err
		}
		rec.SealedKey = sealed
	} else if stored.sealedKey != "" {
		// Keep a key that could not be decrypted, so an admin can still
		// restore the encryption key that reads it.
		rec.SealedKey = []byte(stored.sealedKey)
	}
	return rec, nil
}

// Save implements Store.
func (s *PostgresStore) Save(ctx context.Context, stored Stored) error {
	return s.saveTo(ctx, s.pool, stored)
}

func (s *PostgresStore) saveTo(ctx context.Context, q db, stored Stored) error {
	rec, err := s.toRecord(stored, keyAssociatedData)
	if err != nil {
		return err
	}
	if stored.Fallback != nil {
		fallback, err := s.toRecord(*stored.Fallback, fallbackKeyAssociatedData)
		if err != nil {
			return err
		}
		rec.Fallback = &fallback
	}
	raw, err := json.Marshal(rec) //nolint:gosec // PrivateKey is always empty here; the key is sealed.
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx,
		`INSERT INTO settings (key, value, updated_at) VALUES ($1, $2, now())
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		SettingsKey, raw)
	return err
}
