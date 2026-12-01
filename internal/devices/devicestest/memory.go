// Package devicestest provides an in-memory devices.Store for tests.
package devicestest

import (
	"cmp"
	"context"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/devices"
)

// Store is an in-memory devices.Store. It is safe for concurrent use.
type Store struct {
	mu      sync.Mutex
	nextID  uint32
	devices map[uint32]devices.Device
	// Err, when set, is returned by every method.
	err error
	// records counts calls to Record.
	records int
}

var _ devices.Store = (*Store)(nil)

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{devices: map[uint32]devices.Device{}}
}

// SetError makes every method fail with err, or succeed again if err is nil.
func (s *Store) SetError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// RecordCalls returns the number of calls to Record.
func (s *Store) RecordCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.records
}

// List implements devices.Store.
func (s *Store) List(context.Context) ([]devices.Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	out := make([]devices.Device, 0, len(s.devices))
	for _, d := range s.devices {
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b devices.Device) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// Get implements devices.Store.
func (s *Store) Get(_ context.Context, id uint32) (devices.Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return devices.Device{}, s.err
	}
	d, ok := s.devices[id]
	if !ok {
		return devices.Device{}, devices.ErrNotFound
	}
	return d, nil
}

// Record implements devices.Store.
func (s *Store) Record(_ context.Context, sightings []devices.Sighting, now time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records++
	if s.err != nil {
		return 0, s.err
	}
	added := 0
	for _, sg := range sightings {
		addr := sg.Addr.Unmap().WithZone("")
		if d, ok := s.byAddrLocked(addr); ok {
			if sg.Protocol != "" {
				d.Protocol = sg.Protocol
			}
			if sg.LastSeen.After(d.LastSeen) {
				d.LastSeen = sg.LastSeen
			}
			d.PacketRate, d.FlowRate = sg.PacketRate, sg.FlowRate
			s.devices[d.ID] = d
			continue
		}
		if !sg.New {
			continue
		}
		s.nextID++
		s.devices[s.nextID] = devices.Device{
			ID:            s.nextID,
			Addr:          addr,
			Status:        devices.StatusPending,
			DirectionFrom: devices.DirectionFromInterfaces,
			Protocol:      sg.Protocol,
			FirstSeen:     sg.FirstSeen,
			LastSeen:      sg.LastSeen,
			PacketRate:    sg.PacketRate,
			FlowRate:      sg.FlowRate,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		added++
	}
	return added, nil
}

func (s *Store) byAddrLocked(addr netip.Addr) (devices.Device, bool) {
	for _, d := range s.devices {
		if d.Addr == addr {
			return d, true
		}
	}
	return devices.Device{}, false
}

// Update implements devices.Store.
func (s *Store) Update(_ context.Context, id uint32, u devices.Update, now time.Time) (devices.Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return devices.Device{}, s.err
	}
	d, ok := s.devices[id]
	if !ok {
		return devices.Device{}, devices.ErrNotFound
	}
	if u.IfStatus != nil && d.Status != *u.IfStatus {
		return devices.Device{}, devices.ErrWrongStatus
	}
	if u.Name != nil {
		for _, other := range s.devices {
			if other.ID != id && strings.EqualFold(other.Name, *u.Name) {
				return devices.Device{}, devices.ErrNameTaken
			}
		}
		d.Name = *u.Name
	}
	if u.Status != nil {
		d.Status = *u.Status
	}
	if u.VendorHint != nil {
		d.VendorHint = *u.VendorHint
	}
	if u.DirectionFrom != nil {
		d.DirectionFrom = *u.DirectionFrom
	}
	d.UpdatedAt = now
	s.devices[id] = d
	return d, nil
}

// Delete implements devices.Store.
func (s *Store) Delete(_ context.Context, id uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	if _, ok := s.devices[id]; !ok {
		return devices.ErrNotFound
	}
	delete(s.devices, id)
	return nil
}
