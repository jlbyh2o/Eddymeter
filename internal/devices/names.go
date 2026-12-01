package devices

import (
	"cmp"
	"net/netip"
	"slices"
)

// NameEntry is the name of one named device, with what queries need to
// derive its traffic's direction.
type NameEntry struct {
	ID   uint32
	Name string
	// Addr is the device's exporter address.
	Addr netip.Addr
	// DirectionFrom is the device's direction setting, never empty.
	DirectionFrom DirectionFrom
}

// NameSnapshot is an immutable list of the named devices' names at one
// point in time. A new snapshot replaces it only when a device is approved,
// renamed, ignored, or deleted, or its direction setting changes. Its methods are safe for concurrent use.
type NameSnapshot struct {
	version  uint64
	entries  []NameEntry // ordered by ID
	replaced chan struct{}
}

func newNameSnapshot(version uint64, entries []NameEntry) *NameSnapshot {
	return &NameSnapshot{version: version, entries: entries, replaced: make(chan struct{})}
}

// Version increases each time the names change. Version 0 is the empty
// snapshot a Service starts with before Load.
func (n *NameSnapshot) Version() uint64 { return n.version }

// Replaced returns a channel that is closed when a newer snapshot replaces
// this one. A process that copies names elsewhere, such as into a
// ClickHouse dictionary, can copy a snapshot and then wait on it.
func (n *NameSnapshot) Replaced() <-chan struct{} { return n.replaced }

// Entries returns every approved device's name, ordered by ID.
func (n *NameSnapshot) Entries() []NameEntry { return slices.Clone(n.entries) }

// Names returns the current names of all named devices, including
// devices that were approved and later ignored.
func (s *Service) Names() *NameSnapshot { return s.names.Load() }

// publishNamesLocked replaces the name snapshot if the named devices'
// names in table differ from it. The caller holds tableMu.
func (s *Service) publishNamesLocked(table map[netip.Addr]tableEntry) {
	entries := make([]NameEntry, 0, len(table))
	for addr, e := range table {
		// Every device with a name is included, not only approved ones, so
		// ignoring a device that was approved earlier keeps its name on the
		// flows it already sent.
		if e.name != "" {
			entries = append(entries, NameEntry{ID: e.id, Name: e.name, Addr: addr, DirectionFrom: e.directionFrom})
		}
	}
	slices.SortFunc(entries, func(a, b NameEntry) int { return cmp.Compare(a.ID, b.ID) })
	old := s.names.Load()
	if old.version > 0 && slices.Equal(old.entries, entries) {
		return
	}
	s.names.Store(newNameSnapshot(old.version+1, entries))
	close(old.replaced)
}
