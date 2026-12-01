// Package labelstest provides an in-memory labels.Store for tests.
package labelstest

import (
	"context"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/labels"
)

// Store is an in-memory labels.Store that enforces the same constraints as
// the PostgreSQL store.
type Store struct {
	mu     sync.Mutex
	nextID uint32
	labels map[uint32]labels.Label
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{nextID: 1, labels: map[uint32]labels.Label{}}
}

var _ labels.Store = (*Store)(nil)

// ListLabels implements labels.Store.
func (s *Store) ListLabels(context.Context) ([]labels.Label, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]labels.Label, 0, len(s.labels))
	for _, l := range s.labels {
		l.CIDRs = slices.Clone(l.CIDRs)
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b labels.Label) int { return int(a.ID) - int(b.ID) })
	return out, nil
}

// CreateLabel implements labels.Store.
func (s *Store) CreateLabel(_ context.Context, nl labels.NewLabel, now time.Time) (uint32, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(0, nl.Name, nl.CIDRs); err != nil {
		return 0, err
	}
	id := s.nextID
	s.nextID++
	s.labels[id] = labels.Label{
		ID:          id,
		Name:        nl.Name,
		Description: nl.Description,
		Internal:    nl.Internal == nil || *nl.Internal,
		CIDRs:       slices.Clone(nl.CIDRs),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	return id, nil
}

// UpdateLabel implements labels.Store.
func (s *Store) UpdateLabel(_ context.Context, id uint32, u labels.Update, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.labels[id]
	if !ok {
		return labels.ErrNotFound
	}
	name := ""
	if u.Name != nil {
		name = *u.Name
	}
	if err := s.check(id, name, u.CIDRs); err != nil {
		return err
	}
	if u.Name != nil {
		l.Name = *u.Name
	}
	if u.Description != nil {
		l.Description = *u.Description
	}
	if u.Internal != nil {
		l.Internal = *u.Internal
	}
	if u.CIDRs != nil {
		l.CIDRs = slices.Clone(u.CIDRs)
	}
	l.UpdatedAt = now
	s.labels[id] = l
	return nil
}

// DeleteLabel implements labels.Store.
func (s *Store) DeleteLabel(_ context.Context, id uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.labels[id]; !ok {
		return labels.ErrNotFound
	}
	delete(s.labels, id)
	return nil
}

func (s *Store) check(id uint32, name string, cidrs []netip.Prefix) error {
	for _, other := range s.labels {
		if other.ID == id {
			continue
		}
		if name != "" && labels.NameKey(other.Name) == labels.NameKey(name) {
			return labels.NameTaken(name)
		}
		for _, p := range cidrs {
			if slices.Contains(other.CIDRs, p) {
				return labels.CIDRTaken(p, other.Name)
			}
		}
	}
	return nil
}
