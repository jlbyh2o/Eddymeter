// Package settingstest provides an in-memory settings.Store for tests.
package settingstest

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"

	"github.com/jlbyh2o/Flowalyzer/internal/settings"
)

// Store is an in-memory settings.Store.
type Store struct {
	mu     sync.Mutex
	values map[string]json.RawMessage
	// failSave makes Save fail, for tests of error handling.
	failSave bool
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{values: map[string]json.RawMessage{}}
}

var _ settings.Store = (*Store)(nil)

// ErrSaveFailed is returned by Save after FailSaves(true).
var ErrSaveFailed = errors.New("settingstest: save failed")

// Load implements settings.Store.
func (s *Store) Load(_ context.Context, keys []string) (map[string]json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]json.RawMessage{}
	for k, v := range s.values {
		if slices.Contains(keys, k) {
			out[k] = slices.Clone(v)
		}
	}
	return out, nil
}

// Save implements settings.Store.
func (s *Store) Save(_ context.Context, values map[string]json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failSave {
		return ErrSaveFailed
	}
	for k, v := range values {
		s.values[k] = slices.Clone(v)
	}
	return nil
}

// Set stores a raw JSON value, as if it had been saved earlier.
func (s *Store) Set(key, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[key] = json.RawMessage(value)
}

// Values returns a copy of everything stored.
func (s *Store) Values() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string, len(s.values))
	for k, v := range maps.All(s.values) {
		out[k] = string(v)
	}
	return out
}

// FailSaves makes Save fail, or succeed again.
func (s *Store) FailSaves(fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failSave = fail
}
