package query

import (
	"context"
	"iter"
	"net/netip"
)

// Sources are where the engine looks up names. Every field is optional: with
// a nil source, numbers and addresses still work, and names of that kind are
// reported as unknown. The engine doesn't cache across calls, so sources
// should be cheap to call or cache themselves.
type Sources struct {
	ASNames    ASNames
	Countries  Countries // nil means the built-in table (EmbeddedCountries)
	Services   Services
	Protocols  Protocols
	Devices    Devices
	Interfaces Interfaces
	Labels     SubnetLabels
}

// ASNames looks up AS organization names from reference data.
type ASNames interface {
	// ASName returns the name of an AS number, or "" if unknown.
	ASName(number uint32) string
	// LookupASName returns the AS numbers whose name equals name, ignoring
	// letter case, in ascending order; nil if none.
	LookupASName(name string) []uint32
	// ASNames returns every known AS number and name, for suggestions.
	ASNames() iter.Seq2[uint32, string]
}

// Countries maps ISO 3166-1 alpha-2 codes to English names and back.
type Countries interface {
	// CountryName returns the English name of a code (in any letter case),
	// or "" if unknown.
	CountryName(code string) string
	// LookupCountry returns the code for a code, English name, or alias, in
	// any letter case, and the canonical spelling of what was matched (the
	// code in upper case, or the name as listed).
	LookupCountry(s string) (code, canonical string, ok bool)
	// CountryNames returns every accepted code, name, and alias, for
	// suggestions.
	CountryNames() iter.Seq[string]
}

// Services maps service names to transport ports.
type Services interface {
	// LookupServicePorts returns the ports registered under a service name
	// (in any letter case) for any transport protocol, ascending and without
	// duplicates; nil if unknown.
	LookupServicePorts(name string) []uint16
	// ServiceNames returns every service name, for suggestions.
	ServiceNames() iter.Seq[string]
}

// Protocols maps IP protocol keywords to numbers.
type Protocols interface {
	// LookupProtocol returns the number of a protocol keyword or display
	// name, in any letter case, such as "tcp" or "ICMPv6".
	LookupProtocol(name string) (uint8, bool)
	// ProtocolNames returns every protocol keyword, for suggestions.
	ProtocolNames() iter.Seq[string]
}

// Device is an approved exporter.
type Device struct {
	ID   uint32
	Name string // unique, ignoring letter case
	// Addr is the exporter's address.
	Addr netip.Addr
}

// Devices lists devices.
type Devices interface {
	ListDevices(ctx context.Context) ([]Device, error)
}

// Interface is an interface of a device.
type Interface struct {
	Device  uint32
	IfIndex uint32
	// Name is the interface name, such as "ether1", unique per device.
	Name string
	// Description is the human description, such as "ISP Uplink" (may be
	// empty).
	Description string
}

// Interfaces lists interfaces of all devices.
type Interfaces interface {
	ListInterfaces(ctx context.Context) ([]Interface, error)
}

// SubnetLabel is a named group of networks.
type SubnetLabel struct {
	ID       uint32
	Name     string // unique, ignoring letter case
	Prefixes []netip.Prefix
}

// SubnetLabels lists subnet labels.
type SubnetLabels interface {
	ListSubnetLabels(ctx context.Context) ([]SubnetLabel, error)
}
