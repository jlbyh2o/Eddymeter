package auth

import (
	"context"
	"strings"
	"testing"
)

var testParams = Params{Memory: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}

func TestHashAndVerify(t *testing.T) {
	encoded, err := HashPassword("correct horse battery", testParams)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$v=19$m=64,t=1,p=1$") {
		t.Errorf("encoded hash %q does not record the parameters", encoded)
	}

	ok, p, err := VerifyPassword(encoded, "correct horse battery")
	if err != nil || !ok {
		t.Fatalf("VerifyPassword(correct) = %v, %v; want true", ok, err)
	}
	if p != testParams {
		t.Errorf("params = %+v, want %+v", p, testParams)
	}

	ok, _, err = VerifyPassword(encoded, "wrong horse battery")
	if err != nil || ok {
		t.Errorf("VerifyPassword(wrong) = %v, %v; want false", ok, err)
	}
}

func TestHashUsesRandomSalt(t *testing.T) {
	a, _ := HashPassword("same password here", testParams)
	b, _ := HashPassword("same password here", testParams)
	if a == b {
		t.Error("two hashes of the same password are identical")
	}
}

func TestDefaultParamsVerify(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	encoded, err := HashPassword("a reasonably long password", DefaultParams)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(encoded, "$m=65536,t=3,p=4$") {
		t.Errorf("encoded %q, want the default parameters", encoded)
	}
	if ok, _, err := VerifyPassword(encoded, "a reasonably long password"); err != nil || !ok {
		t.Errorf("VerifyPassword = %v, %v", ok, err)
	}
}

func TestVerifyRejectsMalformedHashes(t *testing.T) {
	salt := b64.EncodeToString(make([]byte, 16))
	key := b64.EncodeToString(make([]byte, 32))
	tests := map[string]string{
		"empty":           "",
		"bcrypt":          "$2a$10$abcdefghijklmnopqrstuuJ0F5n3iR5nW6s3G6bQh0e0b3V6c7K2",
		"argon2i":         "$argon2i$v=19$m=64,t=1,p=1$" + salt + "$" + key,
		"wrong version":   "$argon2id$v=16$m=64,t=1,p=1$" + salt + "$" + key,
		"bad params":      "$argon2id$v=19$m=x,t=1,p=1$" + salt + "$" + key,
		"huge memory":     "$argon2id$v=19$m=99999999,t=1,p=1$" + salt + "$" + key,
		"zero iterations": "$argon2id$v=19$m=64,t=0,p=1$" + salt + "$" + key,
		"short key":       "$argon2id$v=19$m=64,t=1,p=1$" + salt + "$" + b64.EncodeToString(make([]byte, 4)),
		"bad base64":      "$argon2id$v=19$m=64,t=1,p=1$!!!$" + key,
		"extra field":     "$argon2id$v=19$m=64,t=1,p=1$" + salt + "$" + key + "$x",
	}
	for name, encoded := range tests {
		t.Run(name, func(t *testing.T) {
			if ok, _, err := VerifyPassword(encoded, "password"); err == nil || ok {
				t.Errorf("VerifyPassword = %v, %v; want an error", ok, err)
			}
		})
	}
}

func TestHasherReportsRehash(t *testing.T) {
	old, _ := HashPassword("password password", testParams)
	stronger := testParams
	stronger.Iterations = 2
	h := newHasher(stronger, 1)
	ok, rehash, err := h.verify(context.Background(), old, "password password")
	if err != nil || !ok || !rehash {
		t.Errorf("verify = %v, %v, %v; want match and rehash", ok, rehash, err)
	}

	current, _ := h.hash(context.Background(), "password password")
	if _, rehash, _ := h.verify(context.Background(), current, "password password"); rehash {
		t.Error("verify wants a rehash of a hash with the current parameters")
	}
}

func TestHasherHonorsContext(t *testing.T) {
	h := newHasher(testParams, 1)
	if err := h.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.hash(ctx, "password password"); err == nil {
		t.Error("hash succeeded while all slots were busy and the context was canceled")
	}
	h.release()
}
