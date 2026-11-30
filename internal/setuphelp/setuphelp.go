// Package setuphelp helps admins point flow exporters at Flowalyzer. It
// lists the server's addresses that an exporter can send to, and it writes
// ready-to-paste configuration for exporters that Flowalyzer has a helper
// for, such as MikroTik RouterOS.
package setuphelp

import (
	"cmp"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
)

// ServerAddress is an address of this server that exporters may send flows
// to.
type ServerAddress struct {
	Addr netip.Addr
	// Interface is the name of the network interface that has the address.
	Interface string
}

// InterfaceAddrs returns the addresses of the host's network interfaces,
// for ServerAddresses. It is a variable so tests can replace it.
var InterfaceAddrs = hostInterfaceAddrs

func hostInterfaceAddrs() ([]ServerAddress, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []ServerAddress
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			// The interface may have just gone away; skip it.
			continue
		}
		for _, a := range addrs {
			prefix, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			if addr, ok := netip.AddrFromSlice(prefix.IP); ok {
				out = append(out, ServerAddress{Addr: addr.Unmap(), Interface: iface.Name})
			}
		}
	}
	return out, nil
}

// ServerAddresses returns the server's addresses that an exporter could
// send flows to, best guesses first: IPv4 before IPv6, and addresses of
// container and virtual-machine bridges last. It leaves out loopback,
// link-local, and multicast addresses. If preferred is one of them, it
// comes first; pass the address the admin reached the web UI on, which is
// usually the one exporters can reach too.
func ServerAddresses(preferred netip.Addr) ([]ServerAddress, error) {
	all, err := InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	preferred = preferred.Unmap().WithZone("")
	out := make([]ServerAddress, 0, len(all))
	for _, a := range all {
		a.Addr = a.Addr.Unmap()
		if CheckAddress(a.Addr) != nil {
			continue
		}
		if slices.ContainsFunc(out, func(b ServerAddress) bool { return b.Addr == a.Addr }) {
			continue
		}
		out = append(out, a)
	}
	rank := func(a ServerAddress) int {
		r := 0
		if a.Addr != preferred {
			r += 4
		}
		if isVirtualInterface(a.Interface) {
			r += 2
		}
		if !a.Addr.Is4() {
			r++
		}
		return r
	}
	slices.SortStableFunc(out, func(a, b ServerAddress) int {
		return cmp.Compare(rank(a), rank(b))
	})
	return out, nil
}

// virtualPrefixes are name prefixes of interfaces that container engines,
// hypervisors, and VPNs create. Exporters rarely reach the server on them.
var virtualPrefixes = []string{
	"docker", "br-", "veth", "virbr", "vnet", "podman", "cni", "flannel",
	"cali", "vxlan", "lxcbr", "lxdbr", "tun", "tap", "wg", "tailscale", "zt",
}

func isVirtualInterface(name string) bool {
	for _, p := range virtualPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// CheckAddress reports whether an exporter can send flows to addr: it must
// be a unicast address that is not loopback, link-local, or unspecified,
// and IPv6 addresses must not have a zone.
func CheckAddress(addr netip.Addr) error {
	switch {
	case !addr.IsValid():
		return &InputError{Message: "enter an IP address"}
	case addr.Zone() != "":
		return &InputError{Message: "the address must not have an IPv6 zone"}
	case addr.IsUnspecified():
		return &InputError{Message: "the address must not be unspecified"}
	case addr.IsLoopback():
		return &InputError{Message: "a loopback address can't be reached from other devices"}
	case addr.IsLinkLocalUnicast():
		return &InputError{Message: "use an address that isn't link-local"}
	case addr.IsMulticast() || addr.IsLinkLocalMulticast() || addr.IsInterfaceLocalMulticast():
		return &InputError{Message: "the address must be a unicast address"}
	case addr.Is4() && addr == netip.AddrFrom4([4]byte{255, 255, 255, 255}):
		return &InputError{Message: "the address must be a unicast address"}
	}
	return nil
}

// ParseAddress parses an address an admin typed for exporters to send
// flows to, and checks it with CheckAddress.
func ParseAddress(s string) (netip.Addr, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return netip.Addr{}, &InputError{Message: "enter an IP address"}
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, &InputError{Message: fmt.Sprintf("%q is not an IP address", s)}
	}
	addr = addr.Unmap()
	if err := CheckAddress(addr); err != nil {
		return netip.Addr{}, err
	}
	return addr, nil
}

// InputError reports invalid input. Its message is meant for the user.
type InputError struct{ Message string }

func (e *InputError) Error() string { return e.Message }

// Listening reports whether a collector with the given listen addresses
// receives packets sent to addr and port. A listener on the unspecified IPv6
// address also receives IPv4, as Go's listeners are dual-stack.
func Listening(listeners []netip.AddrPort, addr netip.Addr, port uint16) bool {
	addr = addr.Unmap()
	for _, l := range listeners {
		if l.Port() != port {
			continue
		}
		la := l.Addr().Unmap()
		switch {
		case la == addr,
			la == netip.IPv6Unspecified(),
			la == netip.IPv4Unspecified() && addr.Is4():
			return true
		}
	}
	return false
}

// ListenPorts returns the distinct ports of the collector's listen
// addresses, in ascending order.
func ListenPorts(listeners []netip.AddrPort) []uint16 {
	ports := make([]uint16, 0, len(listeners))
	for _, l := range listeners {
		if !slices.Contains(ports, l.Port()) {
			ports = append(ports, l.Port())
		}
	}
	slices.Sort(ports)
	return ports
}

// DefaultPort is the port the helpers suggest when the collector listens on
// it: 2055, MikroTik's default Traffic Flow port.
const DefaultPort uint16 = 2055

// SuggestedPort returns DefaultPort if it is one of ports, and otherwise the
// first port. It returns 0 if ports is empty.
func SuggestedPort(ports []uint16) uint16 {
	if len(ports) == 0 {
		return 0
	}
	if slices.Contains(ports, DefaultPort) {
		return DefaultPort
	}
	return ports[0]
}
