// Package savedviewstest provides an in-memory savedviews.Store for tests.
package savedviewstest

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/savedviews"
)

// Store is an in-memory savedviews.Store that enforces the same constraints
// as the PostgreSQL store. It is safe for concurrent use.
type Store struct {
	mu     sync.Mutex
	nextID int64
	views  map[int64]savedviews.View
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{nextID: 1, views: map[int64]savedviews.View{}}
}

var _ savedviews.Store = (*Store)(nil)

// DeleteOwner does what deleting a user's account does to the PostgreSQL
// store: it deletes the user's personal views and leaves their shared views
// with no owner.
func (s *Store) DeleteOwner(userID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, v := range s.views {
		if !v.OwnedBy(userID) {
			continue
		}
		if !v.Shared {
			delete(s.views, id)
			continue
		}
		v.OwnerID = nil
		s.views[id] = v
	}
}

func clone(v savedviews.View) savedviews.View {
	v.State = slices.Clone(v.State)
	if v.OwnerID != nil {
		id := *v.OwnerID
		v.OwnerID = &id
	}
	return v
}

// ListViews implements savedviews.Store.
func (s *Store) ListViews(_ context.Context, userID int64) ([]savedviews.View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []savedviews.View
	for _, v := range s.views {
		if v.Shared || v.OwnedBy(userID) {
			out = append(out, clone(v))
		}
	}
	slices.SortFunc(out, func(a, b savedviews.View) int {
		return cmp.Or(
			cmp.Compare(savedviews.NameKey(a.Name), savedviews.NameKey(b.Name)),
			cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// GetView implements savedviews.Store.
func (s *Store) GetView(_ context.Context, id int64) (savedviews.View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.views[id]
	if !ok {
		return savedviews.View{}, savedviews.ErrNotFound
	}
	return clone(v), nil
}

// CreateView implements savedviews.Store.
func (s *Store) CreateView(_ context.Context, nv savedviews.NewView, limit int, now time.Time) (savedviews.View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	owner := nv.OwnerID
	n := 0
	for _, v := range s.views {
		if v.OwnedBy(owner) {
			n++
		}
	}
	if n >= limit {
		return savedviews.View{}, savedviews.ErrLimit
	}
	if s.nameTakenLocked(0, &owner, nv.Name) {
		return savedviews.View{}, savedviews.NameTaken(nv.Name)
	}
	v := savedviews.View{
		ID:        s.nextID,
		Name:      nv.Name,
		OwnerID:   &owner,
		Shared:    nv.Shared,
		State:     slices.Clone(nv.State),
		CreatedAt: now,
		UpdatedAt: now,
	}
	s.nextID++
	s.views[v.ID] = v
	return clone(v), nil
}

// UpdateView implements savedviews.Store.
func (s *Store) UpdateView(_ context.Context, id int64, check func(savedviews.View) error, u savedviews.Update, now time.Time) (savedviews.View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.views[id]
	if !ok {
		return savedviews.View{}, savedviews.ErrNotFound
	}
	if err := check(clone(v)); err != nil {
		return savedviews.View{}, err
	}
	if u.Name != nil {
		if s.nameTakenLocked(id, v.OwnerID, *u.Name) {
			return savedviews.View{}, savedviews.NameTaken(*u.Name)
		}
		v.Name = *u.Name
	}
	if u.Shared != nil {
		v.Shared = *u.Shared
	}
	if u.State != nil {
		v.State = slices.Clone(u.State)
	}
	v.UpdatedAt = now
	s.views[id] = v
	return clone(v), nil
}

// DeleteView implements savedviews.Store.
func (s *Store) DeleteView(_ context.Context, id int64, check func(savedviews.View) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.views[id]
	if !ok {
		return savedviews.ErrNotFound
	}
	if err := check(clone(v)); err != nil {
		return err
	}
	delete(s.views, id)
	return nil
}

// nameTakenLocked reports whether another view of the same owner has the
// name. Views without an owner never clash, as in PostgreSQL, where NULLs
// are distinct in a unique constraint.
func (s *Store) nameTakenLocked(id int64, owner *int64, name string) bool {
	if owner == nil {
		return false
	}
	key := savedviews.NameKey(name)
	for _, v := range s.views {
		if v.ID != id && v.OwnedBy(*owner) && savedviews.NameKey(v.Name) == key {
			return true
		}
	}
	return false
}
