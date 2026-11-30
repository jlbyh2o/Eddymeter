// Package interfacestest provides an in-memory interfaces.Store for tests.
package interfacestest

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/interfaces"
)

// Store is an in-memory interfaces.Store. It is safe for concurrent use.
//
// It has its own list of devices, standing in for the devices table:
// activity is recorded only for devices added with AddDevice.
type Store struct {
	mu         sync.Mutex
	devices    map[uint32]bool
	interfaces map[interfaces.Key]interfaces.Interface
	err        error
}

var _ interfaces.Store = (*Store)(nil)

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{devices: map[uint32]bool{}, interfaces: map[interfaces.Key]interfaces.Interface{}}
}

// AddDevice adds devices that interfaces can belong to.
func (s *Store) AddDevice(ids ...uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		s.devices[id] = true
	}
}

// DeleteDevice removes a device and its interfaces, like deleting a device
// in PostgreSQL.
func (s *Store) DeleteDevice(id uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.devices, id)
	for k := range s.interfaces {
		if k.DeviceID == id {
			delete(s.interfaces, k)
		}
	}
}

// SetError makes every method fail with err, or succeed again if err is nil.
func (s *Store) SetError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// List implements interfaces.Store.
func (s *Store) List(context.Context) ([]interfaces.Interface, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	out := make([]interfaces.Interface, 0, len(s.interfaces))
	for _, in := range s.interfaces {
		out = append(out, in)
	}
	slices.SortFunc(out, func(a, b interfaces.Interface) int {
		return cmp.Or(cmp.Compare(a.DeviceID, b.DeviceID), cmp.Compare(a.IfIndex, b.IfIndex))
	})
	return out, nil
}

// RecordActivity implements interfaces.Store.
func (s *Store) RecordActivity(_ context.Context, activity []interfaces.Activity, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	for _, a := range activity {
		if !s.devices[a.DeviceID] || a.IfIndex == 0 {
			continue
		}
		in, ok := s.interfaces[a.Key]
		if !ok {
			in = interfaces.Interface{
				DeviceID: a.DeviceID, IfIndex: a.IfIndex,
				FirstSeen: a.FirstSeen, LastSeen: a.LastSeen,
				CreatedAt: now, UpdatedAt: now,
			}
		} else {
			if in.FirstSeen.IsZero() {
				in.FirstSeen = a.FirstSeen
			}
			if a.LastSeen.After(in.LastSeen) {
				in.LastSeen = a.LastSeen
			}
		}
		in.Stats.Flows += a.Stats.Flows
		in.Stats.Bytes += a.Stats.Bytes
		in.Stats.PublicBytes += a.Stats.PublicBytes
		in.Stats.PrivateBytes += a.Stats.PrivateBytes
		in.Stats.ClassifiedFlows += a.Stats.ClassifiedFlows
		s.interfaces[a.Key] = in
	}
	return nil
}

// ApplySNMP implements interfaces.Store.
func (s *Store) ApplySNMP(_ context.Context, deviceID uint32, found []interfaces.SNMPData, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	if !s.devices[deviceID] {
		return nil
	}
	seen := map[uint32]bool{}
	for _, f := range found {
		if f.IfIndex == 0 {
			continue
		}
		seen[f.IfIndex] = true
		key := interfaces.Key{DeviceID: deviceID, IfIndex: f.IfIndex}
		in, ok := s.interfaces[key]
		if !ok {
			in = interfaces.Interface{DeviceID: deviceID, IfIndex: f.IfIndex, CreatedAt: now, UpdatedAt: now}
		}
		in.SNMPName, in.SNMPDescription, in.SNMPSpeed = f.Name, f.Description, f.Speed
		s.interfaces[key] = in
	}
	for key, in := range s.interfaces {
		if key.DeviceID != deviceID || seen[key.IfIndex] {
			continue
		}
		if in.Stats.Flows == 0 && in.Name == "" && in.RoleSource != interfaces.SourceManual {
			delete(s.interfaces, key)
			continue
		}
		in.SNMPName, in.SNMPDescription, in.SNMPSpeed = "", "", 0
		s.interfaces[key] = in
	}
	return nil
}

// SaveSuggestions implements interfaces.Store.
func (s *Store) SaveSuggestions(_ context.Context, updates []interfaces.SuggestionUpdate) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	for _, u := range updates {
		in, ok := s.interfaces[u.Key]
		if !ok {
			continue
		}
		in.Suggestion = u.Suggestion
		if in.RoleSource != interfaces.SourceManual {
			followSuggestion(&in)
		}
		s.interfaces[u.Key] = in
	}
	return nil
}

func followSuggestion(in *interfaces.Interface) {
	in.Role, in.RoleSource = in.Suggestion.Role, interfaces.SourceSuggested
	if in.Role == interfaces.RoleUnassigned {
		in.RoleSource = ""
	}
}

func (s *Store) update(key interfaces.Key, change func(*interfaces.Interface) error) (interfaces.Interface, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return interfaces.Interface{}, s.err
	}
	in, ok := s.interfaces[key]
	if !ok {
		return interfaces.Interface{}, interfaces.ErrNotFound
	}
	if err := change(&in); err != nil {
		return interfaces.Interface{}, err
	}
	s.interfaces[key] = in
	return in, nil
}

// SetName implements interfaces.Store.
func (s *Store) SetName(_ context.Context, key interfaces.Key, name string, now time.Time) (interfaces.Interface, error) {
	return s.update(key, func(in *interfaces.Interface) error {
		if name != "" {
			for k, other := range s.interfaces {
				if k.DeviceID == key.DeviceID && k != key && strings.EqualFold(other.Name, name) {
					return interfaces.ErrNameTaken
				}
			}
		}
		in.Name, in.UpdatedAt = name, now
		return nil
	})
}

// SetRole implements interfaces.Store.
func (s *Store) SetRole(_ context.Context, key interfaces.Key, role interfaces.Role, now time.Time) (interfaces.Interface, error) {
	return s.update(key, func(in *interfaces.Interface) error {
		in.Role, in.RoleSource, in.UpdatedAt = role, interfaces.SourceManual, now
		return nil
	})
}

// ClearRole implements interfaces.Store.
func (s *Store) ClearRole(_ context.Context, key interfaces.Key, now time.Time) (interfaces.Interface, error) {
	return s.update(key, func(in *interfaces.Interface) error {
		followSuggestion(in)
		in.UpdatedAt = now
		return nil
	})
}

// AcceptSuggestions implements interfaces.Store.
func (s *Store) AcceptSuggestions(_ context.Context, deviceID uint32, now time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return 0, s.err
	}
	n := 0
	for k, in := range s.interfaces {
		if k.DeviceID == deviceID && in.RoleSource == interfaces.SourceSuggested && in.Stats.Flows > 0 {
			in.RoleSource, in.UpdatedAt = interfaces.SourceManual, now
			s.interfaces[k] = in
			n++
		}
	}
	return n, nil
}
