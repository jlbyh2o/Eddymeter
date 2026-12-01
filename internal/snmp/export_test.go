package snmp

import (
	"net/netip"
	"testing"
)

// StartTestAgent starts a fake SNMP v2c agent of a MikroTik router with
// one interface, ether1, for the package's external tests.
func StartTestAgent(t *testing.T, community string) netip.AddrPort {
	a := newV2cAgent(t, community, append(ifTable(testRow{idx: 1, name: "ether1", descr: "ether1"}),
		systemGroup("1.3.6.1.4.1.14988.1", "RouterOS RB5009UG+S+")...))
	tgt := a.target(Credentials{})
	return netip.AddrPortFrom(tgt.Addr, tgt.Port)
}

// VendorGuides returns the guide IDs of the vendor table's rows, for the
// external test that checks them against the guides.
func VendorGuides() []string {
	var out []string
	for _, r := range vendors {
		if r.vendor.Guide != "" {
			out = append(out, r.vendor.Guide)
		}
	}
	return out
}
