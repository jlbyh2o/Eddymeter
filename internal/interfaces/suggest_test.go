package interfaces

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func TestNameWords(t *testing.T) {
	tests := map[string][]string{
		"ether1":         {"ether"},
		"pppoe-out1":     {"pppoe", "out"},
		"vlan20":         {"vlan"},
		"HomeLAN":        {"home", "lan"},
		"WAN_Fiber":      {"wan", "fiber"},
		"ISP uplink (2)": {"isp", "uplink"},
		"":               nil,
		"42":             nil,
	}
	for name, want := range tests {
		if got := nameWords(name); !slices.Equal(got, want) {
			t.Errorf("nameWords(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestSuggestFromName(t *testing.T) {
	tests := []struct {
		name string
		want Role
	}{
		{"WAN", RoleWAN},
		{"ether1-wan", RoleWAN},
		{"ISP uplink", RoleWAN},
		{"pppoe-out1", RoleWAN},
		{"lte1", RoleWAN},
		{"Internet", RoleWAN},
		{"vlan-wan", RoleWAN}, // "wan" beats "vlan"
		{"LAN", RoleLAN},
		{"bridge", RoleLAN},
		{"vlan20", RoleLAN},
		{"Guest Wi-Fi", RoleLAN},
		{"Office", RoleLAN},
		{"wlan1", RoleLAN}, // not "lan" + "w"
		{"wan-lan", RoleUnassigned},
		{"guest uplink", RoleUnassigned}, // keywords of both roles
		{"ether1", RoleUnassigned},
		{"swan", RoleUnassigned}, // whole words only
		{"", RoleUnassigned},
	}
	for _, tt := range tests {
		got := Suggest(Interface{Name: tt.name})
		if got.Role != tt.want {
			t.Errorf("Suggest(name %q) = %+v, want role %q", tt.name, got, tt.want)
		}
	}

	got := Suggest(Interface{Name: "ISP uplink"})
	if got.Reason != `the name "ISP uplink" contains "isp"` {
		t.Errorf("reason = %q", got.Reason)
	}
}

func TestSuggestUsesSNMPNamesAfterTheManualName(t *testing.T) {
	in := Interface{SNMPName: "ether1", SNMPDescription: "to ISP"}
	if got := Suggest(in); got.Role != RoleWAN || got.Reason != `the description "to ISP" contains "isp"` {
		t.Errorf("SNMP description: %+v", got)
	}
	in.Name = "Office"
	if got := Suggest(in); got.Role != RoleLAN {
		t.Errorf("manual name: %+v, want LAN", got)
	}
}

// The ifAlias is an admin's own words on the device, so it beats the
// ifName, which only names the port type.
func TestSuggestPrefersSNMPDescriptionToSNMPName(t *testing.T) {
	in := Interface{SNMPName: "vlan20", SNMPDescription: "Backup WAN"}
	if got := Suggest(in); got.Role != RoleWAN || got.Reason != `the description "Backup WAN" contains "wan"` {
		t.Errorf("Suggest = %+v, want WAN from the description", got)
	}
	in.SNMPDescription = "printer"
	if got := Suggest(in); got.Role != RoleLAN || got.Reason != `the name "vlan20" contains "vlan"` {
		t.Errorf("Suggest = %+v, want LAN from the SNMP name", got)
	}
}

func TestDisplayNameSkipsUnusableSNMPNames(t *testing.T) {
	tests := []struct {
		in   Interface
		want string
	}{
		{Interface{Name: "Uplink", SNMPName: "ether1"}, "Uplink"},
		{Interface{SNMPName: "ether1"}, "ether1"},
		{Interface{SNMPName: "  ether1 "}, "ether1"},
		{Interface{SNMPName: "17"}, ""},
		{Interface{SNMPName: "Router"}, ""},
		{Interface{}, ""},
	}
	for _, tt := range tests {
		if got := tt.in.DisplayName(); got != tt.want {
			t.Errorf("DisplayName(%+v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestSuggestFromTraffic(t *testing.T) {
	tests := []struct {
		name   string
		stats  Stats
		want   Role
		reason string
	}{
		{
			name:   "mostly public",
			stats:  Stats{PublicBytes: 92, PrivateBytes: 8, ClassifiedFlows: 100},
			want:   RoleWAN,
			reason: "92% of IPv4 traffic on this interface is to or from public addresses",
		},
		{
			name:   "mostly private",
			stats:  Stats{PublicBytes: 5, PrivateBytes: 95, ClassifiedFlows: 100},
			want:   RoleLAN,
			reason: "95% of IPv4 traffic on this interface is to or from private addresses",
		},
		{
			name:   "exactly the threshold",
			stats:  Stats{PublicBytes: 80, PrivateBytes: 20, ClassifiedFlows: 100},
			want:   RoleWAN,
			reason: "80% of IPv4 traffic on this interface is to or from public addresses",
		},
		{
			name:   "nearly all public is not shown as 100%",
			stats:  Stats{PublicBytes: 9999, PrivateBytes: 1, ClassifiedFlows: 100},
			want:   RoleWAN,
			reason: "99% of IPv4 traffic on this interface is to or from public addresses",
		},
		{name: "mixed", stats: Stats{PublicBytes: 60, PrivateBytes: 40, ClassifiedFlows: 100}},
		{name: "too few flows", stats: Stats{PublicBytes: 100, ClassifiedFlows: MinClassifiedFlows - 1}},
		{name: "no IPv4", stats: Stats{Flows: 500, Bytes: 1e6}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Suggest(Interface{Stats: tt.stats})
			if got.Role != tt.want || got.Reason != tt.reason {
				t.Errorf("Suggest = %+v, want %q %q", got, tt.want, tt.reason)
			}
		})
	}
}

func TestTrafficSuggestionIsSticky(t *testing.T) {
	stats := Stats{PublicBytes: 70, PrivateBytes: 30, ClassifiedFlows: 100}
	// 70% is not enough for a new suggestion…
	if got := Suggest(Interface{Stats: stats}); got.Role != RoleUnassigned {
		t.Errorf("new suggestion at 70%%: %+v", got)
	}
	// …but keeps one already made, with an updated reason.
	in := Interface{Stats: stats, Suggestion: Suggestion{Role: RoleWAN, Reason: "old"}}
	got := Suggest(in)
	if got.Role != RoleWAN || got.Reason != "70% of IPv4 traffic on this interface is to or from public addresses" {
		t.Errorf("kept suggestion at 70%%: %+v", got)
	}
	// Below KeepShare it goes.
	in.Stats = Stats{PublicBytes: 59, PrivateBytes: 41, ClassifiedFlows: 100}
	if got := Suggest(in); got.Role != RoleUnassigned {
		t.Errorf("kept suggestion at 59%%: %+v", got)
	}
	// A LAN suggestion doesn't lower the bar for WAN.
	in = Interface{Stats: stats, Suggestion: Suggestion{Role: RoleLAN}}
	if got := Suggest(in); got.Role != RoleUnassigned {
		t.Errorf("LAN suggestion at 70%% public: %+v", got)
	}
}

func TestNameBeatsTraffic(t *testing.T) {
	in := Interface{Name: "guest", Stats: Stats{PublicBytes: 100, ClassifiedFlows: 100}}
	if got := Suggest(in); got.Role != RoleLAN {
		t.Errorf("Suggest = %+v, want LAN from the name", got)
	}
}

func TestClassify(t *testing.T) {
	tests := map[string]addrClass{
		"10.1.2.3":         classPrivate,
		"172.16.0.1":       classPrivate,
		"192.168.88.10":    classPrivate,
		"100.64.0.1":       classPrivate, // shared address space (CGNAT)
		"100.127.255.254":  classPrivate,
		"169.254.1.1":      classPrivate,
		"127.0.0.1":        classPrivate,
		"::ffff:10.0.0.1":  classPrivate,
		"1.1.1.1":          classPublic,
		"100.128.0.1":      classPublic,
		"198.51.100.7":     classPublic,
		"::ffff:8.8.8.8":   classPublic,
		"224.0.0.251":      classOther, // multicast
		"255.255.255.255":  classOther,
		"0.0.0.0":          classOther,
		"2001:db8::1":      classOther, // IPv6 is not used
		"fd00::1":          classOther,
		"fe80::1":          classOther,
		"2606:4700::1111":  classOther,
		"::ffff:224.0.0.1": classOther,
	}
	for s, want := range tests {
		if got := classify(netip.MustParseAddr(s)); got != want {
			t.Errorf("classify(%s) = %d, want %d", s, got, want)
		}
	}
	if got := classify(netip.Addr{}); got != classOther {
		t.Errorf("classify(invalid) = %d", got)
	}
}

func TestNormalizeName(t *testing.T) {
	valid := map[string]string{
		"  ISP uplink ": "ISP uplink",
		"":              "",
		"   ":           "",
		"ether1":        "ether1",
		"Main/ether1":   "Main/ether1",
		"routers":       "routers",
	}
	for in, want := range valid {
		if got, err := NormalizeName(in); err != nil || got != want {
			t.Errorf("NormalizeName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"Router", "42", "a\nb", strings.Repeat("a", MaxNameLength+1), "\xff"} {
		if _, err := NormalizeName(in); err == nil {
			t.Errorf("NormalizeName(%q) succeeded", in)
		}
	}
}
