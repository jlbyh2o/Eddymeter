// Package authtest provides an in-memory auth.Store for tests.
package authtest

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
)

// Store is an in-memory auth.Store. It is safe for concurrent use.
type Store struct {
	mu       sync.Mutex
	nextID   int64
	users    map[int64]*userRecord
	sessions map[string]auth.Session
	// requireTwoFactor is the two-factor policy.
	requireTwoFactor bool
}

type userRecord struct {
	user auth.User
	hash string

	totpSecret  []byte
	totpPending []byte
	totpStep    int64
	// recoveryCodes maps each code hash to whether it was used.
	recoveryCodes map[string]bool
}

var _ auth.Store = (*Store)(nil)

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{users: map[int64]*userRecord{}, sessions: map[string]auth.Session{}}
}

// SessionCount returns the number of stored sessions.
func (s *Store) SessionCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// CountUsers implements auth.Store.
func (s *Store) CountUsers(context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.users), nil
}

// CreateFirstUser implements auth.Store.
func (s *Store) CreateFirstUser(_ context.Context, u auth.NewUserRecord) (auth.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.users) > 0 {
		return auth.User{}, auth.ErrSetupComplete
	}
	return s.insertLocked(u)
}

// CreateUser implements auth.Store.
func (s *Store) CreateUser(_ context.Context, u auth.NewUserRecord) (auth.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.insertLocked(u)
}

func (s *Store) insertLocked(u auth.NewUserRecord) (auth.User, error) {
	for _, r := range s.users {
		if r.user.Username == u.Username {
			return auth.User{}, auth.ErrUsernameTaken
		}
	}
	s.nextID++
	user := auth.User{
		ID:          s.nextID,
		Username:    u.Username,
		DisplayName: u.DisplayName,
		Role:        u.Role,
		CreatedAt:   u.CreatedAt,
	}
	s.users[user.ID] = &userRecord{user: user, hash: u.PasswordHash}
	return user, nil
}

// UserByUsername implements auth.Store.
func (s *Store) UserByUsername(_ context.Context, username string) (auth.User, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.users {
		if r.user.Username == username {
			return r.user, r.hash, nil
		}
	}
	return auth.User{}, "", auth.ErrNotFound
}

// UserByID implements auth.Store.
func (s *Store) UserByID(_ context.Context, id int64) (auth.User, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.users[id]
	if !ok {
		return auth.User{}, "", auth.ErrNotFound
	}
	return r.user, r.hash, nil
}

// ListUsers implements auth.Store.
func (s *Store) ListUsers(context.Context) ([]auth.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	users := make([]auth.User, 0, len(s.users))
	for _, r := range s.users {
		users = append(users, r.user)
	}
	slices.SortFunc(users, func(a, b auth.User) int { return strings.Compare(a.Username, b.Username) })
	return users, nil
}

// UpdateUser implements auth.Store.
func (s *Store) UpdateUser(_ context.Context, id int64, update auth.UserUpdate) (auth.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.users[id]
	if !ok {
		return auth.User{}, auth.ErrNotFound
	}
	if update.Role != nil && *update.Role != auth.RoleAdmin && s.lastAdminLocked(id) {
		return auth.User{}, auth.ErrLastAdmin
	}
	if update.DisplayName != nil {
		r.user.DisplayName = *update.DisplayName
	}
	if update.Role != nil {
		r.user.Role = *update.Role
	}
	return r.user, nil
}

func (s *Store) lastAdminLocked(id int64) bool {
	if s.users[id].user.Role != auth.RoleAdmin {
		return false
	}
	for otherID, r := range s.users {
		if otherID != id && r.user.Role == auth.RoleAdmin {
			return false
		}
	}
	return true
}

// SetPasswordHash implements auth.Store.
func (s *Store) SetPasswordHash(_ context.Context, id int64, hash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.users[id]
	if !ok {
		return auth.ErrNotFound
	}
	r.hash = hash
	return nil
}

// DeleteUser implements auth.Store.
func (s *Store) DeleteUser(_ context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[id]; !ok {
		return auth.ErrNotFound
	}
	if s.lastAdminLocked(id) {
		return auth.ErrLastAdmin
	}
	delete(s.users, id)
	for k, sess := range s.sessions {
		if sess.UserID == id {
			delete(s.sessions, k)
		}
	}
	return nil
}

// RecordLogin implements auth.Store.
func (s *Store) RecordLogin(_ context.Context, id int64, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.users[id]; ok {
		r.user.LastLoginAt = &at
	}
	return nil
}

// CreateSession implements auth.Store.
func (s *Store) CreateSession(_ context.Context, sess auth.Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[string(sess.TokenHash)] = sess
	return nil
}

// SessionByHash implements auth.Store.
func (s *Store) SessionByHash(_ context.Context, tokenHash []byte) (auth.Session, auth.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[string(tokenHash)]
	if !ok {
		return auth.Session{}, auth.User{}, auth.ErrNotFound
	}
	r, ok := s.users[sess.UserID]
	if !ok {
		return auth.Session{}, auth.User{}, auth.ErrNotFound
	}
	return sess, r.user, nil
}

// TouchSession implements auth.Store.
func (s *Store) TouchSession(_ context.Context, tokenHash []byte, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.sessions[string(tokenHash)]; ok {
		sess.LastSeenAt = at
		s.sessions[string(tokenHash)] = sess
	}
	return nil
}

// DeleteSession implements auth.Store.
func (s *Store) DeleteSession(_ context.Context, tokenHash []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, string(tokenHash))
	return nil
}

// DeleteUserSessions implements auth.Store.
func (s *Store) DeleteUserSessions(_ context.Context, userID int64, keep []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, sess := range s.sessions {
		if sess.UserID == userID && (keep == nil || !bytes.Equal(sess.TokenHash, keep)) {
			delete(s.sessions, k)
		}
	}
	return nil
}

// DeleteExpiredSessions implements auth.Store.
func (s *Store) DeleteExpiredSessions(_ context.Context, now, idleSince time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for k, sess := range s.sessions {
		if !sess.ExpiresAt.After(now) || !sess.LastSeenAt.After(idleSince) {
			delete(s.sessions, k)
			n++
		}
	}
	return n, nil
}

// FastParams are cheap argon2id parameters for tests.
var FastParams = auth.Params{Memory: 64, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}

// TwoFactor implements auth.Store.
func (s *Store) TwoFactor(_ context.Context, userID int64) (auth.TwoFactor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.users[userID]
	if !ok {
		return auth.TwoFactor{}, auth.ErrNotFound
	}
	tf := auth.TwoFactor{
		Secret:        bytes.Clone(r.totpSecret),
		PendingSecret: bytes.Clone(r.totpPending),
		LastStep:      r.totpStep,
	}
	for _, used := range r.recoveryCodes {
		if !used {
			tf.RecoveryCodesLeft++
		}
	}
	return tf, nil
}

// SetPendingTOTP implements auth.Store.
func (s *Store) SetPendingTOTP(_ context.Context, userID int64, sealed []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.users[userID]
	if !ok {
		return auth.ErrNotFound
	}
	r.totpPending = bytes.Clone(sealed)
	return nil
}

// EnableTOTP implements auth.Store.
func (s *Store) EnableTOTP(_ context.Context, userID int64, sealed []byte, step int64, codeHashes [][]byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.users[userID]
	if !ok {
		return auth.ErrNotFound
	}
	if r.totpSecret != nil {
		return auth.ErrTwoFactorEnabled
	}
	r.totpSecret = bytes.Clone(sealed)
	r.totpPending = nil
	r.totpStep = step
	r.user.TwoFactorEnabled = true
	r.setCodes(codeHashes)
	return nil
}

func (r *userRecord) setCodes(codeHashes [][]byte) {
	r.recoveryCodes = make(map[string]bool, len(codeHashes))
	for _, h := range codeHashes {
		r.recoveryCodes[string(h)] = false
	}
}

// DisableTOTP implements auth.Store.
func (s *Store) DisableTOTP(_ context.Context, userID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.users[userID]
	if !ok {
		return auth.ErrNotFound
	}
	r.totpSecret, r.totpPending, r.totpStep, r.recoveryCodes = nil, nil, 0, nil
	r.user.TwoFactorEnabled = false
	return nil
}

// UseTOTPStep implements auth.Store.
func (s *Store) UseTOTPStep(_ context.Context, userID int64, step int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.users[userID]
	if !ok || r.totpSecret == nil || step <= r.totpStep {
		return false, nil
	}
	r.totpStep = step
	return true, nil
}

// ReplaceRecoveryCodes implements auth.Store.
func (s *Store) ReplaceRecoveryCodes(_ context.Context, userID int64, codeHashes [][]byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.users[userID]
	if !ok {
		return auth.ErrNotFound
	}
	if r.totpSecret == nil {
		return auth.ErrTwoFactorNotEnabled
	}
	r.setCodes(codeHashes)
	return nil
}

// UseRecoveryCode implements auth.Store.
func (s *Store) UseRecoveryCode(_ context.Context, userID int64, codeHash []byte, _ time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.users[userID]
	if !ok {
		return false, nil
	}
	used, exists := r.recoveryCodes[string(codeHash)]
	if !exists || used {
		return false, nil
	}
	r.recoveryCodes[string(codeHash)] = true
	return true, nil
}

// RequireTwoFactor implements auth.Store.
func (s *Store) RequireTwoFactor(context.Context) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requireTwoFactor, nil
}

// SetRequireTwoFactor implements auth.Store.
func (s *Store) SetRequireTwoFactor(_ context.Context, required bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requireTwoFactor = required
	return nil
}
