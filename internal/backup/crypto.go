package backup

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// encryption describes how the secrets are encrypted.
type encryption struct {
	KDF         string `json:"kdf"`
	Salt        []byte `json:"salt"`
	MemoryKiB   uint32 `json:"memory_kib"`
	Iterations  uint32 `json:"iterations"`
	Parallelism uint8  `json:"parallelism"`
	Cipher      string `json:"cipher"`
	// KeyCheck is an HMAC made with a key derived from the passphrase, so
	// a wrong passphrase is told apart from a changed file.
	KeyCheck []byte `json:"key_check"`
}

const (
	kdfArgon2id   = "argon2id"
	cipherAES256G = "aes-256-gcm"
	saltBytes     = 16
	keyCheckLabel = "eddymeter config backup key check"
)

// The project was called Flowalyzer before its first release. Version 1
// backups made under that name carry it in the format identifier, the
// version member (see file.LegacyVersion), and the key check label, all of
// which the passphrase authenticates. Restore still reads them, so an
// install set up under the old name can move over by backup and restore.
const (
	legacyFormat        = "flowalyzer-config-backup"
	legacyKeyCheckLabel = "flowalyzer config backup key check"
)

// kdfParams are the Argon2id parameters new backups use: those of RFC 9106's
// second recommended option, as for passwords.
var kdfParams = encryption{
	KDF:         kdfArgon2id,
	MemoryKiB:   64 * 1024,
	Iterations:  3,
	Parallelism: 4,
	Cipher:      cipherAES256G,
}

// Bounds on the parameters read from a backup, so a crafted file can't make
// key derivation use excessive memory or time. Restoring needs no sign-in,
// so this matters.
const (
	maxMemoryKiB   = 256 * 1024
	minMemoryKiB   = 8 * 1024
	maxIterations  = 10
	maxParallelism = 16
)

// CheckPassphrase checks a passphrase chosen for a new backup.
func CheckPassphrase(passphrase string) error {
	switch {
	case !utf8.ValidString(passphrase):
		return invalid("The passphrase is not valid text.")
	case utf8.RuneCountInString(passphrase) < MinPassphraseLength:
		return invalid("Use a passphrase of at least %d characters.", MinPassphraseLength)
	case len(passphrase) > MaxPassphraseLength:
		return invalid("Use a passphrase of at most %d bytes.", MaxPassphraseLength)
	}
	return nil
}

// keys holds the keys derived from a passphrase.
type keys struct {
	aead  cipher.AEAD
	check []byte
}

func deriveKeys(passphrase string, enc encryption, label string) (keys, error) {
	raw := argon2.IDKey([]byte(passphrase), enc.Salt, enc.Iterations, enc.MemoryKiB, enc.Parallelism, 64)
	block, err := aes.NewCipher(raw[:32])
	if err != nil {
		return keys{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return keys{}, err
	}
	mac := hmac.New(sha256.New, raw[32:])
	mac.Write([]byte(label))
	return keys{aead: aead, check: mac.Sum(nil)}, nil
}

// header is the part of a backup that is read before decrypting it.
type header struct {
	Version          int
	EddymeterVersion string
	CreatedAt        time.Time
}

// associatedData binds the encrypted secrets to the header and the data, so
// changing either makes decryption fail. The data is hashed in compact form,
// so reformatting the file (changing only whitespace) is harmless.
func associatedData(f *file) []byte {
	var compact bytes.Buffer
	_ = json.Compact(&compact, f.Data) // f.Data was decoded as JSON, so it is valid.
	sum := sha256.Sum256(compact.Bytes())
	if f.Format == legacyFormat {
		ad, _ := json.Marshal(struct {
			Format     string `json:"format"`
			Version    int    `json:"version"`
			AppVersion string `json:"flowalyzer_version"`
			CreatedAt  string `json:"created_at"`
			DataSHA256 string `json:"data_sha256"`
		}{f.Format, f.Version, f.LegacyVersion, f.CreatedAt, hex.EncodeToString(sum[:])})
		return ad
	}
	ad, _ := json.Marshal(struct {
		Format           string `json:"format"`
		Version          int    `json:"version"`
		EddymeterVersion string `json:"eddymeter_version"`
		CreatedAt        string `json:"created_at"`
		DataSHA256       string `json:"data_sha256"`
	}{f.Format, f.Version, f.EddymeterVersion, f.CreatedAt, hex.EncodeToString(sum[:])})
	return ad
}

// seal encrypts the backup's data and secrets under passphrase and returns
// the file.
func seal(data *Data, sec *Secrets, passphrase, eddymeterVersion string, now time.Time) ([]byte, error) {
	if err := CheckPassphrase(passphrase); err != nil {
		return nil, err
	}
	dataJSON, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	// Password hashes go with the secrets, under the passphrase.
	withHashes := *sec
	withHashes.PasswordHashes = make(map[int64]string, len(data.Users))
	for _, u := range data.Users {
		withHashes.PasswordHashes[u.ID] = u.PasswordHash
	}
	secretsJSON, err := json.Marshal(&withHashes)
	if err != nil {
		return nil, err
	}
	enc := kdfParams
	enc.Salt = make([]byte, saltBytes)
	if _, err := rand.Read(enc.Salt); err != nil {
		return nil, err
	}
	k, err := deriveKeys(passphrase, enc, keyCheckLabel)
	if err != nil {
		return nil, err
	}
	enc.KeyCheck = k.check

	f := file{
		Format:           Format,
		Version:          Version,
		EddymeterVersion: eddymeterVersion,
		CreatedAt:        now.UTC().Format(time.RFC3339),
		Encryption:       enc,
		Data:             dataJSON,
	}
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	f.Secrets = k.aead.Seal(nonce, nonce, secretsJSON, associatedData(&f))

	out, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// open parses a backup file, checks the passphrase, decrypts the secrets,
// and migrates data and secrets to the current version. It doesn't check
// the configuration itself; see validate.
func open(raw []byte, passphrase string) (header, *Data, *Secrets, error) {
	if len(raw) > MaxFileBytes {
		return header{}, nil, nil, invalid("The file is too large to be a configuration backup; the limit is %d MB.", MaxFileBytes>>20)
	}
	var f file
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&f); err != nil {
		return header{}, nil, nil, invalid("This is not an Eddymeter configuration backup.")
	}
	label := keyCheckLabel
	switch {
	case f.Format == Format:
		f.LegacyVersion = ""
	case f.Format == legacyFormat && f.Version == 1:
		f.EddymeterVersion = f.LegacyVersion
		label = legacyKeyCheckLabel
	default:
		return header{}, nil, nil, invalid("This is not an Eddymeter configuration backup.")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return header{}, nil, nil, invalid("This is not an Eddymeter configuration backup.")
	}
	if f.Version > Version {
		return header{}, nil, nil, invalid(
			"This backup was made by a newer version of Eddymeter (%s, backup format %d); this version reads formats up to %d. Upgrade Eddymeter, then restore it.",
			orUnknown(f.EddymeterVersion), f.Version, Version)
	}
	if f.Version < 1 {
		return header{}, nil, nil, invalid("The backup's format version (%d) is not valid.", f.Version)
	}
	created, err := time.Parse(time.RFC3339, f.CreatedAt)
	if err != nil {
		return header{}, nil, nil, ErrTampered
	}
	h := header{Version: f.Version, EddymeterVersion: f.EddymeterVersion, CreatedAt: created.UTC()}

	enc := f.Encryption
	switch {
	case enc.KDF != kdfArgon2id || enc.Cipher != cipherAES256G:
		return header{}, nil, nil, invalid("The backup is encrypted in a way this version of Eddymeter doesn't support.")
	case len(enc.Salt) < 8 || len(enc.Salt) > 64 || len(enc.KeyCheck) != sha256.Size,
		enc.MemoryKiB < minMemoryKiB || enc.MemoryKiB > maxMemoryKiB,
		enc.Iterations < 1 || enc.Iterations > maxIterations,
		enc.Parallelism < 1 || enc.Parallelism > maxParallelism:
		return header{}, nil, nil, ErrTampered
	}
	if passphrase == "" || len(passphrase) > MaxPassphraseLength {
		return header{}, nil, nil, ErrWrongPassphrase
	}
	k, err := deriveKeys(passphrase, enc, label)
	if err != nil {
		return header{}, nil, nil, err
	}
	if !hmac.Equal(k.check, enc.KeyCheck) {
		return header{}, nil, nil, ErrWrongPassphrase
	}
	nonceSize := k.aead.NonceSize()
	if len(f.Secrets) < nonceSize+k.aead.Overhead() {
		return header{}, nil, nil, ErrTampered
	}
	secretsJSON, err := k.aead.Open(nil, f.Secrets[:nonceSize], f.Secrets[nonceSize:], associatedData(&f))
	if err != nil {
		return header{}, nil, nil, ErrTampered
	}

	dataJSON, secretsJSON, err := migrate(f.Version, f.Data, secretsJSON)
	if err != nil {
		return header{}, nil, nil, err
	}
	var data Data
	if err := strictUnmarshal(dataJSON, &data); err != nil {
		return header{}, nil, nil, invalid("The backup's contents can't be read: %v.", err)
	}
	var sec Secrets
	if err := strictUnmarshal(secretsJSON, &sec); err != nil {
		return header{}, nil, nil, invalid("The backup's secrets can't be read: %v.", err)
	}
	for i := range data.Users {
		u := &data.Users[i]
		u.PasswordHash = sec.PasswordHashes[u.ID]
	}
	if len(sec.PasswordHashes) != len(data.Users) {
		return header{}, nil, nil, invalid("The backup's password hashes don't match its users.")
	}
	sec.PasswordHashes = nil
	return h, &data, &sec, nil
}

func strictUnmarshal(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after the JSON value")
	}
	return nil
}

func orUnknown(s string) string {
	if strings.TrimSpace(s) == "" {
		return "unknown version"
	}
	return s
}

// migration converts the data and secrets of one version to the next.
type migration func(data, secrets json.RawMessage) (json.RawMessage, json.RawMessage, error)

// migrations maps a version to the migration from it to the next version.
// Version 1 is the first, so there are none yet. When the layout changes,
// bump Version, keep the old layout's reading here, and add a migration
// from the old version.
var migrations = map[int]migration{}

// migrate converts data and secrets of version v to the current version.
func migrate(v int, data, secrets json.RawMessage) (json.RawMessage, json.RawMessage, error) {
	for ; v < Version; v++ {
		m, ok := migrations[v]
		if !ok {
			return nil, nil, fmt.Errorf("no migration from backup format %d", v)
		}
		var err error
		if data, secrets, err = m(data, secrets); err != nil {
			return nil, nil, invalid("The backup can't be converted from format %d: %v.", v, err)
		}
	}
	return data, secrets, nil
}
