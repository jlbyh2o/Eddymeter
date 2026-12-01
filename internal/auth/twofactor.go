package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SecretBox encrypts TOTP keys before they are stored. secrets.Box is the
// production implementation.
type SecretBox interface {
	Seal(plaintext, associatedData []byte) ([]byte, error)
	Open(sealed, associatedData []byte) ([]byte, error)
}

// Two-factor limits.
const (
	// ChallengeTimeout is how long a user has to enter a code after the
	// password.
	ChallengeTimeout = 5 * time.Minute
	// RecoveryCodeCount is how many recovery codes a user gets.
	RecoveryCodeCount = 10
	// recoveryCodeBytes is the randomness in a recovery code (80 bits).
	recoveryCodeBytes = 10
	// maxChallenges bounds the memory pending sign-ins can use.
	maxChallenges = 10000
)

// DefaultCodeLimit throttles two-factor code attempts per user, separately
// from passwords, so knowing the password does not allow unlimited guesses
// at codes. After five failures each attempt doubles the wait, up to 15
// minutes.
var DefaultCodeLimit = LimitPolicy{FreeAttempts: 5, BaseDelay: 2 * time.Second, MaxDelay: 15 * time.Minute, ResetAfter: time.Hour}

// recoveryEncoding writes recovery codes in lowercase base32, which has no
// easily confused characters such as 0 and o or 1 and l.
var recoveryEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// challenge is a sign-in waiting for its second factor.
type challenge struct {
	userID    int64
	expiresAt time.Time
}

// challengeStore keeps pending sign-ins in memory. A restart forgets them,
// which only means entering the password again.
type challengeStore struct {
	mu sync.Mutex
	m  map[string]challenge
}

func (c *challengeStore) add(key string, ch challenge, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) >= maxChallenges {
		c.pruneLocked(now)
	}
	if len(c.m) >= maxChallenges {
		// Drop the challenge that expires first.
		var victim string
		var victimExpiry time.Time
		for k, v := range c.m {
			if victim == "" || v.expiresAt.Before(victimExpiry) {
				victim, victimExpiry = k, v.expiresAt
			}
		}
		delete(c.m, victim)
	}
	c.m[key] = ch
}

func (c *challengeStore) get(key string, now time.Time) (challenge, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch, ok := c.m[key]
	if ok && !now.Before(ch.expiresAt) {
		delete(c.m, key)
		return challenge{}, false
	}
	return ch, ok
}

func (c *challengeStore) remove(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, key)
}

func (c *challengeStore) prune(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked(now)
}

func (c *challengeStore) pruneLocked(now time.Time) {
	for k, v := range c.m {
		if !now.Before(v.expiresAt) {
			delete(c.m, k)
		}
	}
}

// policyCache caches the two-factor policy, which every authenticated
// request checks.
type policyCache struct {
	mu       sync.Mutex
	loaded   bool
	required bool
}

// startChallenge records a pending sign-in for user and returns the error
// that tells the caller to ask for a code.
func (s *Service) startChallenge(user User) error {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("generate sign-in challenge: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now()
	expires := now.Add(ChallengeTimeout)
	s.challenges.add(string(hashToken(token)), challenge{userID: user.ID, expiresAt: expires}, now)
	return &TwoFactorRequiredError{Challenge: token, ExpiresAt: expires}
}

// SecondFactor is a code that finishes a sign-in: either a TOTP code from an
// authenticator app or a recovery code.
type SecondFactor struct {
	Code         string
	RecoveryCode string
}

// LoginTwoFactor finishes a sign-in that Login answered with
// *TwoFactorRequiredError. It checks the code against the account and starts
// a session. It returns ErrChallengeExpired if the challenge is unknown or
// expired, ErrInvalidCode if the code is wrong or was already used, and
// *RateLimitError if too many codes have failed recently. When checking the
// code fails, it also returns the account the challenge is for, so the
// failed sign-in can be recorded; no session is started.
func (s *Service) LoginTwoFactor(ctx context.Context, challengeToken string, factor SecondFactor, remoteAddr string) (User, string, error) {
	if challengeToken == "" || len(challengeToken) > 2*tokenBytes {
		return User{}, "", ErrChallengeExpired
	}
	key := string(hashToken(challengeToken))
	ch, ok := s.challenges.get(key, s.now())
	if !ok {
		return User{}, "", ErrChallengeExpired
	}
	user, _, err := s.store.UserByID(ctx, ch.userID)
	if errors.Is(err, ErrNotFound) {
		s.challenges.remove(key)
		return User{}, "", ErrChallengeExpired
	}
	if err != nil {
		return User{}, "", err
	}
	if !user.TwoFactorEnabled {
		// An admin turned two-factor off since the password was checked.
		// Start over, so the sign-in follows the account's current state.
		s.challenges.remove(key)
		return User{}, "", ErrChallengeExpired
	}

	if err := s.checkSecondFactor(ctx, user, factor, remoteAddr); err != nil {
		// The account is returned so the failure can be recorded.
		return user, "", err
	}
	s.challenges.remove(key)
	s.users.reset(user.Username)

	token, err := s.startSession(ctx, &user)
	if err != nil {
		return User{}, "", err
	}
	return user, token, nil
}

// checkSecondFactor verifies a TOTP or recovery code for user, with
// throttling per user and per client address.
func (s *Service) checkSecondFactor(ctx context.Context, user User, factor SecondFactor, remoteAddr string) error {
	userKey := strconv.FormatInt(user.ID, 10)
	clientKey := clientKey(remoteAddr)
	if err := beginAttempt(s.codes, s.clients, userKey, clientKey); err != nil {
		return err
	}
	forgive := func() {
		s.codes.forgive(userKey)
		s.clients.forgive(clientKey)
	}

	var ok bool
	var err error
	method := "code"
	if strings.TrimSpace(factor.RecoveryCode) != "" {
		method = "recovery code"
		ok, err = s.useRecoveryCode(ctx, user.ID, factor.RecoveryCode)
	} else {
		ok, err = s.useTOTPCode(ctx, user.ID, factor.Code)
	}
	if err != nil {
		forgive()
		return err
	}
	if !ok {
		s.logger.Info("failed two-factor "+method, slog.String("username", user.Username), slog.String("client", clientKey))
		return ErrInvalidCode
	}
	s.codes.reset(userKey)
	s.clients.forgive(clientKey)
	if method == "recovery code" {
		s.logger.Info("signed in with a recovery code", slog.String("username", user.Username))
	}
	return nil
}

// useTOTPCode checks a TOTP code and marks its time step as used.
func (s *Service) useTOTPCode(ctx context.Context, userID int64, code string) (bool, error) {
	tf, err := s.store.TwoFactor(ctx, userID)
	if err != nil {
		return false, err
	}
	if tf.Secret == nil {
		return false, nil
	}
	key, err := s.openSecret(userID, tf.Secret)
	if err != nil {
		return false, err
	}
	step, ok := matchTOTP(key, code, s.now(), tf.LastStep)
	if !ok {
		return false, nil
	}
	// Another request may have used the same code a moment ago; the store
	// lets only one of them through.
	return s.store.UseTOTPStep(ctx, userID, step)
}

func (s *Service) useRecoveryCode(ctx context.Context, userID int64, code string) (bool, error) {
	normalized := normalizeRecoveryCode(code)
	if normalized == "" {
		return false, nil
	}
	return s.store.UseRecoveryCode(ctx, userID, hashRecoveryCode(normalized), s.now())
}

// normalizeRecoveryCode lowercases a recovery code and removes dashes and
// spaces. It returns "" if the result cannot be a recovery code.
func normalizeRecoveryCode(code string) string {
	code = strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' || r == '\t' {
			return -1
		}
		return r
	}, strings.ToLower(code))
	if len(code) != recoveryEncoding.EncodedLen(recoveryCodeBytes) {
		return ""
	}
	if _, err := recoveryEncoding.DecodeString(code); err != nil {
		return ""
	}
	return code
}

func hashRecoveryCode(normalized string) []byte {
	sum := sha256.Sum256([]byte(normalized))
	return sum[:]
}

// newRecoveryCodes returns RecoveryCodeCount codes, formatted for display
// as four groups of four characters, and their hashes for storage.
func newRecoveryCodes() ([]string, [][]byte, error) {
	codes := make([]string, RecoveryCodeCount)
	hashes := make([][]byte, RecoveryCodeCount)
	raw := make([]byte, recoveryCodeBytes)
	for i := range codes {
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, fmt.Errorf("generate recovery code: %w", err)
		}
		code := recoveryEncoding.EncodeToString(raw)
		hashes[i] = hashRecoveryCode(code)
		codes[i] = code[0:4] + "-" + code[4:8] + "-" + code[8:12] + "-" + code[12:16]
	}
	return codes, hashes, nil
}

func secretAD(userID int64) []byte {
	return []byte("totp:" + strconv.FormatInt(userID, 10))
}

// TOTPSecretLabel returns the associated data a user's TOTP key is sealed
// with (see secrets.Box), for configuration backups, which decrypt and
// restore the key.
func TOTPSecretLabel(userID int64) []byte { return secretAD(userID) }

func (s *Service) sealSecret(userID int64, key []byte) ([]byte, error) {
	if s.box == nil {
		return nil, ErrTwoFactorUnavailable
	}
	return s.box.Seal(key, secretAD(userID))
}

func (s *Service) openSecret(userID int64, sealed []byte) ([]byte, error) {
	if s.box == nil {
		return nil, ErrTwoFactorUnavailable
	}
	key, err := s.box.Open(sealed, secretAD(userID))
	if err != nil {
		return nil, fmt.Errorf("open TOTP key of user %d: %w", userID, err)
	}
	return key, nil
}

// TwoFactorStatus describes a user's two-factor state.
type TwoFactorStatus struct {
	// Enabled reports whether the user signs in with a code.
	Enabled bool `json:"enabled"`
	// RecoveryCodesLeft is the number of unused recovery codes.
	RecoveryCodesLeft int `json:"recovery_codes_left"`
	// Required reports whether an admin requires two-factor for everyone.
	Required bool `json:"required"`
}

// TwoFactorStatus returns a user's two-factor state.
func (s *Service) TwoFactorStatus(ctx context.Context, userID int64) (TwoFactorStatus, error) {
	tf, err := s.store.TwoFactor(ctx, userID)
	if err != nil {
		return TwoFactorStatus{}, err
	}
	required, err := s.TwoFactorRequired(ctx)
	if err != nil {
		return TwoFactorStatus{}, err
	}
	return TwoFactorStatus{
		Enabled:           tf.Secret != nil,
		RecoveryCodesLeft: tf.RecoveryCodesLeft,
		Required:          required,
	}, nil
}

// Enrollment is a new TOTP key for the user to add to an authenticator app.
type Enrollment struct {
	// Secret is the key in base32, for typing into an app by hand.
	Secret string `json:"secret"`
	// URI is the otpauth:// URI to show as a QR code.
	URI string `json:"uri"`
}

// BeginEnrollment generates a new TOTP key for a user who does not use
// two-factor yet. It replaces any earlier unconfirmed key. Two-factor is
// turned on once ConfirmEnrollment receives a valid code for the key.
func (s *Service) BeginEnrollment(ctx context.Context, userID int64) (Enrollment, error) {
	user, _, err := s.store.UserByID(ctx, userID)
	if err != nil {
		return Enrollment{}, err
	}
	if user.TwoFactorEnabled {
		return Enrollment{}, ErrTwoFactorEnabled
	}
	key := make([]byte, totpSecretBytes)
	if _, err := rand.Read(key); err != nil {
		return Enrollment{}, fmt.Errorf("generate TOTP key: %w", err)
	}
	sealed, err := s.sealSecret(userID, key)
	if err != nil {
		return Enrollment{}, err
	}
	if err := s.store.SetPendingTOTP(ctx, userID, sealed); err != nil {
		return Enrollment{}, err
	}
	return Enrollment{Secret: base32NoPad.EncodeToString(key), URI: totpURI(user.Username, key)}, nil
}

// ConfirmEnrollment turns on two-factor for a user after checking their
// password and a code for the key from BeginEnrollment. The password check
// stops someone with a stolen session from binding their own authenticator
// to the account. It ends the user's other sessions, except keepSession, and
// returns new recovery codes, which are shown only once.
func (s *Service) ConfirmEnrollment(ctx context.Context, userID int64, password, code string, keepSession []byte) ([]string, error) {
	tf, err := s.store.TwoFactor(ctx, userID)
	if err != nil {
		return nil, err
	}
	if tf.Secret != nil {
		return nil, ErrTwoFactorEnabled
	}
	if tf.PendingSecret == nil {
		return nil, ErrNoEnrollment
	}
	if err := s.verifyPassword(ctx, userID, password); err != nil {
		return nil, err
	}

	userKey := strconv.FormatInt(userID, 10)
	if wait := s.codes.begin(userKey); wait > 0 {
		return nil, &RateLimitError{RetryAfter: wait}
	}
	key, err := s.openSecret(userID, tf.PendingSecret)
	if err != nil {
		s.codes.forgive(userKey)
		return nil, err
	}
	step, ok := matchTOTP(key, code, s.now(), 0)
	if !ok {
		return nil, ErrInvalidCode
	}
	s.codes.reset(userKey)

	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	if err := s.store.EnableTOTP(ctx, userID, tf.PendingSecret, step, hashes); err != nil {
		return nil, err
	}
	if err := s.store.DeleteUserSessions(ctx, userID, keepSession); err != nil {
		return nil, err
	}
	s.logger.Info("turned on two-factor authentication", slog.Int64("user_id", userID))
	return codes, nil
}

// verifyPassword checks a signed-in user's password before a sensitive
// change, with the same throttling as sign-in.
func (s *Service) verifyPassword(ctx context.Context, userID int64, password string) error {
	user, hash, err := s.store.UserByID(ctx, userID)
	if err != nil {
		return err
	}
	if wait := s.users.begin(user.Username); wait > 0 {
		return &RateLimitError{RetryAfter: wait}
	}
	match, _, err := s.hasher.verify(ctx, hash, password)
	if err != nil {
		s.users.forgive(user.Username)
		return err
	}
	if !match {
		return ErrWrongPassword
	}
	s.users.reset(user.Username)
	return nil
}

// DisableTwoFactor turns off two-factor for a user after checking the
// password. It returns ErrTwoFactorRequired if an admin requires two-factor
// for everyone.
func (s *Service) DisableTwoFactor(ctx context.Context, userID int64, password string) error {
	required, err := s.TwoFactorRequired(ctx)
	if err != nil {
		return err
	}
	if required {
		return ErrTwoFactorRequired
	}
	if err := s.verifyPassword(ctx, userID, password); err != nil {
		return err
	}
	if err := s.store.DisableTOTP(ctx, userID); err != nil {
		return err
	}
	s.logger.Info("turned off two-factor authentication", slog.Int64("user_id", userID))
	return nil
}

// RegenerateRecoveryCodes replaces a user's recovery codes after checking
// the password, and returns the new codes.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, userID int64, password string) ([]string, error) {
	if err := s.verifyPassword(ctx, userID, password); err != nil {
		return nil, err
	}
	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	if err := s.store.ReplaceRecoveryCodes(ctx, userID, hashes); err != nil {
		return nil, err
	}
	s.logger.Info("replaced recovery codes", slog.Int64("user_id", userID))
	return codes, nil
}

// ResetTwoFactor turns off two-factor for another user, as an admin, for
// example after they lose their phone, and ends that user's sessions. If
// two-factor is required, the user must enroll again at their next sign-in.
// Admins turn off their own two-factor with DisableTwoFactor, which checks
// the password and the policy (ErrResetSelf).
func (s *Service) ResetTwoFactor(ctx context.Context, actor User, userID int64) error {
	if actor.ID == userID {
		return ErrResetSelf
	}
	user, _, err := s.store.UserByID(ctx, userID)
	if err != nil {
		return err
	}
	if err := s.store.DisableTOTP(ctx, userID); err != nil {
		return err
	}
	if err := s.store.DeleteUserSessions(ctx, userID, nil); err != nil {
		return err
	}
	s.logger.Info("admin reset two-factor authentication",
		slog.String("admin", actor.Username), slog.String("username", user.Username))
	return nil
}

// TwoFactorRequired reports whether an admin requires two-factor for every
// user.
func (s *Service) TwoFactorRequired(ctx context.Context) (bool, error) {
	s.policy.mu.Lock()
	defer s.policy.mu.Unlock()
	if !s.policy.loaded {
		required, err := s.store.RequireTwoFactor(ctx)
		if err != nil {
			return false, err
		}
		s.policy.required, s.policy.loaded = required, true
	}
	return s.policy.required, nil
}

// ReloadTwoFactorPolicy makes the next check read the two-factor policy
// from the store again, after it was changed without the Service, such as
// by restoring a configuration backup.
func (s *Service) ReloadTwoFactorPolicy() {
	s.policy.mu.Lock()
	defer s.policy.mu.Unlock()
	s.policy.loaded = false
}

// SetTwoFactorRequired changes whether every user must use two-factor. An
// admin must use two-factor before requiring it, so the change cannot lock
// them out of their own session (ErrEnrollFirst).
func (s *Service) SetTwoFactorRequired(ctx context.Context, actor User, required bool) error {
	if required {
		current, _, err := s.store.UserByID(ctx, actor.ID)
		if err != nil {
			return err
		}
		if !current.TwoFactorEnabled {
			return ErrEnrollFirst
		}
	}
	s.policy.mu.Lock()
	defer s.policy.mu.Unlock()
	if err := s.store.SetRequireTwoFactor(ctx, required); err != nil {
		return err
	}
	s.policy.required, s.policy.loaded = required, true
	s.logger.Info("changed the two-factor policy", slog.String("admin", actor.Username), slog.Bool("required", required))
	return nil
}

// EnrollmentRequired reports whether user must turn on two-factor before
// using anything else, because an admin requires it for everyone.
func (s *Service) EnrollmentRequired(ctx context.Context, user User) (bool, error) {
	if user.TwoFactorEnabled {
		return false, nil
	}
	return s.TwoFactorRequired(ctx)
}
