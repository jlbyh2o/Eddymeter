package query

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// ClickHouse dictionaries the compiled SQL reads at query time. They live in
// the same database as the flows table, are created and kept in sync from
// PostgreSQL by Eddymeter, and must have exactly these names, keys, and
// attributes. A missing key returns the attribute's default, so every
// attribute needs one (shown in brackets).
const (
	// DictDevices names devices and holds what deriving direction from
	// addresses needs.
	//   key:        device_id UInt64
	//   attributes: name String [''],
	//               address IPv6 ['::'] - the device's exporter address,
	//               IPv4 as IPv4-mapped,
	//               direction_from String [''] - "addresses" to derive the
	//               device's direction from addresses (DirectionFromAddresses);
	//               anything else derives it from interface roles
	DictDevices = "dict_devices"

	// DictInterfaces holds interface names and roles. Layout
	// COMPLEX_KEY_HASHED (or another complex-key layout).
	//   key:        (device_id UInt32, if_index UInt32)
	//   attributes: name String [''], description String [''],
	//               role String [''] - "lan", "wan", "ignore", or "" when
	//               no role is set (any other value is read as unassigned)
	DictInterfaces = "dict_interfaces"

	// DictSubnets maps addresses to subnet labels by longest prefix match.
	// Layout IP_TRIE. A label can own several prefixes, IPv4 and IPv6; IPv4
	// prefixes may be written as IPv4 ("10.0.0.0/8") or IPv4-mapped
	// ("::ffff:10.0.0.0/104"). Lookups use the IPv6 address columns.
	//   key:        prefix String (CIDR)
	//   attributes: label_id UInt32 [0] - 0 for InternalNetworks,
	//               scope UInt8 [0] - whether the network is internal
	//               (ScopeInternal) or external (ScopeExternal), for devices
	//               that derive direction from addresses
	DictSubnets = "dict_subnets"

	// DictLabels names subnet labels.
	//   key:        label_id UInt64
	//   attributes: name String ['']
	DictLabels = "dict_labels"

	// DictASNames names autonomous systems.
	//   key:        asn UInt64
	//   attributes: name String ['']
	DictASNames = "dict_as_names"
)

// HourlyColumns are the dimension columns of the hourly rollup table
// (flows_hourly). They have the same names and types as in the flows
// table, so every field's SQL works on both; a field has Rollup set exactly
// when its SQL reads only these columns. The rollup's time column is hour,
// and its counts are bytes, packets, and flows (the number of records).
func HourlyColumns() []string {
	return slices.Clone(hourlyColumns)
}

var hourlyColumns = []string{
	"device_id", "in_if", "out_if",
	"src_addr", "dst_addr", "nat_src_addr", "nat_dst_addr", "service_port", "protocol",
	"src_as", "dst_as", "src_country", "dst_country", "src_vlan", "dst_vlan",
}

// Interface roles as stored in DictInterfaces.
const (
	RoleLAN    = "lan"
	RoleWAN    = "wan"
	RoleIgnore = "ignore"
)

// DirectionFromAddresses is the direction_from value in DictDevices of a
// device whose direction is derived from addresses rather than interface
// roles.
const DirectionFromAddresses = "addresses"

// noAddr is the SQL for the "not present" address.
const noAddr = "toIPv6('::')"

// Network scopes in DictSubnets.
const (
	ScopeInternal = 1
	ScopeExternal = 2
)

// internalNetworks are the networks that are internal without a subnet
// label: private (RFC 1918, RFC 4193 fc00::/7), link-local, loopback,
// "this network", multicast, and limited broadcast, which never reach the
// internet.
var internalNetworks = []string{
	"0.0.0.0/8", "10.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
	"192.168.0.0/16", "224.0.0.0/4", "255.255.255.255/32",
	"::1/128", "fc00::/7", "fe80::/10", "ff00::/8",
}

// InternalNetworks returns the networks DictSubnets must hold with label_id
// 0 and scope ScopeInternal, besides the subnet labels' networks, so that
// they are internal for devices that derive direction from addresses. A
// label network with the same prefix replaces one; a more specific label
// network inside one takes precedence, as in any longest-prefix match.
func InternalNetworks() []netip.Prefix {
	out := make([]netip.Prefix, len(internalNetworks))
	for i, s := range internalNetworks {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

// isInternal returns whether an address expression is an internal address,
// for devices that derive direction from addresses: whether the most
// specific network in DictSubnets that contains it, a subnet label's or one
// of InternalNetworks, is internal. Addresses outside them all are external.
func isInternal(addr string) string {
	return fmt.Sprintf("dictGetUInt8('%s', 'scope', %s) = %d", DictSubnets, addr, ScopeInternal)
}

// roleOf returns the role of the interface in ifCol (in_if or out_if):
// lan, wan, ignore, or unassigned. It doesn't special-case ifIndex 0.
func roleOf(ifCol string) string {
	return fmt.Sprintf("transform(dictGetString('%s', 'role', (device_id, %s)), ['lan', 'wan', 'ignore'], ['lan', 'wan', 'ignore'], 'unassigned')",
		DictInterfaces, ifCol)
}

var (
	inRole  = roleOf("in_if")
	outRole = roleOf("out_if")

	// sqlRoleIn and sqlRoleOut are in.role and out.role.
	sqlRoleIn  = "if(in_if = 0, 'router', " + inRole + ")"
	sqlRoleOut = "if(out_if = 0, 'router', " + outRole + ")"

	// sqlFromAddresses is true for records of devices that derive
	// direction from addresses.
	sqlFromAddresses = fmt.Sprintf("dictGetString('%s', 'direction_from', toUInt64(device_id)) = '%s'",
		DictDevices, DirectionFromAddresses)

	// sqlDirection is the traffic direction: sqlDirectionFromAddresses for
	// devices set to derive it from addresses, else
	// sqlDirectionFromInterfaces.
	sqlDirection = "if(" + sqlFromAddresses + ", " + sqlDirectionFromAddresses + ", " + sqlDirectionFromInterfaces + ")"

	// sqlDirectionFromInterfaces is the direction from interface roles:
	//  1. either interface is 0 (the device itself): router
	//  2. either role is ignore: ignored
	//  3. either role is unassigned: unknown
	//  4. lan->lan internal, lan->wan outbound, wan->lan inbound,
	//     wan->wan transit.
	sqlDirectionFromInterfaces = "multiIf(in_if = 0 OR out_if = 0, 'router', " +
		inRole + " = 'ignore' OR " + outRole + " = 'ignore', 'ignored', " +
		inRole + " = 'unassigned' OR " + outRole + " = 'unassigned', 'unknown', " +
		inRole + " = 'lan', if(" + outRole + " = 'lan', 'internal', 'outbound'), " +
		"if(" + outRole + " = 'lan', 'inbound', 'transit'))"

	// sqlDevAddr is the device's exporter address; sqlSrcIsDevice and
	// sqlDstIsDevice tell whether a record's source or destination is it.
	sqlDevAddr     = fmt.Sprintf("dictGetIPv6('%s', 'address', toUInt64(device_id))", DictDevices)
	sqlSrcIsDevice = "src_addr = " + sqlDevAddr
	sqlDstIsDevice = "dst_addr = " + sqlDevAddr

	// sqlSrcInternal and sqlDstInternalAddr tell whether a record's source
	// and destination (post-NAT if reported) are internal addresses.
	sqlSrcInternal     = isInternal("src_addr")
	sqlDstInternalAddr = isInternal(sqlDstInternal)

	// sqlIgnored is true for a record on an interface marked ignore.
	sqlIgnored = inRole + " = 'ignore' OR " + outRole + " = 'ignore'"

	// sqlDirectionFromAddresses is the direction from addresses:
	//  1. either interface's role is ignore: ignored
	//  2. the source or destination is the device's address: router
	//  3. internal->internal internal, internal->external outbound,
	//     external->internal inbound, external->external transit.
	// Interface roles other than ignore don't matter, so no record is
	// unknown.
	sqlDirectionFromAddresses = "multiIf(" + sqlIgnored + ", 'ignored', " +
		sqlSrcIsDevice + " OR " + sqlDstIsDevice + ", 'router', " +
		sqlSrcInternal + ", if(" + sqlDstInternalAddr + ", 'internal', 'outbound'), " +
		"if(" + sqlDstInternalAddr + ", 'inbound', 'transit'))"

	// sqlInternalSide tells which side of a record is the internal host:
	// 1 the source, 2 the destination, 0 neither. The remote host is the
	// other side.
	sqlInternalSide = "if(" + sqlFromAddresses + ", " + sqlInternalSideFromAddresses + ", " + sqlInternalSideFromInterfaces + ")"

	// sqlInternalSideFromInterfaces is sqlInternalSide from interface
	// roles:
	//
	//   outbound (lan->wan), internal (lan->lan)  source
	//   inbound (wan->lan)                         destination
	//   router, lan->device                        source (the device is remote)
	//   router, device->lan                        destination
	//   router, wan->device                        destination (the device is internal)
	//   router, device->wan                        source
	//   anything else                              neither
	sqlInternalSideFromInterfaces = "multiIf(in_if = 0 AND out_if = 0, 0, " +
		"in_if = 0, multiIf(" + outRole + " = 'lan', 2, " + outRole + " = 'wan', 1, 0), " +
		"out_if = 0, multiIf(" + inRole + " = 'lan', 1, " + inRole + " = 'wan', 2, 0), " +
		inRole + " = 'lan' AND " + outRole + " IN ('lan', 'wan'), 1, " +
		inRole + " = 'wan' AND " + outRole + " = 'lan', 2, 0)"

	// sqlInternalSideFromAddresses is sqlInternalSide from addresses, in
	// the order of sqlDirectionFromAddresses:
	//
	//   ignored                                  neither
	//   router, device->device                   neither
	//   router, device->internal                 destination (the device is remote)
	//   router, device->external                 source (the device is internal)
	//   router, internal->device                 source
	//   router, external->device                 destination
	//   outbound, internal                       source
	//   inbound                                  destination
	//   transit                                  neither
	sqlInternalSideFromAddresses = "multiIf(" + sqlIgnored + ", 0, " +
		sqlSrcIsDevice + " AND " + sqlDstIsDevice + ", 0, " +
		sqlSrcIsDevice + ", if(" + sqlDstInternalAddr + ", 2, 1), " +
		sqlDstIsDevice + ", if(" + sqlSrcInternal + ", 1, 2), " +
		sqlSrcInternal + ", 1, " +
		sqlDstInternalAddr + ", 2, 0)"

	// sqlDstInternal is the destination as the internal host: the post-NAT
	// destination when the exporter reports one (the real host behind
	// NAT), else the destination.
	sqlDstInternal = "if(nat_dst_addr = " + noAddr + ", dst_addr, nat_dst_addr)"

	sqlInternalHost = "multiIf(" + sqlInternalSide + " = 1, src_addr, " + sqlInternalSide + " = 2, " + sqlDstInternal + ", " + noAddr + ")"
	sqlRemoteHost   = "multiIf(" + sqlInternalSide + " = 1, dst_addr, " + sqlInternalSide + " = 2, src_addr, " + noAddr + ")"
	sqlRemoteAS     = "multiIf(" + sqlInternalSide + " = 1, dst_as, " + sqlInternalSide + " = 2, src_as, toUInt32(0))"
	sqlRemoteCC     = "multiIf(" + sqlInternalSide + " = 1, toString(dst_country), " + sqlInternalSide + " = 2, toString(src_country), '')"

	sqlIPVersion = "if(src_addr BETWEEN toIPv6('::ffff:0.0.0.0') AND toIPv6('::ffff:255.255.255.255'), '4', '6')"
)

// subnetOf returns the subnet label ID of an address expression (0 for
// none).
func subnetOf(addr string) string {
	return fmt.Sprintf("if(%s = %s, toUInt32(0), dictGetUInt32('%s', 'label_id', %s))", addr, noAddr, DictSubnets, addr)
}

// columnSQL is how a field maps to SQL: an expression and the ClickHouse
// type of its values.
type columnSQL struct {
	expr string
	typ  string
}

var fieldSQL = map[string]columnSQL{
	"direction":       {sqlDirection, "String"},
	"internal.host":   {sqlInternalHost, "IPv6"},
	"remote.host":     {sqlRemoteHost, "IPv6"},
	"internal.subnet": {subnetOf(sqlInternalHost), "UInt32"},
	"remote.as":       {sqlRemoteAS, "UInt32"},
	"remote.country":  {sqlRemoteCC, "String"},
	"service":         {"service_port", "UInt16"},
	"protocol":        {"protocol", "UInt8"},
	"device":          {"device_id", "UInt32"},
	"in.if":           {"in_if", "UInt32"},
	"out.if":          {"out_if", "UInt32"},
	"in.role":         {sqlRoleIn, "String"},
	"out.role":        {sqlRoleOut, "String"},
	"src.addr":        {"src_addr", "IPv6"},
	"dst.addr":        {"dst_addr", "IPv6"},
	"src.port":        {"src_port", "UInt16"},
	"dst.port":        {"dst_port", "UInt16"},
	"src.as":          {"src_as", "UInt32"},
	"dst.as":          {"dst_as", "UInt32"},
	"src.country":     {"toString(src_country)", "String"},
	"dst.country":     {"toString(dst_country)", "String"},
	"src.subnet":      {subnetOf("src_addr"), "UInt32"},
	"dst.subnet":      {subnetOf("dst_addr"), "UInt32"},
	"nat.src.addr":    {"nat_src_addr", "IPv6"},
	"nat.dst.addr":    {"nat_dst_addr", "IPv6"},
	"nat.src.port":    {"nat_src_port", "UInt16"},
	"nat.dst.port":    {"nat_dst_port", "UInt16"},
	"src.vlan":        {"src_vlan", "UInt16"},
	"dst.vlan":        {"dst_vlan", "UInt16"},
	"src.mac":         {"src_mac", "UInt64"},
	"dst.mac":         {"dst_mac", "UInt64"},
	"tcp.flags":       {"tcp_flags", "UInt8"},
	"ip.version":      {sqlIPVersion, "String"},
	"bytes":           {"bytes", "UInt64"},
	"packets":         {"packets", "UInt64"},
}

// GroupExpr returns the ClickHouse expression for a field used as a
// group-by dimension, and false if the field can't be grouped by. Interface
// fields return a (device_id, ifIndex) tuple, and label fields the label ID
// (0 for none); look names up with DictInterfaces and DictLabels.
func GroupExpr(field string) (string, bool) {
	f, ok := fieldsByName[strings.ToLower(field)]
	if !ok || !f.GroupBy {
		return "", false
	}
	c := fieldSQL[f.Name]
	if f.Type == TypeIface {
		return "(device_id, " + c.expr + ")", true
	}
	return c.expr, true
}

// nameContains returns a case-insensitive substring match of the current
// name of the entity in a field against param.
func nameContains(f *Field, expr, param string) string {
	pos := func(name string) string {
		return fmt.Sprintf("positionCaseInsensitiveUTF8(%s, %s) > 0", name, param)
	}
	switch f.Type {
	case TypeASN:
		return pos(fmt.Sprintf("dictGetString('%s', 'name', toUInt64(%s))", DictASNames, expr))
	case TypeLabel:
		return pos(fmt.Sprintf("dictGetString('%s', 'name', toUInt64(%s))", DictLabels, expr))
	case TypeDevice:
		return pos(fmt.Sprintf("dictGetString('%s', 'name', toUInt64(%s))", DictDevices, expr))
	case TypeIface:
		key := "(device_id, " + expr + ")"
		return "(" + pos(fmt.Sprintf("dictGetString('%s', 'name', %s)", DictInterfaces, key)) + " OR " +
			pos(fmt.Sprintf("dictGetString('%s', 'description', %s)", DictInterfaces, key)) + ")"
	}
	return "0"
}
