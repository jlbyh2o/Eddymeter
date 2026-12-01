package interfaces

import (
	"fmt"
	"math"
	"net/netip"
	"unicode"
)

// Thresholds of the traffic-based suggestion.
const (
	// MinClassifiedFlows is how many flows with an IPv4 address on the far
	// side an interface needs before its traffic suggests a role.
	MinClassifiedFlows = 50
	// SuggestShare is the share of classified bytes, public or private, that
	// suggests a role: WAN for public, LAN for private.
	SuggestShare = 0.8
	// KeepShare is the share an interface needs to keep a role it is
	// already suggested. The gap keeps a share near SuggestShare from
	// switching the role on and off, which would change past reports each
	// time.
	KeepShare = 0.6
)

// Name keywords. A name suggests WAN or LAN when it contains a keyword of
// only one of the two roles. The words "wan" and "lan" are checked first,
// so "vlan-wan" (a WAN carried on a VLAN) suggests WAN.
var (
	strongKeywords = map[string]Role{"wan": RoleWAN, "lan": RoleLAN}
	keywords       = map[string]Role{
		"isp": RoleWAN, "uplink": RoleWAN, "upstream": RoleWAN, "internet": RoleWAN,
		"inet": RoleWAN, "pppoe": RoleWAN, "lte": RoleWAN, "wwan": RoleWAN,
		"cellular": RoleWAN, "dsl": RoleWAN, "adsl": RoleWAN, "vdsl": RoleWAN,
		"fiber": RoleWAN, "starlink": RoleWAN, "modem": RoleWAN,
		"fibre":   RoleWAN, //nolint:misspell // interface names may use British spelling
		"outside": RoleWAN, "external": RoleWAN,

		"bridge": RoleLAN, "vlan": RoleLAN, "guest": RoleLAN, "office": RoleLAN,
		"wlan": RoleLAN, "wifi": RoleLAN, "wireless": RoleLAN, "home": RoleLAN,
		"inside": RoleLAN, "internal": RoleLAN, "iot": RoleLAN, "dmz": RoleLAN,
		"mgmt": RoleLAN, "management": RoleLAN, "servers": RoleLAN, "voice": RoleLAN,
	}
)

// Suggest returns the role Flowalyzer suggests for an interface, if any:
//
//  1. From its names (the name an admin gave it, then its SNMP
//     description, ifAlias, which an admin wrote on the device, then its
//     SNMP name, ifName): a name with a WAN keyword such as "wan", "isp",
//     "uplink", or "pppoe" suggests WAN; one with a LAN keyword such as
//     "lan", "bridge", "vlan", or "guest" suggests LAN.
//  2. From its traffic, which works without names: if at least
//     SuggestShare of the IPv4 bytes on the interface are to or from public
//     addresses on its far side, it is likely a WAN; if that much is to or
//     from private addresses, a LAN. An interface already suggested that
//     role keeps it while the share stays at KeepShare or more. IPv6 is not
//     used, because LAN hosts usually have public IPv6 addresses too.
//
// Names win over traffic, because they are an admin's own words.
func Suggest(in Interface) Suggestion {
	names := []struct{ kind, text string }{
		{"name", in.Name}, {"description", in.SNMPDescription}, {"name", in.SNMPName},
	}
	for _, n := range names {
		if role, word := roleFromName(n.text); role != RoleUnassigned {
			return Suggestion{Role: role, Reason: fmt.Sprintf("the %s %q contains %q", n.kind, n.text, word)}
		}
	}
	return suggestFromTraffic(in.Stats, in.Suggestion.Role)
}

// suggestFromTraffic suggests a role from an interface's traffic. prev is
// the role suggested before, which needs only KeepShare to stay.
func suggestFromTraffic(s Stats, prev Role) Suggestion {
	share, ok := s.PublicShare()
	if !ok || s.ClassifiedFlows < MinClassifiedFlows {
		return Suggestion{}
	}
	threshold := func(role Role) float64 {
		if role == prev {
			return KeepShare
		}
		return SuggestShare
	}
	switch {
	case share >= threshold(RoleWAN):
		return Suggestion{Role: RoleWAN, Reason: fmt.Sprintf(
			"%d%% of IPv4 traffic on this interface is to or from public addresses", percent(share))}
	case 1-share >= threshold(RoleLAN):
		return Suggestion{Role: RoleLAN, Reason: fmt.Sprintf(
			"%d%% of IPv4 traffic on this interface is to or from private addresses", percent(1-share))}
	}
	return Suggestion{}
}

// percent rounds a share down to a whole percentage, so a share just under
// 100% isn't shown as 100%.
func percent(share float64) int {
	return int(math.Floor(share*100 + 1e-9))
}

// roleFromName returns the role a name suggests and the keyword that
// suggests it, or RoleUnassigned if the name has no keyword or has
// keywords of both roles.
func roleFromName(name string) (Role, string) {
	words := nameWords(name)
	for _, table := range []map[string]Role{strongKeywords, keywords} {
		var role Role
		var word string
		for _, w := range words {
			r, ok := table[w]
			switch {
			case !ok:
			case role == RoleUnassigned:
				role, word = r, w
			case r != role:
				return RoleUnassigned, ""
			}
		}
		if role != RoleUnassigned {
			return role, word
		}
	}
	return RoleUnassigned, ""
}

// nameWords splits a name into lowercase words of letters. Digits,
// punctuation, spaces, and a change from lower to upper case separate
// words: "pppoe-out1" is "pppoe" and "out"; "HomeLAN" is "home" and "lan";
// "vlan20" is "vlan".
func nameWords(name string) []string {
	var words []string
	var cur []rune
	prevLower := false
	flush := func() {
		if len(cur) > 0 {
			words = append(words, string(cur))
			cur = cur[:0]
		}
	}
	for _, r := range name {
		if !unicode.IsLetter(r) {
			flush()
			prevLower = false
			continue
		}
		if prevLower && unicode.IsUpper(r) {
			flush()
		}
		prevLower = unicode.IsLower(r)
		cur = append(cur, unicode.ToLower(r))
	}
	flush()
	return words
}

// addrClass is the kind of an address on the far side of an interface.
type addrClass uint8

const (
	classOther addrClass = iota // IPv6, multicast, broadcast, unspecified, or missing
	classPublic
	classPrivate
)

// sharedAddressSpace is the shared address space used for carrier-grade
// NAT (RFC 6598).
var sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10")

func classify(addr netip.Addr) addrClass {
	addr = addr.Unmap()
	switch {
	case !addr.Is4():
		return classOther
	case addr.IsPrivate(), addr.IsLoopback(), addr.IsLinkLocalUnicast(), sharedAddressSpace.Contains(addr):
		return classPrivate
	case addr.IsGlobalUnicast():
		return classPublic
	}
	return classOther
}
