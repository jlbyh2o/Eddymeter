package setuphelp

import (
	"errors"
	"net/netip"
	"slices"
	"testing"
)

func fakeInterfaces(t *testing.T, addrs []ServerAddress) {
	t.Helper()
	orig := InterfaceAddrs
	InterfaceAddrs = func() ([]ServerAddress, error) { return addrs, nil }
	t.Cleanup(func() { InterfaceAddrs = orig })
}

func sa(addr, iface string) ServerAddress {
	return ServerAddress{Addr: netip.MustParseAddr(addr), Interface: iface}
}

func TestServerAddresses(t *testing.T) {
	fakeInterfaces(t, []ServerAddress{
		sa("172.17.0.1", "docker0"),
		sa("2001:db8::10", "eth0"),
		sa("fe80::1", "eth0"),
		sa("192.0.2.10", "eth0"),
		sa("::ffff:192.0.2.10", "eth0"),
		sa("198.51.100.20", "eth1"),
		sa("127.0.0.1", "lo"),
		sa("fd00::5", "wg0"),
	})

	tests := []struct {
		name      string
		preferred netip.Addr
		want      []string
	}{
		{
			name: "no preference",
			want: []string{"192.0.2.10", "198.51.100.20", "2001:db8::10", "172.17.0.1", "fd00::5"},
		},
		{
			name:      "preferred address first",
			preferred: netip.MustParseAddr("198.51.100.20"),
			want:      []string{"198.51.100.20", "192.0.2.10", "2001:db8::10", "172.17.0.1", "fd00::5"},
		},
		{
			name:      "IPv4-mapped preference",
			preferred: netip.MustParseAddr("::ffff:172.17.0.1"),
			want:      []string{"172.17.0.1", "192.0.2.10", "198.51.100.20", "2001:db8::10", "fd00::5"},
		},
		{
			name:      "preference not on this host",
			preferred: netip.MustParseAddr("203.0.113.5"),
			want:      []string{"192.0.2.10", "198.51.100.20", "2001:db8::10", "172.17.0.1", "fd00::5"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ServerAddresses(tt.preferred)
			if err != nil {
				t.Fatal(err)
			}
			var addrs []string
			for _, a := range got {
				addrs = append(addrs, a.Addr.String())
			}
			if !slices.Equal(addrs, tt.want) {
				t.Errorf("ServerAddresses() = %v, want %v", addrs, tt.want)
			}
		})
	}
}

func TestHostInterfaceAddrs(t *testing.T) {
	// The real host's addresses vary; just check that none is loopback.
	addrs, err := hostInterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		if a.Addr.IsLoopback() {
			t.Errorf("hostInterfaceAddrs() includes loopback address %v on %s", a.Addr, a.Interface)
		}
	}
}

func TestParseAddress(t *testing.T) {
	for _, s := range []string{" 192.0.2.10 ", "2001:db8::1", "::ffff:192.0.2.10"} {
		addr, err := ParseAddress(s)
		if err != nil {
			t.Errorf("ParseAddress(%q) error = %v", s, err)
		}
		if addr.Is4In6() {
			t.Errorf("ParseAddress(%q) = %v, want it unmapped", s, addr)
		}
	}
	for _, s := range []string{"", "router.example", "192.0.2.10:2055", "127.0.0.1", "::", "fe80::1%eth0"} {
		if _, err := ParseAddress(s); !isInputError(err) {
			t.Errorf("ParseAddress(%q) error = %v, want an InputError", s, err)
		}
	}
}

func isInputError(err error) bool {
	_, ok := errors.AsType[*InputError](err)
	return ok
}

func TestPorts(t *testing.T) {
	listeners := []netip.AddrPort{
		netip.MustParseAddrPort("[::]:4739"),
		netip.MustParseAddrPort("[::]:2055"),
		netip.MustParseAddrPort("0.0.0.0:2055"),
	}
	ports := ListenPorts(listeners)
	if !slices.Equal(ports, []uint16{2055, 4739}) {
		t.Errorf("ListenPorts() = %v", ports)
	}
	if got := SuggestedPort(ports); got != 2055 {
		t.Errorf("SuggestedPort(%v) = %d, want 2055", ports, got)
	}
	if got := SuggestedPort([]uint16{9995, 4739}); got != 9995 {
		t.Errorf("SuggestedPort() = %d, want 9995", got)
	}
	if got := SuggestedPort(nil); got != 0 {
		t.Errorf("SuggestedPort(nil) = %d, want 0", got)
	}
}

func TestListening(t *testing.T) {
	v4, v6 := netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("2001:db8::10")
	tests := []struct {
		listener string
		addr     netip.Addr
		port     uint16
		want     bool
	}{
		{"[::]:2055", v4, 2055, true},
		{"[::]:2055", v6, 2055, true},
		{"[::]:2055", v4, 4739, false},
		{"0.0.0.0:2055", v4, 2055, true},
		{"0.0.0.0:2055", v6, 2055, false},
		{"192.0.2.10:2055", v4, 2055, true},
		{"[::ffff:192.0.2.10]:2055", v4, 2055, true},
		{"192.0.2.11:2055", v4, 2055, false},
		{"127.0.0.1:2055", v4, 2055, false},
	}
	for _, tt := range tests {
		listeners := []netip.AddrPort{netip.MustParseAddrPort(tt.listener)}
		if got := Listening(listeners, tt.addr, tt.port); got != tt.want {
			t.Errorf("Listening(%s, %v, %d) = %v, want %v", tt.listener, tt.addr, tt.port, got, tt.want)
		}
	}
}
