// Package devices manages flow exporters (routers and switches).
//
// An exporter is identified by the source address of its export packets.
// The first time flows arrive from a new address, it is recorded as a
// pending device. Its flows are discarded until an admin approves it and
// gives it a name; an admin can also ignore it, which keeps discarding its
// flows without listing it as waiting for approval.
//
// Service keeps every device's status in memory so the device gate in
// internal/ingest can check each batch of flows without a database round
// trip, and it updates that copy as soon as an admin changes a device.
package devices

import (
	"errors"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Status is a device's approval status.
type Status string

// Device statuses.
const (
	StatusPending  Status = "pending"
	StatusApproved Status = "approved"
	StatusIgnored  Status = "ignored"
)

// Valid reports whether s is a known status.
func (s Status) Valid() bool {
	switch s {
	case StatusPending, StatusApproved, StatusIgnored:
		return true
	}
	return false
}

// DirectionFrom is how a device's traffic direction (outbound, inbound,
// internal, router, transit) is derived. It applies at query time, so
// changing it also changes historical reports.
type DirectionFrom string

// Ways to derive direction.
const (
	// DirectionFromInterfaces derives direction from the roles of each
	// record's input and output interfaces. It is the default.
	DirectionFromInterfaces DirectionFrom = "interfaces"
	// DirectionFromAddresses derives direction from whether each record's
	// source and destination are internal addresses, for exporters that
	// don't report usable interfaces (such as one that captures on a
	// single interface). Interfaces marked ignore still apply.
	DirectionFromAddresses DirectionFrom = "addresses"
)

// Valid reports whether d is a known way to derive direction.
func (d DirectionFrom) Valid() bool {
	return d == DirectionFromInterfaces || d == DirectionFromAddresses
}

// ParseDirectionFrom checks a DirectionFrom given by a user.
func ParseDirectionFrom(s string) (DirectionFrom, error) {
	d := DirectionFrom(strings.ToLower(strings.TrimSpace(s)))
	if !d.Valid() {
		return "", &ValidationError{Message: `direction must come from "interfaces" or "addresses"`}
	}
	return d, nil
}

// Device is a stored flow exporter.
type Device struct {
	// ID is the device ID stored with each flow (flow.Record.DeviceID). It
	// is greater than 0 and never reused.
	ID uint32
	// Addr is the source address of the exporter's packets.
	Addr netip.Addr
	// Name is the name an admin gave the device. Approved devices always
	// have one.
	Name   string
	Status Status
	// VendorHint names the exporter's likely vendor, such as "MikroTik",
	// when it is known.
	VendorHint string
	// DirectionFrom is how the direction of the device's traffic is
	// derived. It is never empty.
	DirectionFrom DirectionFrom
	// Protocol is the export protocol of the latest packet, such as "IPFIX".
	Protocol string
	// FirstSeen and LastSeen are when packets from the device first and last
	// arrived, as of the last sync. LastSeen lags by up to the sync interval.
	FirstSeen time.Time
	LastSeen  time.Time
	// PacketRate and FlowRate are export packets and flow records per
	// second, as of the last sync.
	PacketRate float64
	FlowRate   float64
	// CreatedAt is when the device was recorded; UpdatedAt is when an admin
	// last changed it.
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Sighting reports traffic from an exporter, for Store.Record.
type Sighting struct {
	Addr netip.Addr
	// New marks an exporter whose flows reached the device gate, to be
	// added as a pending device if it isn't stored. Other sightings only
	// update stored devices, so a host that sends something other than
	// flows to the collector's port is not listed.
	New        bool
	Protocol   string
	FirstSeen  time.Time
	LastSeen   time.Time
	PacketRate float64
	FlowRate   float64
}

// Errors returned by Service and Store.
var (
	ErrNotFound   = errors.New("device not found")
	ErrNameTaken  = errors.New("another device already has that name")
	ErrNotIgnored = errors.New("the device is not ignored")
	// ErrWrongStatus is returned by Store.Update when Update.IfStatus does
	// not match the device's status.
	ErrWrongStatus = errors.New("the device's status has changed")
)

// ValidationError reports invalid input, such as an empty device name. Its
// message is meant for the user.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

// MaxNameLength is the longest device name, in characters.
const MaxNameLength = 64

// NormalizeName trims a device name and checks that it is valid.
func NormalizeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", &ValidationError{Message: "a device name is required"}
	case !utf8.ValidString(name):
		return "", &ValidationError{Message: "the device name is not valid UTF-8"}
	case utf8.RuneCountInString(name) > MaxNameLength:
		return "", &ValidationError{Message: "the device name is too long"}
	case strings.ContainsFunc(name, unicode.IsControl):
		return "", &ValidationError{Message: "the device name contains control characters"}
	}
	return name, nil
}

// VendorMikroTik is the vendor hint of MikroTik RouterOS devices.
const VendorMikroTik = "MikroTik"

// NormalizeVendorHint trims a vendor hint and checks that it is valid. An
// empty hint is valid and means the vendor is unknown. A hint that matches
// a known vendor, such as VendorMikroTik, regardless of case, is returned
// with that vendor's spelling.
func NormalizeVendorHint(hint string) (string, error) {
	hint = strings.TrimSpace(hint)
	switch {
	case !utf8.ValidString(hint):
		return "", &ValidationError{Message: "the vendor is not valid UTF-8"}
	case utf8.RuneCountInString(hint) > MaxNameLength:
		return "", &ValidationError{Message: "the vendor is too long"}
	case strings.ContainsFunc(hint, unicode.IsControl):
		return "", &ValidationError{Message: "the vendor contains control characters"}
	case strings.EqualFold(hint, VendorMikroTik):
		return VendorMikroTik, nil
	}
	return hint, nil
}

// normalizeAddr returns the form of addr devices are stored under: IPv4
// addresses as IPv4, not IPv4-mapped IPv6, and without an IPv6 zone.
func normalizeAddr(addr netip.Addr) netip.Addr {
	return addr.Unmap().WithZone("")
}
