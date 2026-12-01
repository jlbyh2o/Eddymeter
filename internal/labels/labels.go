// Package labels manages subnet labels: friendly names for groups of
// networks, such as "Accounting" for 10.0.20.0/24.
//
// A label is an entity with a stable ID and owns one or more networks
// (IPv4 and IPv6 CIDRs). A network belongs to at most one label. Networks of
// different labels may nest; an address gets the label of the most specific
// network that contains it.
//
// The Service keeps every label in memory as an immutable Snapshot, so
// lookups by name, by ID, and by address need no database access. It
// replaces the snapshot after each change.
package labels

import (
	"cmp"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Limits on label fields.
const (
	MaxNameLength        = 100  // characters
	MaxDescriptionLength = 500  // characters
	MaxCIDRsPerLabel     = 1000 // networks
)

// Label is a named group of networks.
type Label struct {
	ID          uint32 `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Internal is whether the label's networks are internal: for devices
	// that derive direction from addresses, an address whose most specific
	// network is an internal one is an internal host, and one whose most
	// specific network isn't internal is a remote one, even if it is
	// private.
	Internal bool `json:"internal"`
	// CIDRs are the label's networks, normalized (see NormalizePrefix) and
	// sorted with IPv4 first.
	CIDRs     []netip.Prefix `json:"cidrs"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

func (l Label) clone() Label {
	l.CIDRs = append([]netip.Prefix(nil), l.CIDRs...)
	return l
}

// NewLabel holds the fields of a label to create.
type NewLabel struct {
	Name        string
	Description string
	// Internal is whether the label's networks are internal; nil means
	// they are.
	Internal *bool
	CIDRs    []netip.Prefix
}

// internal returns whether a new label is internal.
func (nl NewLabel) internal() bool { return nl.Internal == nil || *nl.Internal }

// Update holds changes to a label. Nil fields are left unchanged; a non-nil
// CIDRs replaces all of the label's networks.
type Update struct {
	Name        *string
	Description *string
	Internal    *bool
	CIDRs       []netip.Prefix
}

// ErrNotFound is returned when a label does not exist.
var ErrNotFound = errors.New("subnet label not found")

// NotFoundError reports that something else is missing, such as a network
// a label doesn't have. It matches ErrNotFound with errors.Is. Message is
// meant for users.
type NotFoundError struct {
	Message string
}

func (e *NotFoundError) Error() string { return e.Message }

// Is reports whether target is ErrNotFound.
func (e *NotFoundError) Is(target error) bool { return target == ErrNotFound }

// Sentinel errors wrapped by *ConflictError.
var (
	ErrNameTaken = errors.New("subnet label name is taken")
	ErrCIDRTaken = errors.New("network belongs to another subnet label")
)

// ValidationError reports invalid input. Message is meant for users.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

func invalid(format string, args ...any) error {
	return &ValidationError{Message: fmt.Sprintf(format, args...)}
}

// ConflictError reports a change that clashes with another label: a name
// already in use or a network that belongs to another label. Message is
// meant for users; Err is ErrNameTaken or ErrCIDRTaken.
type ConflictError struct {
	Message string
	Err     error
}

func (e *ConflictError) Error() string { return e.Message }
func (e *ConflictError) Unwrap() error { return e.Err }

// NameTaken returns the conflict error for a name already in use.
func NameTaken(name string) error {
	return &ConflictError{
		Message: fmt.Sprintf("a subnet label named %q already exists", name),
		Err:     ErrNameTaken,
	}
}

// CIDRTaken returns the conflict error for a network that belongs to
// another label.
func CIDRTaken(p netip.Prefix, owner string) error {
	return &ConflictError{
		Message: fmt.Sprintf("%s already belongs to the subnet label %q", p, owner),
		Err:     ErrCIDRTaken,
	}
}

// NameKey returns the form of a name used to compare names ignoring letter
// case. Two labels can't have names with the same key. The PostgreSQL store
// saves it in its own column, so the database enforces the same rule as Go
// whatever its collation.
func NameKey(name string) string {
	return strings.ToLower(name)
}

// ParseCIDR parses a network such as "10.0.20.0/24" or "2001:db8:20::/48"
// and normalizes it with NormalizePrefix. A single address without a prefix
// length is accepted as a /32 or /128 network.
func ParseCIDR(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	var p netip.Prefix
	if !strings.Contains(s, "/") {
		addr, err := netip.ParseAddr(s)
		if err != nil || addr.Zone() != "" {
			return netip.Prefix{}, badCIDR(s)
		}
		p = netip.PrefixFrom(addr, addr.BitLen())
	} else {
		var err error
		if p, err = netip.ParsePrefix(s); err != nil {
			return netip.Prefix{}, badCIDR(s)
		}
	}
	return NormalizePrefix(p)
}

func badCIDR(s string) error {
	return invalid("%q is not a valid network; use a form such as 10.0.20.0/24 or 2001:db8:20::/48", s)
}

// ParseCIDRs parses each string with ParseCIDR. It returns nil for a nil
// slice, so that "not given" stays distinct from "empty".
func ParseCIDRs(ss []string) ([]netip.Prefix, error) {
	if ss == nil {
		return nil, nil
	}
	out := make([]netip.Prefix, 0, len(ss))
	for _, s := range ss {
		p, err := ParseCIDR(s)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// NormalizePrefix returns the one canonical form of a network:
//
//   - Host bits are zeroed: 10.0.20.5/24 becomes 10.0.20.0/24.
//   - IPv4-mapped IPv6 networks become IPv4: ::ffff:10.0.20.0/120 becomes
//     10.0.20.0/24. Mapped networks shorter than /96 reach outside the
//     mapped range and are rejected.
//   - Zones are rejected.
func NormalizePrefix(p netip.Prefix) (netip.Prefix, error) {
	if !p.IsValid() {
		return netip.Prefix{}, invalid("%q is not a valid network", p.String())
	}
	addr := p.Addr()
	if addr.Zone() != "" {
		return netip.Prefix{}, invalid("%s: networks can't have an IPv6 zone", p)
	}
	bits := p.Bits()
	if addr.Is4In6() {
		if bits < 96 {
			return netip.Prefix{}, invalid("%s is an IPv4-mapped network shorter than /96; write the IPv4 network instead", p)
		}
		addr, bits = addr.Unmap(), bits-96
	}
	return netip.PrefixFrom(addr, bits).Masked(), nil
}

// normalizeAddr returns addr in the form used for matching: IPv4-mapped
// addresses become IPv4, and zones are dropped.
func normalizeAddr(addr netip.Addr) netip.Addr {
	return addr.Unmap().WithZone("")
}

// comparePrefixes orders networks with IPv4 first, then by address, then
// by prefix length.
func comparePrefixes(a, b netip.Prefix) int {
	if c := a.Addr().Compare(b.Addr()); c != 0 {
		return c
	}
	return cmp.Compare(a.Bits(), b.Bits())
}

// cleanName validates and trims a label name.
func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", invalid("enter a name for the subnet label")
	case !utf8.ValidString(name):
		return "", invalid("the name is not valid text")
	case utf8.RuneCountInString(name) > MaxNameLength:
		return "", invalid("the name is longer than %d characters", MaxNameLength)
	case strings.ContainsFunc(name, unicode.IsControl):
		return "", invalid("the name can't contain control characters such as line breaks")
	}
	return name, nil
}

// cleanDescription validates and trims a label description. Line breaks
// are allowed.
func cleanDescription(desc string) (string, error) {
	desc = strings.TrimSpace(desc)
	switch {
	case !utf8.ValidString(desc):
		return "", invalid("the description is not valid text")
	case utf8.RuneCountInString(desc) > MaxDescriptionLength:
		return "", invalid("the description is longer than %d characters", MaxDescriptionLength)
	case strings.ContainsFunc(desc, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }):
		return "", invalid("the description can't contain control characters")
	}
	return desc, nil
}

// cleanCIDRs normalizes, sorts, and removes duplicates from a label's
// networks. A label needs at least one network.
func cleanCIDRs(cidrs []netip.Prefix) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(cidrs))
	seen := make(map[netip.Prefix]bool, len(cidrs))
	for _, p := range cidrs {
		n, err := NormalizePrefix(p)
		if err != nil {
			return nil, err
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	switch {
	case len(out) == 0:
		return nil, invalid("add at least one network to the subnet label")
	case len(out) > MaxCIDRsPerLabel:
		return nil, invalid("a subnet label can have at most %d networks", MaxCIDRsPerLabel)
	}
	sortPrefixes(out)
	return out, nil
}
