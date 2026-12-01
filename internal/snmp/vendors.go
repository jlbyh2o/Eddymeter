package snmp

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// Vendor is a device's vendor as its SNMP agent identifies it.
type Vendor struct {
	// Name is the vendor as people know it, with the operating system
	// where the vendor has several, such as "MikroTik RouterOS" or
	// "Cisco IOS XE".
	Name string
	// Guide is the ID of the device guide for it (internal/setuphelp and
	// web/src/lib/device-guides), or "" if there is none yet.
	Guide string
}

// vendorRow maps a sysObjectID prefix, and optionally a sysDescr pattern,
// to a vendor.
type vendorRow struct {
	// prefix is the start of sysObjectID below 1.3.6.1.4.1 (the IANA
	// private enterprises arc): an enterprise number, such as "14988",
	// optionally followed by more arcs, such as "8072.3.2.10".
	prefix string
	// descr, if not empty, must match sysDescr.
	descr  string
	vendor Vendor
}

// vendors maps a device's sysObjectID and sysDescr to its vendor and
// device guide. Enterprise numbers are from IANA's Private Enterprise
// Numbers registry, https://www.iana.org/assignments/enterprise-numbers/.
//
// A row matches a device whose sysObjectID is 1.3.6.1.4.1.<prefix> or
// starts with 1.3.6.1.4.1.<prefix>., and, if the row has a descr pattern,
// whose sysDescr matches it. Rows with a pattern are tried first, then rows
// without; within each, longer prefixes first, and then table order. So a
// vendor with several operating systems lists a row with a pattern for
// each, and a row without one for the rest.
//
// Adding a device guide adds its rows here (see
// docs/adding-a-device-guide.md). Rows with no guide still give a readable
// vendor name; set their guide when the vendor's guide is added.
// vendors_test.go checks every guide ID against the guides.
var vendors = []vendorRow{
	// MikroTik (14988). The guide is for RouterOS; SwOS switches can't
	// export flows.
	{"14988", `(?i)\bSwOS\b`, Vendor{"MikroTik SwOS", ""}},
	{"14988", "", Vendor{"MikroTik RouterOS", "mikrotik"}},

	// Ubiquiti (41112). EdgeRouters run EdgeOS; UniFi devices are set up
	// through their controller, which the EdgeOS guide doesn't cover.
	{"41112", `(?i)unifi`, Vendor{"Ubiquiti UniFi", ""}},
	{"41112", `^EdgeOS\b`, Vendor{"Ubiquiti EdgeOS", "edgeos"}},
	{"41112", "", Vendor{"Ubiquiti", ""}},

	// net-snmp (8072): software routers and firewalls whose agent is
	// net-snmp report its enterprise, with an OS-specific sysDescr.
	// 8072.3.2 is net-snmp's agent OIDs: 10 for Linux, 8 for FreeBSD
	// (NET-SNMP-TC). OPNsense and pfSense report plain FreeBSD unless
	// sysDescr names them, so they are told apart only when it does.
	{"8072", `^EdgeOS\b`, Vendor{"Ubiquiti EdgeOS", "edgeos"}},
	{"8072", `^VyOS\b`, Vendor{"VyOS", "vyos"}},
	{"8072", `(?i)\bOpenWrt\b`, Vendor{"OpenWrt", "openwrt"}},
	{"8072", `(?i)\bOPNsense\b`, Vendor{"OPNsense", "opnsense"}},
	{"8072", `(?i)\bpfSense\b`, Vendor{"pfSense", "pfsense"}},
	{"8072.3.2.10", "", Vendor{"Linux (net-snmp)", ""}},
	{"8072.3.2.8", "", Vendor{"FreeBSD (net-snmp)", ""}},
	{"8072", "", Vendor{"net-snmp", ""}},

	// Fraunhofer FOKUS (12325): FreeBSD's bsnmpd ("begemot") agent, which
	// pfSense uses.
	{"12325", `(?i)\bOPNsense\b`, Vendor{"OPNsense", "opnsense"}},
	{"12325", `(?i)\bpfSense\b`, Vendor{"pfSense", "pfsense"}},
	{"12325", "", Vendor{"FreeBSD (bsnmpd)", ""}},

	// VyOS (44641).
	{"44641", "", Vendor{"VyOS", "vyos"}},

	// TP-Link (11863).
	{"11863", `(?i)\bJetStream\b|\bOmada\b`, Vendor{"TP-Link Omada switch", "omada-switch"}},
	{"11863", "", Vendor{"TP-Link", ""}},

	// Fortinet (12356); FortiGate's sysObjectIDs are under 12356.101.
	{"12356.101", "", Vendor{"Fortinet FortiGate", ""}},
	{"12356", "", Vendor{"Fortinet", ""}},

	// Cisco (9), by operating system.
	{"9", `IOS[ -]?XE`, Vendor{"Cisco IOS XE", ""}},
	{"9", `IOS XR`, Vendor{"Cisco IOS XR", ""}},
	{"9", `NX-OS`, Vendor{"Cisco NX-OS", ""}},
	{"9", `Adaptive Security Appliance`, Vendor{"Cisco ASA", ""}},
	{"9", `Firepower Threat Defense`, Vendor{"Cisco Firepower", ""}},
	{"9", `Cisco IOS Software|Internetwork Operating System`, Vendor{"Cisco IOS", ""}},
	{"9", "", Vendor{"Cisco", ""}},

	// Cisco Meraki (29671).
	{"29671", "", Vendor{"Cisco Meraki", ""}},

	// SonicWall (8741).
	{"8741", "", Vendor{"SonicWall", ""}},

	// Palo Alto Networks (25461).
	{"25461", "", Vendor{"Palo Alto Networks", ""}},

	// Sophos (2604), and Astaro (9789), maker of Sophos UTM.
	{"2604", "", Vendor{"Sophos", ""}},
	{"9789", "", Vendor{"Sophos UTM", ""}},

	// Juniper Networks (2636).
	{"2636", "", Vendor{"Juniper Junos", ""}},

	// Arista Networks (30065).
	{"30065", "", Vendor{"Arista EOS", ""}},

	// Aruba (14823); HPE Aruba switches report Hewlett-Packard (11, AOS-S)
	// or Hewlett Packard Enterprise (47196, AOS-CX).
	{"14823", "", Vendor{"Aruba", ""}},
	{"11", `(?i)\baruba\b`, Vendor{"HPE Aruba", ""}},
	{"11", "", Vendor{"HP", ""}},
	{"47196", `(?i)\baruba`, Vendor{"HPE Aruba", ""}},
	{"47196", "", Vendor{"Hewlett Packard Enterprise", ""}},

	// Ruckus (25053); Ruckus ICX switches report Brocade (1991), formerly
	// Foundry Networks.
	{"25053", "", Vendor{"Ruckus", ""}},
	{"1991", `(?i)\bruckus\b|\bICX`, Vendor{"Ruckus ICX", ""}},
	{"1991", "", Vendor{"Brocade", ""}},
}

// enterprisesPrefix is the private enterprises arc, 1.3.6.1.4.1, followed
// by a dot.
const enterprisesPrefix = "1.3.6.1.4.1."

// vendorRule is a vendorRow ready to match.
type vendorRule struct {
	prefix string // with enterprisesPrefix
	descr  *regexp.Regexp
	vendor Vendor
}

// vendorRules are the vendors rows in the order they are tried.
var vendorRules = compileVendors(vendors)

func compileVendors(rows []vendorRow) []vendorRule {
	rules := make([]vendorRule, len(rows))
	for i, r := range rows {
		rules[i] = vendorRule{prefix: enterprisesPrefix + r.prefix, vendor: r.vendor}
		if r.descr != "" {
			rules[i].descr = regexp.MustCompile(r.descr)
		}
	}
	slices.SortStableFunc(rules, func(a, b vendorRule) int {
		return cmp.Or(
			cmp.Compare(boolRank(b.descr != nil), boolRank(a.descr != nil)),
			cmp.Compare(strings.Count(b.prefix, "."), strings.Count(a.prefix, ".")),
		)
	})
	return rules
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// DetectVendor returns the vendor that a device's sysObjectID (dotted,
// with or without a leading dot) and sysDescr name, if the vendor table
// knows it.
func DetectVendor(sysObjectID, sysDescr string) (Vendor, bool) {
	oid := strings.TrimPrefix(sysObjectID, ".")
	if !strings.HasPrefix(oid, enterprisesPrefix) {
		return Vendor{}, false
	}
	for _, r := range vendorRules {
		if oid != r.prefix && !strings.HasPrefix(oid, r.prefix+".") {
			continue
		}
		if r.descr == nil || r.descr.MatchString(sysDescr) {
			return r.vendor, true
		}
	}
	return Vendor{}, false
}
