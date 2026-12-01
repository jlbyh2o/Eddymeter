package tlscert

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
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
	var raw []byte
	err := s.pool.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1", SettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Stored{}, false, nil
	}
	if err != nil {
		return Stored{}, false, err
	}
	var rec record
	// A malformed value is returned as an empty certificate, which the
	// Manager cannot parse and so replaces.
	_ = json.Unmarshal(raw, &rec)
	stored := s.fromRecord(rec, keyAssociatedData)
	if rec.Fallback != nil {
		fallback := s.fromRecord(*rec.Fallback, fallbackKeyAssociatedData)
		stored.Fallback = &fallback
	}

	if rec.PrivateKey != "" || (rec.Fallback != nil && rec.Fallback.PrivateKey != "") {
		if err := s.Save(ctx, stored); err != nil {
			return Stored{}, false, fmt.Errorf("encrypt the stored TLS private key: %w", err)
		}
	}
	return stored, true, nil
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
	_, err = s.pool.Exec(ctx,
		`INSERT INTO settings (key, value, updated_at) VALUES ($1, $2, now())
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		SettingsKey, raw)
	return err
}
