package auth

import "time"

// TOTPCodeAt returns the TOTP code for a base32 key at t, for tests.
func TOTPCodeAt(secret string, t time.Time) string {
	key, err := base32NoPad.DecodeString(secret)
	if err != nil {
		panic(err)
	}
	return totpCode(key, totpStep(t))
}
