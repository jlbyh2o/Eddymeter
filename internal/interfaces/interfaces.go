// Package interfaces manages the interfaces of flow exporters: their names
// and their roles.
//
// Most exporters, RouterOS among them, send only ifIndex numbers in their
// flows, so interfaces are discovered from flows: the Service watches the
// records that pass the device gate, keeps per-interface counters in
// memory, and saves them periodically. ifIndex 0 means the device itself
// and is not an interface.
//
// Every interface has a role, WAN, LAN, or ignore, or is unassigned. Roles
// decide the direction of traffic at query time. Flowalyzer suggests roles
// from interface names and from the addresses seen on each interface, and
// applies a suggestion until an admin sets the role. A role an admin set is
// never replaced by a suggestion.
//
// The Service keeps every interface in memory, so listing interfaces and
// reading roles need no database access. Roles returns a versioned
// RoleSnapshot for copying names and roles elsewhere, such as into a
// ClickHouse dictionary.
package interfaces

import (
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Role is an interface's role. The zero value means unassigned.
type Role string

// Interface roles.
const (
	RoleUnassigned Role = ""
	// RoleWAN faces the internet or another outside network.
	RoleWAN Role = "wan"
	// RoleLAN faces an internal network.
	RoleLAN Role = "lan"
	// RoleIgnore marks an interface whose traffic should not be counted,
	// such as a management or tunnel interface.
	RoleIgnore Role = "ignore"
)

// Valid reports whether r is a role that can be set: wan, lan, or ignore.
func (r Role) Valid() bool {
	switch r {
	case RoleWAN, RoleLAN, RoleIgnore:
		return true
	}
	return false
}

// Label returns the role as shown to users, such as "WAN".
func (r Role) Label() string {
	switch r {
	case RoleWAN:
		return "WAN"
	case RoleLAN:
		return "LAN"
	case RoleIgnore:
		return "Ignore"
	}
	return "Unassigned"
}

// RoleSource says where an interface's role came from. It is empty when the
// interface is unassigned.
type RoleSource string

// Role sources.
const (
	// SourceSuggested is a role Flowalyzer suggested and an admin has not
	// confirmed yet.
	SourceSuggested RoleSource = "suggested"
	// SourceManual is a role an admin set or confirmed.
	SourceManual RoleSource = "manual"
)

// Suggestion is a role Flowalyzer suggests for an interface, with the
// reason. A zero Suggestion means there is none.
type Suggestion struct {
	Role Role
	// Reason explains the suggestion to users, such as "92% of IPv4
	// traffic on this interface is to or from public addresses".
	Reason string
}

// Stats count the traffic seen on an interface, in both directions. A
// record that enters on one interface and leaves on another counts on both.
type Stats struct {
	Flows uint64
	// Bytes are scaled by the sampling rate.
	Bytes uint64
	// PublicBytes and PrivateBytes count IPv4 bytes by the address on the
	// far side of the interface: the source of records that arrive on it
	// and the (post-NAT) destination of records that leave through it.
	// Private addresses are RFC 1918, shared (CGNAT), link-local, and
	// loopback addresses. ClassifiedFlows counts the flows they come from.
	PublicBytes     uint64
	PrivateBytes    uint64
	ClassifiedFlows uint64
}

func (s *Stats) add(o Stats) {
	s.Flows += o.Flows
	s.Bytes += o.Bytes
	s.PublicBytes += o.PublicBytes
	s.PrivateBytes += o.PrivateBytes
	s.ClassifiedFlows += o.ClassifiedFlows
}

// PublicShare returns the share of classified bytes whose far side is a
// public address, from 0 to 1. ok is false when there are none.
func (s Stats) PublicShare() (share float64, ok bool) {
	total := s.PublicBytes + s.PrivateBytes
	if total == 0 {
		return 0, false
	}
	return float64(s.PublicBytes) / float64(total), true
}

// Interface is one interface of a device.
type Interface struct {
	DeviceID uint32
	// IfIndex is the interface's SNMP ifIndex, as carried in flows. It is
	// greater than 0.
	IfIndex uint32
	// Name is the name an admin gave the interface, or "".
	Name string
	// SNMPName (ifName, or ifDescr without one), SNMPDescription
	// (ifAlias), and SNMPSpeed (bits per second) are read from the device
	// over SNMP; they are empty without SNMP polling.
	SNMPName        string
	SNMPDescription string
	SNMPSpeed       uint64
	// Role is the role in effect and RoleSource where it came from. Both
	// are empty when the interface is unassigned.
	Role       Role
	RoleSource RoleSource
	// Suggestion is the latest suggestion. Without a manual role, Role
	// follows it.
	Suggestion Suggestion
	Stats      Stats
	// FirstSeen and LastSeen are when flows on the interface were first and
	// last received, as of the last sync. Both are zero for an interface
	// found by SNMP that hasn't carried flows.
	FirstSeen time.Time
	LastSeen  time.Time
	CreatedAt time.Time
	// UpdatedAt is when an admin last changed the name or role, or when the
	// interface was discovered if no admin has changed it.
	UpdatedAt time.Time
}

// DisplayName returns the name to show for the interface: the name an
// admin gave it, else its SNMP name, else "". An SNMP name that can't be an
// interface name in filters (a number, or "router") is not used.
func (i Interface) DisplayName() string {
	if i.Name != "" {
		return i.Name
	}
	if name, err := NormalizeName(i.SNMPName); err == nil {
		return name
	}
	return ""
}

// Confirmed reports whether an admin set or confirmed the interface's role.
func (i Interface) Confirmed() bool { return i.RoleSource == SourceManual }

// Key identifies an interface.
type Key struct {
	DeviceID uint32
	IfIndex  uint32
}

// Key returns the interface's key.
func (i Interface) Key() Key { return Key{DeviceID: i.DeviceID, IfIndex: i.IfIndex} }

// Activity is traffic seen on an interface since the last sync, for
// Store.RecordActivity.
type Activity struct {
	Key
	// Stats are the counts to add.
	Stats     Stats
	FirstSeen time.Time
	LastSeen  time.Time
}

// SNMPData is what SNMP reports about one interface of a device, for
// Service.ApplySNMP.
type SNMPData struct {
	IfIndex uint32
	// Name is the ifName, or the ifDescr if the device has no ifName.
	Name string
	// Description is the ifAlias, the description an admin set on the
	// device.
	Description string
	// Speed is in bits per second; 0 means unknown.
	Speed uint64
}

// SuggestionUpdate sets an interface's suggestion, for Store.SaveSuggestions.
type SuggestionUpdate struct {
	Key
	Suggestion Suggestion
}

// Errors returned by Service and Store.
var (
	ErrNotFound  = errors.New("interface not found")
	ErrNameTaken = errors.New("another interface of this device already has that name")
)

// ValidationError reports invalid input. Its message is meant for users.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

// MaxNameLength is the longest interface name, in characters.
const MaxNameLength = 64

// NormalizeName trims an interface name and checks that it is valid. An
// empty name is valid: it removes the name.
//
// Filters refer to interfaces by name or by ifIndex number, and to the
// device itself as "router", so a name can't be a number or "router".
func NormalizeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", nil
	case !utf8.ValidString(name):
		return "", &ValidationError{Message: "the interface name is not valid UTF-8"}
	case utf8.RuneCountInString(name) > MaxNameLength:
		return "", &ValidationError{Message: "the interface name is too long"}
	case strings.ContainsFunc(name, unicode.IsControl):
		return "", &ValidationError{Message: "the interface name contains control characters"}
	case strings.EqualFold(name, "router"):
		return "", &ValidationError{Message: `"router" is reserved for the device itself`}
	case !strings.ContainsFunc(name, func(r rune) bool { return r < '0' || r > '9' }):
		return "", &ValidationError{Message: "an interface name can't be only digits; filters read numbers as ifIndex values"}
	}
	return name, nil
}
