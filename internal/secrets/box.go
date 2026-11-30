package secrets

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// KeyFile is the name of the encryption key file in the data directory.
const KeyFile = "secret.key"

// keyBytes is the size of the encryption key (AES-256).
const keyBytes = 32

// boxVersion is the first byte of every sealed value. It identifies the
// format, so the format can change later without guessing.
const boxVersion = 1

// ErrDecrypt reports a value that cannot be decrypted with the key: it was
// encrypted with another key, was changed, or is not a sealed value at all.
var ErrDecrypt = errors.New("cannot decrypt the stored secret; was the encryption key replaced?")

// Box encrypts small secrets, such as TOTP keys, before they are stored in
// PostgreSQL. It uses AES-256-GCM with a random nonce per value. A Box is
// safe for concurrent use.
//
// A sealed value is a version byte, the nonce, and the ciphertext with its
// authentication tag. Callers pass associated data that names what the value
// is and whose it is (for example "totp:42"), so a sealed value copied to
// another row does not decrypt.
type Box struct {
	aead cipher.AEAD
}

// NewBox returns a Box that uses a 32-byte key.
func NewBox(key []byte) (*Box, error) {
	if len(key) != keyBytes {
		return nil, fmt.Errorf("encryption key must be %d bytes, not %d", keyBytes, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// LoadOrCreateBox reads the encryption key from path, creating the file with
// a new random key if it does not exist. The file holds the key in hex and is
// readable only by its owner.
//
// The key protects secrets stored in PostgreSQL, so a database backup alone
// does not reveal them. Keep the key file with the data directory, and back
// it up separately from the database: without it, those secrets cannot be
// decrypted.
func LoadOrCreateBox(path string) (*Box, error) {
	key, err := readKey(path)
	if errors.Is(err, fs.ErrNotExist) {
		key, err = createKey(path)
	}
	if err != nil {
		return nil, err
	}
	return NewBox(key)
}

func readKey(path string) ([]byte, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // The path comes from the operator's configuration.
	if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(string(bytes.TrimSpace(raw)))
	if err != nil || len(key) != keyBytes {
		return nil, fmt.Errorf("%s does not hold a %d-byte hex key", path, keyBytes)
	}
	return key, nil
}

// createKey writes a new key to path. If another process created the file
// first, its key is used instead.
func createKey(path string) ([]byte, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("create directory for the encryption key: %w", err)
	}
	key := make([]byte, keyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate encryption key: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // See readKey.
	if errors.Is(err, fs.ErrExist) {
		return readKey(path)
	}
	if err != nil {
		return nil, fmt.Errorf("create encryption key: %w", err)
	}
	if _, err := f.WriteString(hex.EncodeToString(key) + "\n"); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("write encryption key: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("write encryption key: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("write encryption key: %w", err)
	}
	return key, nil
}

// Seal encrypts plaintext, binding it to associatedData.
func (b *Box) Seal(plaintext, associatedData []byte) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	out := make([]byte, 0, 1+len(nonce)+len(plaintext)+b.aead.Overhead())
	out = append(out, boxVersion)
	out = append(out, nonce...)
	return b.aead.Seal(out, nonce, plaintext, associatedData), nil
}

// Open decrypts a value from Seal. It returns ErrDecrypt if the value was not
// sealed with this key and associatedData, or was changed.
func (b *Box) Open(sealed, associatedData []byte) ([]byte, error) {
	nonceSize := b.aead.NonceSize()
	if len(sealed) < 1+nonceSize+b.aead.Overhead() || sealed[0] != boxVersion {
		return nil, ErrDecrypt
	}
	plaintext, err := b.aead.Open(nil, sealed[1:1+nonceSize], sealed[1+nonceSize:], associatedData)
	if err != nil {
		return nil, ErrDecrypt
	}
	return plaintext, nil
}
