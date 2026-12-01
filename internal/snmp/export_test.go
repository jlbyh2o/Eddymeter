package snmp

import (
	"net/netip"
	"testing"
)

// StartTestAgent starts a fake SNMP v2c agent with one interface, ether1,
// for the package's external tests.
func StartTestAgent(t *testing.T, community string) netip.AddrPort {
	a := newV2cAgent(t, community, ifTable(testRow{idx: 1, name: "ether1", descr: "ether1"}))
	tgt := a.target(Credentials{})
	return netip.AddrPortFrom(tgt.Addr, tgt.Port)
}
