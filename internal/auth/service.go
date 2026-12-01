package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Default session lifetimes.
const (
	// DefaultIdleTimeout ends a session that has not been used for this long.
	DefaultIdleTimeout = 12 * time.Hour
	// DefaultAbsoluteTimeout ends every session this long after sign-in.
	DefaultAbsoluteTimeout = 7 * 24 * time.Hour
)

const (
	// tokenBytes is the amount of randomness in a session token (256 bits).
	tokenBytes = 32
	// touchInterval limits how often a session's last-used time is written.
	touchInterval = time.Minute
	// maintenanceInterval is how often Run removes expired sessions.
	maintenanceInterval = 15 * time.Minute
	// hashConcurrency bounds simultaneous password hashing operations.
	hashConcurrency = 4
)

// Options configure a Service. Zero values select the defaults.
type Options struct {
	Logger          *slog.Logger
	Params          Params
	IdleTimeout     time.Duration
	AbsoluteTimeout time.Duration
	UserLimit       LimitPolicy
	IPLimit         LimitPolicy
	// CodeLimit throttles two-factor codes per user.
	CodeLimit LimitPolicy
	// Secrets encrypts TOTP keys. Without it, two-factor cannot be turned
	// on, and users who have it cannot sign in.
	Secrets SecretBox
	// Now returns the current time; it is replaced in tests.
	Now func() time.Time
}

// Service implements accounts and sessions on top of a Store.
type Service struct {
	store    Store
	logger   *slog.Logger
	hasher   *hasher
	idle     time.Duration
	absolute time.Duration
	users    *limiter
	clients  *limiter
	codes    *limiter
	now      func() time.Time
	box      SecretBox

	challenges challengeStore
	policy     policyCache
	// dummyHash is verified when a username does not exist, so a failed
	// login takes the same time whether or not the account exists.
	dummyHash string
}

// NewService returns a Service backed by store.
func NewService(store Store, opts Options) (*Service, error) {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Params == (Params{}) {
		opts.Params = DefaultParams
	}
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = DefaultIdleTimeout
	}
	if opts.AbsoluteTimeout <= 0 {
		opts.AbsoluteTimeout = DefaultAbsoluteTimeout
	}
	if opts.UserLimit == (LimitPolicy{}) {
		opts.UserLimit = DefaultUserLimit
	}
	if opts.IPLimit == (LimitPolicy{}) {
		opts.IPLimit = DefaultIPLimit
	}
	if opts.CodeLimit == (LimitPolicy{}) {
		opts.CodeLimit = DefaultCodeLimit
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	clock := opts.Now
	now := func() time.Time { return clock().UTC() }

	dummy := make([]byte, 16)
	_, _ = rand.Read(dummy)
	dummyHash, err := HashPassword(base64.RawStdEncoding.EncodeToString(dummy), opts.Params)
	if err != nil {
		return nil, err
	}

	return &Service{
		store:     store,
		logger:    opts.Logger,
		hasher:    newHasher(opts.Params, hashConcurrency),
		idle:      opts.IdleTimeout,
		absolute:  opts.AbsoluteTimeout,
		users:     newLimiter(opts.UserLimit, now),
		clients:   newLimiter(opts.IPLimit, now),
		codes:     newLimiter(opts.CodeLimit, now),
		now:       now,
		box:       opts.Secrets,
		dummyHash: dummyHash,

		challenges: challengeStore{m: map[string]challenge{}},
	}, nil
}

// Run removes expired sessions and throttling state periodically until ctx
// is canceled.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(maintenanceInterval)
	defer ticker.Stop()
	for {
		s.cleanup(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) cleanup(ctx context.Context) {
	now := s.now()
	n, err := s.store.DeleteExpiredSessions(ctx, now, now.Add(-s.idle))
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Warn("delete expired sessions", slog.Any("error", err))
		}
	} else if n > 0 {
		s.logger.Debug("deleted expired sessions", slog.Int64("count", n))
	}
	s.users.prune()
	s.clients.prune()
	s.codes.prune()
	s.challenges.prune(now)
}

// SetupNeeded reports whether no accounts exist yet, so the first admin must
// be created.
func (s *Service) SetupNeeded(ctx context.Context) (bool, error) {
	n, err := s.store.CountUsers(ctx)
	if err != nil {
		return false, err
	}
	return n == 0, nil
}

// NewUser is the input for creating an account.
type NewUser struct {
	Username    string
	DisplayName string
	Password    string
	Role        Role
}

func (s *Service) prepareUser(ctx context.Context, in NewUser) (NewUserRecord, error) {
	username := NormalizeUsername(in.Username)
	if err := ValidateUsername(username); err != nil {
		return NewUserRecord{}, err
	}
	displayName, err := validateDisplayName(in.DisplayName)
	if err != nil {
		return NewUserRecord{}, err
	}
	if err := validateRole(in.Role); err != nil {
		return NewUserRecord{}, err
	}
	if err := ValidatePassword(in.Password); err != nil {
		return NewUserRecord{}, err
	}
	hash, err := s.hasher.hash(ctx, in.Password)
	if err != nil {
		return NewUserRecord{}, err
	}
	return NewUserRecord{
		Username:     username,
		DisplayName:  displayName,
		Role:         in.Role,
		PasswordHash: hash,
		CreatedAt:    s.now(),
	}, nil
}

// CreateFirstAdmin creates the first account, as an admin, and signs it in.
// It fails with ErrSetupComplete once any account exists.
func (s *Service) CreateFirstAdmin(ctx context.Context, in NewUser) (User, string, error) {
	in.Role = RoleAdmin
	// Check first so a completed install does not hash passwords for
	// anonymous callers; the store checks again atomically.
	if needed, err := s.SetupNeeded(ctx); err != nil {
		return User{}, "", err
	} else if !needed {
		return User{}, "", ErrSetupComplete
	}
	rec, err := s.prepareUser(ctx, in)
	if err != nil {
		return User{}, "", err
	}
	user, err := s.store.CreateFirstUser(ctx, rec)
	if err != nil {
		return User{}, "", err
	}
	s.logger.Info("created the first admin account", slog.String("username", user.Username))
	token, err := s.startSession(ctx, &user)
	if err != nil {
		return User{}, "", err
	}
	return user, token, nil
}

// Login checks a username and password and starts a session. It returns
// ErrInvalidCredentials if they don't match and *RateLimitError if too many
// attempts have failed recently for the username or the client address.
//
// If the account uses two-factor authentication, a correct password does
// not start a session: Login returns *TwoFactorRequiredError, whose
// challenge LoginTwoFactor accepts with a code.
func (s *Service) Login(ctx context.Context, username, password, remoteAddr string) (User, string, error) {
	username = NormalizeUsername(username)
	userKey := username
	if len(userKey) > MaxUsernameLength {
		userKey = userKey[:MaxUsernameLength]
	}
	clientKey := clientKey(remoteAddr)

	if err := beginAttempt(s.users, s.clients, userKey, clientKey); err != nil {
		return User{}, "", err
	}

	// An internal error says nothing about the password, so it does not
	// count as a failed attempt.
	forgive := func() {
		s.users.forgive(userKey)
		s.clients.forgive(clientKey)
	}

	user, hash, err := s.store.UserByUsername(ctx, username)
	exists := err == nil
	switch {
	case errors.Is(err, ErrNotFound):
		hash = s.dummyHash
	case err != nil:
		forgive()
		return User{}, "", err
	}

	match, needsRehash, err := s.hasher.verify(ctx, hash, password)
	if err != nil {
		forgive()
		return User{}, "", err
	}
	if !match || !exists {
		// The typed username is logged only if an account has it: people
		// sometimes type their password into the username box.
		logged := "(unknown username)"
		if exists {
			logged = user.Username
		}
		s.logger.Info("failed login", slog.String("username", logged), slog.String("client", clientKey))
		return User{}, "", ErrInvalidCredentials
	}

	s.users.reset(userKey)
	s.clients.forgive(clientKey)

	if needsRehash {
		s.rehash(ctx, user.ID, password)
	}
	if user.TwoFactorEnabled {
		return User{}, "", s.startChallenge(user)
	}
	token, err := s.startSession(ctx, &user)
	if err != nil {
		return User{}, "", err
	}
	return user, token, nil
}

// beginAttempt records an attempt for both keys, or returns a
// *RateLimitError if either is locked out.
func beginAttempt(users, clients *limiter, userKey, clientKey string) error {
	if wait := max(users.wait(userKey), clients.wait(clientKey)); wait > 0 {
		return &RateLimitError{RetryAfter: wait}
	}
	if wait := clients.begin(clientKey); wait > 0 {
		return &RateLimitError{RetryAfter: wait}
	}
	if wait := users.begin(userKey); wait > 0 {
		clients.forgive(clientKey)
		return &RateLimitError{RetryAfter: wait}
	}
	return nil
}

func (s *Service) rehash(ctx context.Context, userID int64, password string) {
	hash, err := s.hasher.hash(ctx, password)
	if err == nil {
		err = s.store.SetPasswordHash(ctx, userID, hash)
	}
	if err != nil {
		s.logger.Warn("upgrade password hash", slog.Int64("user_id", userID), slog.Any("error", err))
	}
}

// startSession creates a session for user, records the sign-in time on
// user, and returns the session token.
func (s *Service) startSession(ctx context.Context, user *User) (string, error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now()
	err := s.store.CreateSession(ctx, Session{
		TokenHash:  hashToken(token),
		UserID:     user.ID,
		CreatedAt:  now,
		LastSeenAt: now,
		ExpiresAt:  now.Add(s.absolute),
	})
	if err != nil {
		return "", err
	}
	if err := s.store.RecordLogin(ctx, user.ID, now); err != nil {
		s.logger.Warn("record login time", slog.Int64("user_id", user.ID), slog.Any("error", err))
	} else {
		user.LastLoginAt = &now
	}
	return token, nil
}

// SessionExpiry returns when a session started now would expire, for the
// cookie's expiry time.
func (s *Service) SessionExpiry() time.Time { return s.now().Add(s.absolute) }

// Authenticate returns the user and session for a session token, or
// ErrNoSession if the token is unknown or the session has expired.
func (s *Service) Authenticate(ctx context.Context, token string) (User, Session, error) {
	if token == "" || len(token) > 2*tokenBytes {
		return User{}, Session{}, ErrNoSession
	}
	tokenHash := hashToken(token)
	sess, user, err := s.store.SessionByHash(ctx, tokenHash)
	if errors.Is(err, ErrNotFound) {
		return User{}, Session{}, ErrNoSession
	}
	if err != nil {
		return User{}, Session{}, err
	}

	now := s.now()
	if !now.Before(sess.ExpiresAt) || now.Sub(sess.LastSeenAt) >= s.idle {
		if err := s.store.DeleteSession(ctx, tokenHash); err != nil {
			s.logger.Warn("delete expired session", slog.Any("error", err))
		}
		return User{}, Session{}, ErrNoSession
	}
	if now.Sub(sess.LastSeenAt) >= touchInterval {
		if err := s.store.TouchSession(ctx, tokenHash, now); err != nil {
			s.logger.Warn("update session", slog.Any("error", err))
		} else {
			sess.LastSeenAt = now
		}
	}
	return user, sess, nil
}

// Logout ends the session for token. Unknown tokens are ignored.
func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return s.store.DeleteSession(ctx, hashToken(token))
}

// ChangePassword changes a user's own password after checking the current
// one, and ends the user's other sessions. keepSession is the hash of the
// session making the change.
func (s *Service) ChangePassword(ctx context.Context, userID int64, current, next string, keepSession []byte) error {
	if err := s.verifyPassword(ctx, userID, current); err != nil {
		return err
	}
	return s.setPassword(ctx, userID, next, keepSession)
}

// ResetPassword sets another user's password, as an admin, and ends that
// user's sessions except keepSession, which may be nil.
func (s *Service) ResetPassword(ctx context.Context, userID int64, password string, keepSession []byte) error {
	if _, _, err := s.store.UserByID(ctx, userID); err != nil {
		return err
	}
	return s.setPassword(ctx, userID, password, keepSession)
}

func (s *Service) setPassword(ctx context.Context, userID int64, password string, keepSession []byte) error {
	if err := ValidatePassword(password); err != nil {
		return err
	}
	hash, err := s.hasher.hash(ctx, password)
	if err != nil {
		return err
	}
	if err := s.store.SetPasswordHash(ctx, userID, hash); err != nil {
		return err
	}
	return s.store.DeleteUserSessions(ctx, userID, keepSession)
}

// ListUsers returns all accounts ordered by username.
func (s *Service) ListUsers(ctx context.Context) ([]User, error) {
	return s.store.ListUsers(ctx)
}

// CreateUser creates an account.
func (s *Service) CreateUser(ctx context.Context, in NewUser) (User, error) {
	rec, err := s.prepareUser(ctx, in)
	if err != nil {
		return User{}, err
	}
	return s.store.CreateUser(ctx, rec)
}

// UpdateUser changes a user's display name or role. It returns ErrLastAdmin
// if the change would leave no admin.
func (s *Service) UpdateUser(ctx context.Context, id int64, update UserUpdate) (User, error) {
	if update.DisplayName != nil {
		name, err := validateDisplayName(*update.DisplayName)
		if err != nil {
			return User{}, err
		}
		update.DisplayName = &name
	}
	if update.Role != nil {
		if err := validateRole(*update.Role); err != nil {
			return User{}, err
		}
	}
	return s.store.UpdateUser(ctx, id, update)
}

// DeleteUser deletes an account and its sessions. actorID is the user making
// the request, who cannot delete their own account.
func (s *Service) DeleteUser(ctx context.Context, actorID, id int64) error {
	if actorID == id {
		return ErrDeleteSelf
	}
	return s.store.DeleteUser(ctx, id)
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
