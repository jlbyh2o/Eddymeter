package query

import (
	"slices"
	"strings"
)

// Type is a field's value type. It decides which operators and values the
// field accepts.
type Type string

// Field value types.
const (
	TypeAddr    Type = "addr"    // IP address; CIDR or subnet label with within
	TypePort    Type = "port"    // 0-65535 or a service name
	TypeASN     Type = "asn"     // AS number or AS name
	TypeCountry Type = "country" // ISO 3166-1 alpha-2 code or English name
	TypeLabel   Type = "label"   // subnet label
	TypeDevice  Type = "device"  // device name or exporter address
	TypeIface   Type = "iface"   // interface name, ifIndex, or router
	TypeEnum    Type = "enum"    // one of the field's Values
	TypeProto   Type = "proto"   // IP protocol number or keyword
	TypeUint    Type = "uint"    // unsigned integer
	TypeFlags   Type = "flags"   // TCP flags
	TypeMAC     Type = "mac"     // MAC address
)

// Field describes one field of the filter language. The catalog is exported
// so the API can serve it to the UI's filter builder and documentation.
type Field struct {
	// Name is the text name, such as "src.addr".
	Name string `json:"name"`
	// Label is the builder label, such as "Source address".
	Label string `json:"label"`
	// Type is the value type.
	Type Type `json:"type"`
	// Operators lists the operators the field accepts, in display order.
	Operators []Op `json:"operators"`
	// Values lists the allowed values of an enum field.
	Values []string `json:"values,omitempty"`
	// Hint describes the accepted values, for the builder's value input.
	Hint string `json:"hint"`
	// Description is a one-line explanation.
	Description string `json:"description"`
	// GroupBy is true if the field is also valid as a group-by dimension.
	GroupBy bool `json:"group_by"`
	// Rollup is true if the field can be read from the hourly rollup: its
	// SQL uses only HourlyColumns. A filter or group-by that uses a field
	// without it needs raw flow records.
	Rollup bool `json:"rollup"`
	// Derived is true for fields computed at query time from other columns
	// and from names (direction, roles, internal and remote host, labels).
	Derived bool `json:"derived"`
	// EitherSide is true for unprefixed fields such as addr that match if
	// any side matches.
	EitherSide bool `json:"either_side"`
	// AcceptsNone is true if the field accepts the none keyword.
	AcceptsNone bool `json:"accepts_none"`

	// sides lists the member fields of an either-side field.
	sides []string
	// max is the largest numeric value (0 = the type's default).
	max uint64
	// counts is true for byte and packet counts, which take SI suffixes.
	counts bool
	// natAddr is true for post-NAT address fields.
	natAddr bool
}

var (
	opsEquality = []Op{OpEq, OpNe, OpIn, OpNotIn}
	opsOrdered  = []Op{OpEq, OpNe, OpIn, OpNotIn, OpGt, OpLt, OpGe, OpLe}
	opsAddr     = []Op{OpEq, OpNe, OpIn, OpNotIn, OpWithin, OpNotWithin}
	opsNamed    = []Op{OpEq, OpNe, OpIn, OpNotIn, OpContains, OpNotContains}
	opsASN      = []Op{OpEq, OpNe, OpIn, OpNotIn, OpGt, OpLt, OpGe, OpLe, OpContains, OpNotContains}
	opsFlags    = []Op{OpEq, OpNe, OpContains, OpNotContains}
)

// Enum values.
var (
	// Directions, from the input and output interface roles.
	Directions = []string{"outbound", "inbound", "internal", "router", "transit", "ignored", "unknown"}
	// RoleValues are the values of in.role and out.role: the interface
	// roles, plus router (ifIndex 0) and unassigned (no role set).
	RoleValues = []string{"lan", "wan", "ignore", "router", "unassigned"}
	// IPVersions are the values of ip.version.
	IPVersions = []string{"4", "6"}
)

const (
	hintAddr    = "IP address; with within, a network (CIDR) or subnet label"
	hintAddrNAT = "IP address, or none; with within, a network (CIDR) or subnet label"
	hintPort    = "port number or service name, such as 443 or https"
	hintASN     = "AS number or name, such as 13335, AS13335, or \"Cloudflare\""
	hintCountry = "country code or name, such as US or \"United States\", or none"
	hintLabel   = "subnet label, or none for addresses without one"
	hintIface   = "interface name, \"Device/interface\", ifIndex, or router"
)

func pair(prefixName, prefixLabel string, f Field) []Field {
	src, dst := f, f
	src.Name, src.Label = "src."+prefixName, "Source "+prefixLabel
	dst.Name, dst.Label = "dst."+prefixName, "Destination "+prefixLabel
	src.Description = strings.ReplaceAll(f.Description, "%s", "source")
	dst.Description = strings.ReplaceAll(f.Description, "%s", "destination")
	return []Field{src, dst}
}

func either(name, label string, base Field, sides ...string) Field {
	f := base
	f.Name, f.Label = name, label+" (either side)"
	f.Description = "Matches if any of " + strings.Join(sides, ", ") + " matches; negated operators mean no side matches."
	f.EitherSide, f.GroupBy, f.AcceptsNone = true, false, false
	f.sides = sides
	f.Operators = slices.DeleteFunc(slices.Clone(base.Operators), Op.ordering)
	return f
}

func buildCatalog() []Field {
	var fs []Field
	add := func(f ...Field) { fs = append(fs, f...) }

	add(
		Field{Name: "direction", Label: "Direction", Type: TypeEnum, Operators: opsEquality, Values: Directions,
			Hint:        "outbound, inbound, internal, router, transit, ignored, or unknown",
			Description: "Traffic direction, from the input and output interface roles, or from the addresses for devices set to use them.",
			GroupBy:     true, Rollup: true, Derived: true},
		Field{Name: "internal.host", Label: "Internal host", Type: TypeAddr, Operators: opsAddr, Hint: hintAddrNAT,
			Description: "The endpoint on the inside of the conversation (the real host behind NAT for inbound traffic).",
			GroupBy:     true, Rollup: true, Derived: true, AcceptsNone: true},
		Field{Name: "remote.host", Label: "Remote host", Type: TypeAddr, Operators: opsAddr, Hint: hintAddrNAT,
			Description: "The other endpoint of the conversation.",
			GroupBy:     true, Rollup: true, Derived: true, AcceptsNone: true},
		Field{Name: "internal.subnet", Label: "Internal subnet", Type: TypeLabel, Operators: opsNamed, Hint: hintLabel,
			Description: "The subnet label of the internal host.",
			GroupBy:     true, Rollup: true, Derived: true, AcceptsNone: true},
		Field{Name: "remote.as", Label: "Remote AS", Type: TypeASN, Operators: opsASN, Hint: hintASN,
			Description: "The AS of the remote host.",
			GroupBy:     true, Rollup: true, Derived: true},
		Field{Name: "remote.country", Label: "Remote country", Type: TypeCountry, Operators: opsEquality, Hint: hintCountry,
			Description: "The country of the remote host.",
			GroupBy:     true, Rollup: true, Derived: true, AcceptsNone: true},
		Field{Name: "service", Label: "Service", Type: TypePort, Operators: opsOrdered, Hint: hintPort,
			Description: "The service-side port of the conversation: the known service port, else the lower port; 0 for protocols without ports.",
			GroupBy:     true, Rollup: true},
		Field{Name: "protocol", Label: "Protocol", Type: TypeProto, Operators: opsEquality,
			Hint:        "protocol number or name, such as 6 or tcp",
			Description: "The IP protocol.", GroupBy: true, Rollup: true, max: 255},
		Field{Name: "device", Label: "Device", Type: TypeDevice, Operators: opsNamed,
			Hint:        "device name or exporter address",
			Description: "The device that exported the flow.", GroupBy: true, Rollup: true},
		Field{Name: "in.if", Label: "Input interface", Type: TypeIface, Operators: opsNamed, Hint: hintIface,
			Description: "The interface the traffic entered the device on.", GroupBy: true, Rollup: true},
		Field{Name: "out.if", Label: "Output interface", Type: TypeIface, Operators: opsNamed, Hint: hintIface,
			Description: "The interface the traffic left the device on.", GroupBy: true, Rollup: true},
		Field{Name: "in.role", Label: "Input interface role", Type: TypeEnum, Operators: opsEquality, Values: RoleValues,
			Hint:        "lan, wan, ignore, router, or unassigned",
			Description: "The role of the input interface.", GroupBy: true, Rollup: true, Derived: true},
		Field{Name: "out.role", Label: "Output interface role", Type: TypeEnum, Operators: opsEquality, Values: RoleValues,
			Hint:        "lan, wan, ignore, router, or unassigned",
			Description: "The role of the output interface.", GroupBy: true, Rollup: true, Derived: true},
	)

	addrF := Field{Type: TypeAddr, Operators: opsAddr, Hint: hintAddr, Description: "The %s address as received.", GroupBy: true, Rollup: true}
	add(pair("addr", "address", addrF)...)
	add(either("addr", "Address", addrF, "src.addr", "dst.addr", "nat.src.addr", "nat.dst.addr"))

	portF := Field{Type: TypePort, Operators: opsOrdered, Hint: hintPort, Description: "The %s port as received.", GroupBy: true}
	add(pair("port", "port", portF)...)
	add(either("port", "Port", portF, "src.port", "dst.port", "nat.src.port", "nat.dst.port"))

	asF := Field{Type: TypeASN, Operators: opsASN, Hint: hintASN, Description: "The AS of the %s address.", GroupBy: true, Rollup: true}
	add(pair("as", "AS", asF)...)
	add(either("as", "AS", asF, "src.as", "dst.as"))

	countryF := Field{Type: TypeCountry, Operators: opsEquality, Hint: hintCountry,
		Description: "The country of the %s address.", GroupBy: true, Rollup: true, AcceptsNone: true}
	add(pair("country", "country", countryF)...)
	add(either("country", "Country", countryF, "src.country", "dst.country"))

	subnetF := Field{Type: TypeLabel, Operators: opsNamed, Hint: hintLabel,
		Description: "The most specific subnet label covering the %s address.", GroupBy: true, Rollup: true, Derived: true, AcceptsNone: true}
	add(pair("subnet", "subnet", subnetF)...)
	add(either("subnet", "Subnet", subnetF, "src.subnet", "dst.subnet"))

	natAddr := Field{Name: "nat.src.addr", Label: "Post-NAT source address", Type: TypeAddr, Operators: opsAddr, Hint: hintAddrNAT,
		Description: "The source address after NAT; none when the exporter doesn't report it.", GroupBy: true, Rollup: true, AcceptsNone: true, natAddr: true}
	add(natAddr)
	natAddr.Name, natAddr.Label = "nat.dst.addr", "Post-NAT destination address"
	natAddr.Description = "The destination address after NAT; none when the exporter doesn't report it."
	add(natAddr)
	add(
		Field{Name: "nat.src.port", Label: "Post-NAT source port", Type: TypePort, Operators: opsOrdered, Hint: hintPort,
			Description: "The source port after NAT; 0 when the exporter doesn't report it.", GroupBy: true},
		Field{Name: "nat.dst.port", Label: "Post-NAT destination port", Type: TypePort, Operators: opsOrdered, Hint: hintPort,
			Description: "The destination port after NAT; 0 when the exporter doesn't report it.", GroupBy: true},
	)

	vlanF := Field{Type: TypeUint, Operators: opsOrdered, Hint: "VLAN ID 1-4094, or none",
		Description: "The %s VLAN ID.", GroupBy: true, Rollup: true, AcceptsNone: true, max: 4095}
	add(pair("vlan", "VLAN", vlanF)...)
	add(either("vlan", "VLAN", vlanF, "src.vlan", "dst.vlan"))

	macF := Field{Type: TypeMAC, Operators: opsEquality, Hint: "MAC address, such as 00:11:22:33:44:55",
		Description: "The %s MAC address.", GroupBy: true}
	add(pair("mac", "MAC", macF)...)
	add(either("mac", "MAC", macF, "src.mac", "dst.mac"))

	ifF := Field{Type: TypeIface, Operators: opsNamed, Hint: hintIface, Rollup: true}
	add(either("if", "Interface", ifF, "in.if", "out.if"))

	add(
		Field{Name: "tcp.flags", Label: "TCP flags", Type: TypeFlags, Operators: opsFlags,
			Hint:        "flag names joined with +, such as syn or syn+ack, or a number",
			Description: "TCP flags seen in the flow. = means exactly these flags; contains means at least these.",
			GroupBy:     true, max: 255},
		Field{Name: "ip.version", Label: "IP version", Type: TypeEnum, Operators: opsEquality, Values: IPVersions,
			Hint: "4 or 6", Description: "The IP version of the flow.", GroupBy: true, Rollup: true, Derived: true},
		Field{Name: "bytes", Label: "Bytes (per flow record)", Type: TypeUint, Operators: opsOrdered,
			Hint:        "number, with an optional k, M, G, or T suffix (powers of 1000)",
			Description: "The bytes in one flow record, already scaled by the sampling rate.", counts: true},
		Field{Name: "packets", Label: "Packets (per flow record)", Type: TypeUint, Operators: opsOrdered,
			Hint:        "number, with an optional k, M, G, or T suffix (powers of 1000)",
			Description: "The packets in one flow record, already scaled by the sampling rate.", counts: true},
	)
	return fs
}

var (
	catalog      = buildCatalog()
	fieldsByName = func() map[string]*Field {
		m := make(map[string]*Field, len(catalog))
		for i := range catalog {
			m[catalog[i].Name] = &catalog[i]
		}
		return m
	}()
)

// Fields returns the field catalog in display order. The slice is a copy;
// callers may modify it.
func Fields() []Field {
	out := slices.Clone(catalog)
	for i := range out {
		out[i].Operators = slices.Clone(out[i].Operators)
		out[i].Values = slices.Clone(out[i].Values)
	}
	return out
}

// LookupField returns the catalog entry for a field name (in any letter
// case).
func LookupField(name string) (Field, bool) {
	f, ok := fieldsByName[strings.ToLower(name)]
	if !ok {
		return Field{}, false
	}
	return *f, true
}

func (f *Field) allows(op Op) bool {
	return slices.Contains(f.Operators, op)
}

// maxValue returns the largest number the field accepts.
func (f *Field) maxValue() uint64 {
	if f.max != 0 {
		return f.max
	}
	switch f.Type {
	case TypePort:
		return 65535
	case TypeASN:
		return 1<<32 - 1
	case TypeIface:
		return 1<<32 - 1
	}
	return 1<<64 - 1
}
