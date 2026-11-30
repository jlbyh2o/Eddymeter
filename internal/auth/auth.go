// Package auth implements Flowalyzer's local accounts: password hashing,
// server-side sessions, login throttling, roles, and the HTTP middleware that
// enforces them.
//
// There are two roles. Admins can do everything; viewers can view, filter,
// and export data but cannot change configuration or manage users.
package auth

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Role is a user's role.
type Role string

// The roles.
const (
	RoleAdmin  Role = "admin"
	RoleViewer Role = "viewer"
)

// Valid reports whether r is a known role.
func (r Role) Valid() bool { return r == RoleAdmin || r == RoleViewer }

// User is an account, without its password hash.
type User struct {
	ID          int64      `json:"id"`
	Username    string     `json:"username"`
	DisplayName string     `json:"display_name"`
	Role        Role       `json:"role"`
	CreatedAt   time.Time  `json:"created_at"`
	LastLoginAt *time.Time `json:"last_login_at"`
	// TwoFactorEnabled reports whether the user signs in with a TOTP code
	// after the password.
	TwoFactorEnabled bool `json:"two_factor_enabled"`
}

// IsAdmin reports whether u has the admin role.
func (u User) IsAdmin() bool { return u.Role == RoleAdmin }

// Session is a server-side login session. The browser holds the session
// token; only its SHA-256 hash is stored.
type Session struct {
	TokenHash  []byte
	UserID     int64
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
}

// NewUserRecord is a user to be stored.
type NewUserRecord struct {
	Username     string
	DisplayName  string
	Role         Role
	PasswordHash string
	CreatedAt    time.Time
}

// UserUpdate holds the fields to change on a user; nil fields are unchanged.
type UserUpdate struct {
	DisplayName *string
	Role        *Role
}

// Store persists users and sessions. PostgresStore is the production
// implementation.
//
// Implementations must make CreateFirstUser, UpdateUser, and DeleteUser
// safe against concurrent calls: CreateFirstUser must fail with
// ErrSetupComplete if any user exists, and no update or delete may leave the
// store without an admin (ErrLastAdmin).
type Store interface {
	CountUsers(ctx context.Context) (int, error)
	CreateFirstUser(ctx context.Context, u NewUserRecord) (User, error)
	CreateUser(ctx context.Context, u NewUserRecord) (User, error)
	UserByUsername(ctx context.Context, username string) (User, string, error)
	UserByID(ctx context.Context, id int64) (User, string, error)
	ListUsers(ctx context.Context) ([]User, error)
	UpdateUser(ctx context.Context, id int64, update UserUpdate) (User, error)
	SetPasswordHash(ctx context.Context, id int64, hash string) error
	DeleteUser(ctx context.Context, id int64) error
	RecordLogin(ctx context.Context, id int64, at time.Time) error

	CreateSession(ctx context.Context, s Session) error
	SessionByHash(ctx context.Context, tokenHash []byte) (Session, User, error)
	TouchSession(ctx context.Context, tokenHash []byte, at time.Time) error
	DeleteSession(ctx context.Context, tokenHash []byte) error
	// DeleteUserSessions deletes all of a user's sessions except the one
	// whose hash is keep, which may be nil.
	DeleteUserSessions(ctx context.Context, userID int64, keep []byte) error
	// DeleteExpiredSessions deletes sessions that expired at or before now,
	// or were last used at or before idleSince.
	DeleteExpiredSessions(ctx context.Context, now, idleSince time.Time) (int64, error)

	TwoFactorStore
}

// TwoFactor is a user's stored two-factor state. Secrets are sealed with the
// service's SecretBox.
type TwoFactor struct {
	// Secret is the sealed TOTP key, or nil if two-factor is off.
	Secret []byte
	// PendingSecret is the sealed TOTP key of an enrollment that has not
	// been confirmed with a code yet, or nil.
	PendingSecret []byte
	// LastStep is the last TOTP time step whose code was accepted, so it
	// cannot be used again.
	LastStep int64
	// RecoveryCodesLeft is the number of unused recovery codes.
	RecoveryCodesLeft int
}

// TwoFactorStore persists two-factor state and the two-factor policy.
type TwoFactorStore interface {
	// TwoFactor returns a user's two-factor state, or ErrNotFound.
	TwoFactor(ctx context.Context, userID int64) (TwoFactor, error)
	// SetPendingTOTP stores the sealed key of a new enrollment.
	SetPendingTOTP(ctx context.Context, userID int64, sealed []byte) error
	// EnableTOTP turns two-factor on with the sealed key, records step as
	// used, clears the pending key, and replaces the user's recovery codes
	// with codeHashes. It returns ErrTwoFactorEnabled if two-factor is
	// already on.
	EnableTOTP(ctx context.Context, userID int64, sealed []byte, step int64, codeHashes [][]byte) error
	// DisableTOTP turns two-factor off and deletes the key, any pending
	// key, and the recovery codes.
	DisableTOTP(ctx context.Context, userID int64) error
	// UseTOTPStep records step as used and reports whether it was later
	// than the last used step. It is atomic, so a code accepted by two
	// concurrent requests is used only once.
	UseTOTPStep(ctx context.Context, userID int64, step int64) (bool, error)
	// ReplaceRecoveryCodes replaces the user's recovery codes. It returns
	// ErrTwoFactorNotEnabled if two-factor is off.
	ReplaceRecoveryCodes(ctx context.Context, userID int64, codeHashes [][]byte) error
	// UseRecoveryCode marks an unused recovery code as used and reports
	// whether one matched.
	UseRecoveryCode(ctx context.Context, userID int64, codeHash []byte, at time.Time) (bool, error)
	// RequireTwoFactor reports whether every user must use two-factor.
	RequireTwoFactor(ctx context.Context) (bool, error)
	// SetRequireTwoFactor changes whether every user must use two-factor.
	SetRequireTwoFactor(ctx context.Context, required bool) error
}

// Errors returned by the store and the service.
var (
	ErrNotFound           = errors.New("not found")
	ErrUsernameTaken      = errors.New("username is already taken")
	ErrSetupComplete      = errors.New("setup is already complete")
	ErrLastAdmin          = errors.New("at least one admin account is required")
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrWrongPassword      = errors.New("current password is incorrect")
	ErrNoSession          = errors.New("not signed in")
	ErrDeleteSelf         = errors.New("you cannot delete your own account")

	ErrInvalidCode          = errors.New("invalid code")
	ErrChallengeExpired     = errors.New("the sign-in attempt expired; enter your password again")
	ErrTwoFactorEnabled     = errors.New("two-factor authentication is already on")
	ErrTwoFactorNotEnabled  = errors.New("two-factor authentication is off")
	ErrNoEnrollment         = errors.New("start two-factor setup first")
	ErrTwoFactorRequired    = errors.New("two-factor authentication is required for all users")
	ErrEnrollFirst          = errors.New("turn on two-factor authentication for your own account before requiring it")
	ErrTwoFactorUnavailable = errors.New("two-factor authentication is not available: no encryption key is configured")
	ErrResetSelf            = errors.New("turn off your own two-factor authentication on your account page")
)

// TwoFactorRequiredError is returned by Login when the password is correct
// and the account uses two-factor authentication. Pass Challenge to
// LoginTwoFactor with a code to finish signing in.
type TwoFactorRequiredError struct {
	Challenge string
	ExpiresAt time.Time
}

func (e *TwoFactorRequiredError) Error() string { return "a two-factor code is required" }

// ValidationError reports invalid input, such as a password that is too
// short. Its message is safe to show to the user.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

// RateLimitError reports that login attempts are temporarily blocked.
type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("too many failed attempts; try again in %d seconds", e.Seconds())
}

// Seconds returns RetryAfter rounded up to whole seconds.
func (e *RateLimitError) Seconds() int {
	return int((e.RetryAfter + time.Second - 1) / time.Second)
}

// Password and username limits.
const (
	MinPasswordLength    = 12
	MaxPasswordLength    = 256
	MaxUsernameLength    = 64
	MaxDisplayNameLength = 100
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._@-]*$`)

// NormalizeUsername trims and lowercases a username. Usernames are
// case-insensitive.
func NormalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

// ValidateUsername checks a normalized username.
func ValidateUsername(username string) error {
	if username == "" {
		return &ValidationError{"username is required"}
	}
	if len(username) > MaxUsernameLength {
		return &ValidationError{fmt.Sprintf("username must be at most %d characters", MaxUsernameLength)}
	}
	if !usernamePattern.MatchString(username) {
		return &ValidationError{"username may contain only letters, digits, and . _ @ -, and must start with a letter or digit"}
	}
	return nil
}

// ValidatePassword checks a new password against the length policy.
func ValidatePassword(password string) error {
	n := utf8.RuneCountInString(password)
	if n < MinPasswordLength {
		return &ValidationError{fmt.Sprintf("password must be at least %d characters", MinPasswordLength)}
	}
	if len(password) > MaxPasswordLength {
		return &ValidationError{fmt.Sprintf("password must be at most %d bytes", MaxPasswordLength)}
	}
	return nil
}

func validateDisplayName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > MaxDisplayNameLength {
		return "", &ValidationError{fmt.Sprintf("display name must be at most %d characters", MaxDisplayNameLength)}
	}
	return name, nil
}

func validateRole(r Role) error {
	if !r.Valid() {
		return &ValidationError{`role must be "admin" or "viewer"`}
	}
	return nil
}
