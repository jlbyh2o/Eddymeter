package auth

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // RFC 6238 TOTP uses HMAC-SHA-1, which authenticator apps expect.
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"hash"
	"net/url"
	"strings"
	"time"
)

// TOTP parameters (RFC 6238). These are the defaults every authenticator app
// supports: HMAC-SHA-1, six digits, and a 30-second time step.
const (
	totpDigits = 6
	totpPeriod = 30 * time.Second
	// totpSkew is how many time steps before and after the current one are
	// accepted, to allow for clock drift and typing time.
	totpSkew = 1
	// totpSecretBytes is the size of a TOTP key: 160 bits, the length RFC
	// 4226 recommends for HMAC-SHA-1.
	totpSecretBytes = 20
	// totpIssuer names the account in authenticator apps.
	totpIssuer = "Flowalyzer"
)

// base32NoPad encodes TOTP keys the way authenticator apps expect them.
var base32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

// hotp computes an HOTP value (RFC 4226 section 5.3) for counter, with the
// given hash function and number of digits.
func hotp(newHash func() hash.Hash, key []byte, counter uint64, digits int) string {
	mac := hmac.New(newHash, key)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac.Write(msg[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	bin := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	mod := uint32(1)
	for range digits {
		mod *= 10
	}
	code := []byte(strings.Repeat("0", digits))
	v := bin % mod
	for i := digits - 1; i >= 0; i-- {
		code[i] = byte('0' + v%10)
		v /= 10
	}
	return string(code)
}

// totpStep returns the RFC 6238 time step (T) that contains t.
func totpStep(t time.Time) int64 {
	return t.Unix() / int64(totpPeriod/time.Second)
}

// totpCode returns the code for one time step.
func totpCode(key []byte, step int64) string {
	return hotp(sha1.New, key, uint64(step), totpDigits) //nolint:gosec // Steps are never negative.
}

// normalizeTOTPCode removes spaces and dashes that people type or paste
// with a code. It returns "" if the result is not six digits.
func normalizeTOTPCode(code string) string {
	code = strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '\t' {
			return -1
		}
		return r
	}, code)
	if len(code) != totpDigits {
		return ""
	}
	for _, c := range []byte(code) {
		if c < '0' || c > '9' {
			return ""
		}
	}
	return code
}

// matchTOTP checks code against the steps around now and returns the
// earliest matching step after lastStep. Steps at or before lastStep were
// already used, so their codes are rejected; that stops a code from being
// replayed within its validity window.
func matchTOTP(key []byte, code string, now time.Time, lastStep int64) (int64, bool) {
	code = normalizeTOTPCode(code)
	if code == "" {
		return 0, false
	}
	current := totpStep(now)
	var found int64
	var ok bool
	// Check every candidate, so the time taken does not depend on which
	// step matched.
	for step := current - totpSkew; step <= current+totpSkew; step++ {
		match := subtle.ConstantTimeCompare([]byte(totpCode(key, step)), []byte(code)) == 1
		if match && step > lastStep && !ok {
			found, ok = step, true
		}
	}
	return found, ok
}

// totpURI returns the otpauth:// URI that authenticator apps read from the
// enrollment QR code. The format is the de facto standard first defined by
// Google Authenticator.
func totpURI(account string, key []byte) string {
	q := url.Values{}
	q.Set("secret", base32NoPad.EncodeToString(key))
	q.Set("issuer", totpIssuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	label := url.PathEscape(totpIssuer) + ":" + url.PathEscape(account)
	return "otpauth://totp/" + label + "?" + q.Encode()
}
