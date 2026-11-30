package setuphelp

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// MikroTik Traffic Flow settings the helper uses. They were checked against
// RouterOS 7; see docs/exporters/mikrotik-routeros.md.
const (
	// MikroTikActiveTimeout replaces RouterOS's default of 30 minutes, which
	// holds back reports of long connections and makes charts late and
	// spiky.
	MikroTikActiveTimeout = "1m"
	// MikroTikInactiveTimeout is RouterOS's default, set explicitly so the
	// configuration is the same on every router.
	MikroTikInactiveTimeout = "15s"
	// MikroTikVersion is the export format: IPFIX, which carries post-NAT
	// addresses and both interfaces of each flow.
	MikroTikVersion = "ipfix"
)

// MikroTikOptions configures MikroTikScript.
type MikroTikOptions struct {
	// Addr is this server's address, as the router reaches it.
	Addr netip.Addr
	// Port is the UDP port the router sends to.
	Port uint16
	// ListenPorts are all the ports the collector listens on. Targets that
	// point at Addr on any of them are replaced, so the router never sends
	// Flowalyzer the same flows twice. Port is always included.
	ListenPorts []uint16
}

// Script is a set of RouterOS commands to paste into a terminal.
type Script struct {
	// Setup turns on Traffic Flow and sends it to this server. Pasting it
	// again doesn't add a second target.
	Setup string
	// Undo stops sending flows to this server, and turns Traffic Flow off
	// if no other targets remain.
	Undo string
	// Verify prints the Traffic Flow settings and targets.
	Verify string
}

// MikroTikScript returns RouterOS v7 commands that send Traffic Flow (IPFIX)
// to this server.
//
// Setup first removes the targets that already point at the server's
// address on one of the collector's ports, and then adds one. That keeps
// pasting it twice, or switching ports, from making the router send each
// flow twice, without touching targets for other collectors. Traffic Flow
// watches all interfaces: RouterOS reports each direction of a connection
// once, with its input and output interfaces, so this doesn't duplicate
// traffic.
func MikroTikScript(opts MikroTikOptions) (Script, error) {
	if err := CheckAddress(opts.Addr); err != nil {
		return Script{}, err
	}
	if opts.Port == 0 {
		return Script{}, &InputError{Message: "enter a port from 1 to 65535"}
	}
	addr := opts.Addr.String()
	ports := []uint16{opts.Port}
	for _, p := range opts.ListenPorts {
		if p != 0 && !slices.Contains(ports, p) {
			ports = append(ports, p)
		}
	}
	slices.Sort(ports)

	var remove strings.Builder
	for _, p := range ports {
		fmt.Fprintf(&remove, "/ip traffic-flow target remove [find dst-address=%s port=%d]\n", addr, p)
	}

	var setup strings.Builder
	fmt.Fprintf(&setup, "/ip traffic-flow set enabled=yes interfaces=all active-flow-timeout=%s inactive-flow-timeout=%s\n",
		MikroTikActiveTimeout, MikroTikInactiveTimeout)
	setup.WriteString(remove.String())
	fmt.Fprintf(&setup, "/ip traffic-flow target add dst-address=%s port=%d version=%s\n",
		addr, opts.Port, MikroTikVersion)

	undo := remove.String() +
		":if ([:len [/ip traffic-flow target find]] = 0) do={/ip traffic-flow set enabled=no}\n"

	return Script{
		Setup:  setup.String(),
		Undo:   undo,
		Verify: "/ip traffic-flow print\n/ip traffic-flow target print\n",
	}, nil
}
