// Package secrets generates the database passwords used by a Docker Compose
// installation, so nobody has to choose them by hand, and encrypts secrets
// that Flowalyzer stores in PostgreSQL (see Box).
package secrets

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// File names written by Init.
const (
	PostgresPasswordFile   = "postgres_password"
	ClickHousePasswordFile = "clickhouse_password"
)

// passwordBytes is the amount of randomness in each password (256 bits).
const passwordBytes = 32

// Init creates dir if needed and writes a random password to each secret file
// that does not exist yet. Existing files are never changed, so running Init
// again is safe. It returns the names of the files it created.
//
// The files are world-readable (0644) because the database containers and
// Flowalyzer run as different users. Keep dir in a volume that only those
// containers mount.
func Init(dir string) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // Readable by the database containers; see above.
		return nil, fmt.Errorf("create secrets directory: %w", err)
	}

	var created []string
	for _, name := range []string{PostgresPasswordFile, ClickHousePasswordFile} {
		ok, err := writeIfMissing(filepath.Join(dir, name))
		if err != nil {
			return created, err
		}
		if ok {
			created = append(created, name)
		}
	}
	return created, nil
}

func writeIfMissing(path string) (bool, error) {
	buf := make([]byte, passwordBytes)
	if _, err := rand.Read(buf); err != nil {
		return false, fmt.Errorf("generate password: %w", err)
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // See Init.
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("create %s: %w", filepath.Base(path), err)
	}
	if _, err := f.WriteString(hex.EncodeToString(buf)); err != nil {
		_ = f.Close()
		return false, fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	if err := f.Close(); err != nil {
		return false, fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	// The process umask may have narrowed the permissions.
	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // See Init.
		return false, fmt.Errorf("set permissions on %s: %w", filepath.Base(path), err)
	}
	return true, nil
}
