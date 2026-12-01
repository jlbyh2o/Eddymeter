// Package snmptest provides an in-memory snmp.Store for tests.
package snmptest

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/snmp"
)

// Store is an in-memory snmp.Store. It is safe for concurrent use.
//
// It has its own list of devices, standing in for the devices table:
// settings can be saved only for devices added with AddDevice.
type Store struct {
	mu       sync.Mutex
	devices  map[uint32]bool
	settings map[uint32]snmp.Stored
	err      error
}

var _ snmp.Store = (*Store)(nil)

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{devices: map[uint32]bool{}, settings: map[uint32]snmp.Stored{}}
}

// AddDevice adds devices that settings can belong to.
func (s *Store) AddDevice(ids ...uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		s.devices[id] = true
	}
}

// DeleteDevice removes a device and its settings, like deleting a device
// in PostgreSQL.
func (s *Store) DeleteDevice(id uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.devices, id)
	delete(s.settings, id)
}

// SetError makes every method fail with err, or succeed again if err is nil.
func (s *Store) SetError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

func clone(st snmp.Stored) snmp.Stored {
	st.Community, st.AuthKey, st.PrivKey = slices.Clone(st.Community), slices.Clone(st.AuthKey), slices.Clone(st.PrivKey)
	return st
}

// Get implements snmp.Store.
func (s *Store) Get(_ context.Context, deviceID uint32) (snmp.Stored, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return snmp.Stored{}, s.err
	}
	st, ok := s.settings[deviceID]
	if !ok {
		return snmp.Stored{}, snmp.ErrNotConfigured
	}
	return clone(st), nil
}

// List implements snmp.Store.
func (s *Store) List(context.Context) ([]snmp.Stored, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	out := make([]snmp.Stored, 0, len(s.settings))
	for _, st := range s.settings {
		out = append(out, clone(st))
	}
	slices.SortFunc(out, func(a, b snmp.Stored) int { return cmp.Compare(a.DeviceID, b.DeviceID) })
	return out, nil
}

// Save implements snmp.Store.
func (s *Store) Save(_ context.Context, st snmp.Stored) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	if !s.devices[st.DeviceID] {
		return snmp.ErrNoDevice
	}
	st = clone(st)
	st.Status = s.settings[st.DeviceID].Status
	st.Status.System = snmp.System{}
	s.settings[st.DeviceID] = st
	return nil
}

// Delete implements snmp.Store.
func (s *Store) Delete(_ context.Context, deviceID uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	if _, ok := s.settings[deviceID]; !ok {
		return snmp.ErrNotConfigured
	}
	delete(s.settings, deviceID)
	return nil
}

// SaveStatus implements snmp.Store.
func (s *Store) SaveStatus(_ context.Context, deviceID uint32, settingsUpdated time.Time, status snmp.Status) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	st, ok := s.settings[deviceID]
	if !ok || !st.UpdatedAt.Equal(settingsUpdated) {
		return nil
	}
	st.Status = status
	s.settings[deviceID] = st
	return nil
}
