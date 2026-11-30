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
)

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
