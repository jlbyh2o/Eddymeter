// Package audittest provides an in-memory audit.Store for tests.
package audittest

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/audit"
)

// Store is an in-memory audit.Store that orders and filters entries like
// the PostgreSQL store. It is safe for concurrent use.
type Store struct {
	mu      sync.Mutex
	nextID  int64
	entries []audit.Entry
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{nextID: 1}
}

var _ audit.Store = (*Store)(nil)

// Insert implements audit.Store.
func (s *Store) Insert(_ context.Context, e audit.Entry) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e.ID = s.nextID
	s.nextID++
	s.entries = append(s.entries, e)
	return e.ID, nil
}

// List implements audit.Store.
func (s *Store) List(_ context.Context, q audit.Query) ([]audit.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []audit.Entry
	for _, e := range s.entries {
		if matches(e, q) {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b audit.Entry) int {
		if c := b.Time.Compare(a.Time); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})
	if len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}

func matches(e audit.Entry, q audit.Query) bool {
	switch {
	case q.Actor != "" && strings.ToLower(e.ActorName) != q.Actor,
		q.ActionPrefix != "" && !strings.HasPrefix(e.Action, q.ActionPrefix),
		!q.Since.IsZero() && e.Time.Before(q.Since),
		!q.Until.IsZero() && !e.Time.Before(q.Until):
		return false
	case !q.Before.IsZero():
		c := e.Time.Compare(q.Before.Time)
		return c < 0 || c == 0 && e.ID < q.Before.ID
	}
	return true
}

// DeleteBefore implements audit.Store.
func (s *Store) DeleteBefore(_ context.Context, t time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.entries)
	s.entries = slices.DeleteFunc(s.entries, func(e audit.Entry) bool { return e.Time.Before(t) })
	return int64(n - len(s.entries)), nil
}

// Entries returns every stored entry in the order recorded.
func (s *Store) Entries() []audit.Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.entries)
}
