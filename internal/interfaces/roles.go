package interfaces

import "slices"

// RoleEntry is the name and role of one interface, as used by queries.
type RoleEntry struct {
	DeviceID uint32
	IfIndex  uint32
	// Name is the interface's display name (see Interface.DisplayName), or
	// "" if it has none.
	Name string
	// Description is the interface's SNMP description (ifAlias), or "".
	Description string
	// Role is RoleUnassigned when the interface has no role.
	Role   Role
	Source RoleSource
}

// RoleSnapshot is an immutable list of every interface's name and role at
// one point in time. A new snapshot replaces it only when a name or role
// changes or an interface is added or removed, not when traffic counters
// change. Its methods are safe for concurrent use.
type RoleSnapshot struct {
	version  uint64
	entries  []RoleEntry // ordered by device ID and ifIndex
	byKey    map[Key]int
	replaced chan struct{}
}

func newRoleSnapshot(version uint64, entries []RoleEntry) *RoleSnapshot {
	r := &RoleSnapshot{
		version:  version,
		entries:  entries,
		byKey:    make(map[Key]int, len(entries)),
		replaced: make(chan struct{}),
	}
	for i, e := range entries {
		r.byKey[Key{e.DeviceID, e.IfIndex}] = i
	}
	return r
}

func roleEntries(list []Interface) []RoleEntry {
	out := make([]RoleEntry, len(list))
	for i, in := range list {
		out[i] = RoleEntry{
			DeviceID:    in.DeviceID,
			IfIndex:     in.IfIndex,
			Name:        in.DisplayName(),
			Description: in.SNMPDescription,
			Role:        in.Role,
			Source:      in.RoleSource,
		}
	}
	return out
}

// Version increases each time names or roles change. Version 0 is the
// empty snapshot a Service starts with before Load.
func (r *RoleSnapshot) Version() uint64 { return r.version }

// Replaced returns a channel that is closed when a newer snapshot replaces
// this one. A process that copies roles elsewhere, such as into a
// ClickHouse dictionary, can copy a snapshot and then wait on it.
func (r *RoleSnapshot) Replaced() <-chan struct{} { return r.replaced }

// Entries returns every interface's name and role, ordered by device ID
// and ifIndex.
func (r *RoleSnapshot) Entries() []RoleEntry { return slices.Clone(r.entries) }

// Len returns the number of interfaces.
func (r *RoleSnapshot) Len() int { return len(r.entries) }

// Lookup returns the name and role of an interface.
func (r *RoleSnapshot) Lookup(deviceID, ifIndex uint32) (RoleEntry, bool) {
	i, ok := r.byKey[Key{deviceID, ifIndex}]
	if !ok {
		return RoleEntry{}, false
	}
	return r.entries[i], true
}
