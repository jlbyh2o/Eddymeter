// Package namesync copies friendly names from Eddymeter's in-memory copies
// of PostgreSQL data into ClickHouse dictionaries, so queries resolve names
// at query time and a rename also applies to past flows.
//
// ClickHouse never connects to PostgreSQL: Eddymeter writes each
// dictionary's rows to a ClickHouse table, and the dictionary reads that
// table. The dictionaries follow the contract in package query (DictDevices
// and the other Dict constants):
//
//	dict_devices     device names (approved, or ignored after approval),
//	                 exporter addresses, and direction settings
//	dict_interfaces  interface names, descriptions, and roles
//	dict_subnets     subnet label networks, for longest-prefix match, and
//	                 whether each is internal, plus query.InternalNetworks
//	dict_labels      subnet label names
//	dict_as_names    AS organization names from reference data
//
// A Syncer copies every source when it starts and again whenever the source
// changes, and retries with backoff while ClickHouse is unavailable. It
// only reads the sources, so it never holds them up.
package namesync

import (
	"net/netip"
)

// Device is an approved device's name, exporter address, and direction
// setting.
type Device struct {
	ID   uint32
	Name string
	// Addr is the device's exporter address.
	Addr netip.Addr
	// DirectionFrom is "interfaces" or "addresses".
	DirectionFrom string
}

// Interface is an interface's name, description, and role.
type Interface struct {
	DeviceID    uint32
	IfIndex     uint32
	Name        string
	Description string
	// Role is "lan", "wan", "ignore", or "" when the interface has no role.
	Role string
}

// Subnet is a network that belongs to a subnet label.
type Subnet struct {
	Prefix  netip.Prefix
	LabelID uint32
	// Internal is whether the label's networks are internal.
	Internal bool
}

// Label is a subnet label's name.
type Label struct {
	ID   uint32
	Name string
}

// AS is an autonomous system's organization name.
type AS struct {
	Number uint32
	Name   string
}

// Watch returns a source's current rows and a channel that is closed when
// they change. The rows and the channel must come from the same point in
// time: a change after the rows were read must close the channel.
type Watch[T any] func() (rows []T, changed <-chan struct{})

// Sources are where each dictionary's rows come from. A nil source leaves
// its dictionary empty.
type Sources struct {
	Devices    Watch[Device]
	Interfaces Watch[Interface]
	Subnets    Watch[Subnet]
	Labels     Watch[Label]
	ASNames    Watch[AS]
}
