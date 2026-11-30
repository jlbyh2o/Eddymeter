package auth

import (
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"hash"
	"net/url"
	"testing"
	"time"
)

// RFC 4226 Appendix D: HOTP values for the ASCII key "12345678901234567890".
func TestHOTPVectors(t *testing.T) {
	key := []byte("12345678901234567890")
	want := []string{"755224", "287082", "359152", "969429", "338314", "254676", "287922", "162583", "399871", "520489"}
	for counter, code := range want {
		if got := hotp(sha1.New, key, uint64(counter), 6); got != code {
			t.Errorf("HOTP(%d) = %s, want %s", counter, got, code)
		}
	}
}

// RFC 6238 Appendix B: TOTP values with eight digits, for each hash.
func TestTOTPVectors(t *testing.T) {
	keys := map[string][]byte{
		"SHA1":   []byte("12345678901234567890"),
		"SHA256": []byte("12345678901234567890123456789012"),
		"SHA512": []byte("1234567890123456789012345678901234567890123456789012345678901234"),
	}
	hashes := map[string]func() hash.Hash{"SHA1": sha1.New, "SHA256": sha256.New, "SHA512": sha512.New}
	vectors := []struct {
		unix int64
		mode string
		code string
	}{
		{59, "SHA1", "94287082"},
		{59, "SHA256", "46119246"},
		{59, "SHA512", "90693936"},
		{1111111109, "SHA1", "07081804"},
		{1111111109, "SHA256", "68084774"},
		{1111111109, "SHA512", "25091201"},
		{1111111111, "SHA1", "14050471"},
		{1111111111, "SHA256", "67062674"},
		{1111111111, "SHA512", "99943326"},
		{1234567890, "SHA1", "89005924"},
		{1234567890, "SHA256", "91819424"},
		{1234567890, "SHA512", "93441116"},
		{2000000000, "SHA1", "69279037"},
		{2000000000, "SHA256", "90698825"},
		{2000000000, "SHA512", "38618901"},
		{20000000000, "SHA1", "65353130"},
		{20000000000, "SHA256", "77737706"},
		{20000000000, "SHA512", "47863826"},
	}
	for _, v := range vectors {
		step := totpStep(time.Unix(v.unix, 0))
		got := hotp(hashes[v.mode], keys[v.mode], uint64(step), 8)
		if got != v.code {
			t.Errorf("TOTP %s at %d = %s, want %s", v.mode, v.unix, got, v.code)
		}
	}
	// The six-digit SHA-1 code used in production is the last six digits.
	if got := totpCode(keys["SHA1"], totpStep(time.Unix(59, 0))); got != "287082" {
		t.Errorf("totpCode = %s, want 287082", got)
	}
}

func TestMatchTOTP(t *testing.T) {
	key := []byte("12345678901234567890")
	now := time.Unix(1111111111, 0)
	step := totpStep(now)

	for _, offset := range []int64{-1, 0, 1} {
		code := totpCode(key, step+offset)
		got, ok := matchTOTP(key, code, now, 0)
		if !ok || got != step+offset {
			t.Errorf("offset %d: matchTOTP = %d, %v; want %d, true", offset, got, ok, step+offset)
		}
	}
	for _, offset := range []int64{-2, 2} {
		if _, ok := matchTOTP(key, totpCode(key, step+offset), now, 0); ok {
			t.Errorf("offset %d: code accepted outside the skew window", offset)
		}
	}

	// A code from a step that was already used is rejected.
	code := totpCode(key, step)
	if _, ok := matchTOTP(key, code, now, step); ok {
		t.Error("code for the last used step was accepted again")
	}
	if _, ok := matchTOTP(key, totpCode(key, step-1), now, step); ok {
		t.Error("code older than the last used step was accepted")
	}
	if got, ok := matchTOTP(key, totpCode(key, step+1), now, step); !ok || got != step+1 {
		t.Error("code for a later step was rejected")
	}

	// Spaces and dashes are ignored; other input is rejected.
	spaced := code[:3] + " " + code[3:]
	if _, ok := matchTOTP(key, spaced, now, 0); !ok {
		t.Error("code with a space was rejected")
	}
	for _, bad := range []string{"", "12345", "1234567", "abcdef", code + "0"} {
		if _, ok := matchTOTP(key, bad, now, 0); ok {
			t.Errorf("matchTOTP accepted %q", bad)
		}
	}
}

func TestTOTPURI(t *testing.T) {
	key := []byte("12345678901234567890")
	uri := totpURI("alice@example", key)
	u, err := url.Parse(uri)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "otpauth" || u.Host != "totp" || u.Path != "/Flowalyzer:alice@example" {
		t.Errorf("URI = %s", uri)
	}
	q := u.Query()
	if q.Get("secret") != "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ" || q.Get("issuer") != "Flowalyzer" ||
		q.Get("digits") != "6" || q.Get("period") != "30" || q.Get("algorithm") != "SHA1" {
		t.Errorf("query = %v", q)
	}
}
