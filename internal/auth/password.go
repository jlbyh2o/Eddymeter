package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Params are the argon2id cost parameters used to hash a password. They are
// recorded in each encoded hash, so they can be raised later without
// invalidating existing passwords.
type Params struct {
	// Memory is the memory cost in KiB.
	Memory uint32
	// Iterations is the number of passes over the memory.
	Iterations uint32
	// Parallelism is the number of lanes.
	Parallelism uint8
	// SaltLength and KeyLength are in bytes.
	SaltLength uint32
	KeyLength  uint32
}

// DefaultParams follow the second recommended option in RFC 9106, section 4:
// 64 MiB of memory, 3 passes, and 4 lanes. Hashing takes on the order of
// 100 ms on typical server hardware.
var DefaultParams = Params{
	Memory:      64 * 1024,
	Iterations:  3,
	Parallelism: 4,
	SaltLength:  16,
	KeyLength:   32,
}

// Limits on parameters read from a stored hash, so a corrupted value cannot
// make verification exhaust memory or CPU.
const (
	maxMemory     = 1024 * 1024 // 1 GiB
	maxIterations = 64
	minKeyLength  = 16
	maxKeyLength  = 128
	minSaltLength = 8
	maxSaltLength = 64
)

var errMalformedHash = errors.New("malformed password hash")

var b64 = base64.RawStdEncoding

// HashPassword hashes password with argon2id and returns it in the PHC string
// format: $argon2id$v=19$m=65536,t=3,p=4$<salt>$<hash>.
func HashPassword(password string, p Params) (string, error) {
	salt := make([]byte, p.SaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, p.Iterations, p.Memory, p.Parallelism, p.KeyLength)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.Memory, p.Iterations, p.Parallelism, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyPassword reports whether password matches the encoded hash, and the
// parameters the hash was made with. The comparison is constant-time.
func VerifyPassword(encoded, password string) (bool, Params, error) {
	p, salt, key, err := decodeHash(encoded)
	if err != nil {
		return false, Params{}, err
	}
	got := argon2.IDKey([]byte(password), salt, p.Iterations, p.Memory, p.Parallelism, p.KeyLength)
	return subtle.ConstantTimeCompare(got, key) == 1, p, nil
}

func decodeHash(encoded string) (Params, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return Params{}, nil, nil, errMalformedHash
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return Params{}, nil, nil, errMalformedHash
	}
	if version != argon2.Version {
		return Params{}, nil, nil, fmt.Errorf("unsupported argon2 version %d", version)
	}

	var p Params
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.Memory, &p.Iterations, &p.Parallelism); err != nil {
		return Params{}, nil, nil, errMalformedHash
	}
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return Params{}, nil, nil, errMalformedHash
	}
	key, err := b64.DecodeString(parts[5])
	if err != nil {
		return Params{}, nil, nil, errMalformedHash
	}
	p.SaltLength = uint32(len(salt)) //nolint:gosec // Bounded below.
	p.KeyLength = uint32(len(key))   //nolint:gosec // Bounded below.

	if p.Memory == 0 || p.Memory > maxMemory ||
		p.Iterations == 0 || p.Iterations > maxIterations ||
		p.Parallelism == 0 ||
		len(salt) < minSaltLength || len(salt) > maxSaltLength ||
		len(key) < minKeyLength || len(key) > maxKeyLength {
		return Params{}, nil, nil, errMalformedHash
	}
	return p, salt, key, nil
}

// hasher hashes and verifies passwords with a bound on how many run at once.
// Each argon2id call uses Params.Memory of RAM, so without the bound a burst
// of login requests could exhaust the host's memory.
type hasher struct {
	params Params
	slots  chan struct{}
}

func newHasher(p Params, concurrency int) *hasher {
	return &hasher{params: p, slots: make(chan struct{}, max(concurrency, 1))}
}

func (h *hasher) acquire(ctx context.Context) error {
	select {
	case h.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *hasher) release() { <-h.slots }

func (h *hasher) hash(ctx context.Context, password string) (string, error) {
	if err := h.acquire(ctx); err != nil {
		return "", err
	}
	defer h.release()
	return HashPassword(password, h.params)
}

// verify checks password against encoded. needsRehash is true when the hash
// was made with parameters other than the current ones.
func (h *hasher) verify(ctx context.Context, encoded, password string) (match, needsRehash bool, err error) {
	if err := h.acquire(ctx); err != nil {
		return false, false, err
	}
	defer h.release()
	match, p, err := VerifyPassword(encoded, password)
	if err != nil {
		return false, false, err
	}
	return match, p != h.params, nil
}
