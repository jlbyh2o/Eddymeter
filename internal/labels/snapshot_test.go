package labels

import (
	"net/netip"
	"slices"
	"testing"
)

func prefixes(ss ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

func testSnapshot() *Snapshot {
	return newSnapshot(1, []Label{
		{ID: 1, Name: "Office", CIDRs: prefixes("10.0.0.0/8", "2001:db8::/32")},
		{ID: 2, Name: "Accounting", Internal: true, CIDRs: prefixes("10.0.20.0/24", "2001:db8:20::/48")},
		{ID: 3, Name: "printer", CIDRs: prefixes("10.0.20.9/32")},
		{ID: 4, Name: "Guest WiFi", CIDRs: prefixes("192.168.50.0/24")},
		{ID: 5, Name: "Everything", CIDRs: prefixes("0.0.0.0/0")},
	})
}

func TestMatch(t *testing.T) {
	s := testSnapshot()
	tests := []struct {
		addr     string
		wantID   uint32
		wantCIDR string
	}{
		{"10.0.20.15", 2, "10.0.20.0/24"}, // nested: most specific wins
		{"10.0.20.9", 3, "10.0.20.9/32"},  // host route beats /24
		{"10.0.21.1", 1, "10.0.0.0/8"},    // only the outer network
		{"192.168.50.200", 4, "192.168.50.0/24"},
		{"8.8.8.8", 5, "0.0.0.0/0"},              // default route
		{"::ffff:10.0.20.15", 2, "10.0.20.0/24"}, // IPv4-mapped, as stored in ClickHouse
		{"2001:db8:20::15", 2, "2001:db8:20::/48"},
		{"2001:db8:21::1", 1, "2001:db8::/32"},
		{"fe80::1%eth0", 0, ""}, // no IPv6 default; zone ignored
		{"2001:db9::1", 0, ""},  // IPv4 0.0.0.0/0 doesn't match IPv6
	}
	for _, tt := range tests {
		m, ok := s.Match(netip.MustParseAddr(tt.addr))
		if tt.wantID == 0 {
			if ok {
				t.Errorf("Match(%s) = %+v, want no match", tt.addr, m)
			}
			continue
		}
		if !ok || m.LabelID != tt.wantID || m.CIDR.String() != tt.wantCIDR {
			t.Errorf("Match(%s) = %+v, %v; want label %d via %s", tt.addr, m, ok, tt.wantID, tt.wantCIDR)
		}
	}
	if _, ok := s.Match(netip.Addr{}); ok {
		t.Error("Match(invalid address) matched")
	}
}

func TestMatchWithoutLabels(t *testing.T) {
	s := newSnapshot(0, nil)
	if _, ok := s.Match(netip.MustParseAddr("10.0.0.1")); ok {
		t.Error("empty snapshot matched")
	}
	if len(s.List()) != 0 || len(s.Entries()) != 0 {
		t.Error("empty snapshot has labels")
	}
}

func TestMatches(t *testing.T) {
	s := testSnapshot()
	got := s.Matches(netip.MustParseAddr("10.0.20.9"))
	var names []string
	for _, m := range got {
		names = append(names, m.Name+" "+m.CIDR.String())
	}
	want := []string{"printer 10.0.20.9/32", "Accounting 10.0.20.0/24", "Office 10.0.0.0/8", "Everything 0.0.0.0/0"}
	if !slices.Equal(names, want) {
		t.Errorf("Matches = %v, want %v", names, want)
	}
}

func TestLookups(t *testing.T) {
	s := testSnapshot()

	if got := s.List(); got[0].Name != "Accounting" || got[1].Name != "Everything" || got[4].Name != "printer" {
		t.Errorf("List is not sorted by name ignoring case: %v", got)
	}
	for _, name := range []string{"accounting", "ACCOUNTING", " Accounting "} {
		if l, ok := s.LookupByName(name); !ok || l.ID != 2 {
			t.Errorf("LookupByName(%q) = %v, %v", name, l, ok)
		}
	}
	if _, ok := s.LookupByName("Accountin"); ok {
		t.Error("LookupByName matched a partial name")
	}
	if l, ok := s.Get(4); !ok || l.Name != "Guest WiFi" {
		t.Errorf("Get(4) = %v, %v", l, ok)
	}
	if _, ok := s.Get(99); ok {
		t.Error("Get(99) found a label")
	}
	if got := s.CIDRs(2); !slices.Equal(got, prefixes("10.0.20.0/24", "2001:db8:20::/48")) {
		t.Errorf("CIDRs(2) = %v", got)
	}
	if s.CIDRs(99) != nil || s.Name(99) != "" {
		t.Error("unknown ID has networks or a name")
	}
	if id, ok := s.Owner(netip.MustParsePrefix("10.0.20.9/32")); !ok || id != 3 {
		t.Errorf("Owner = %d, %v", id, ok)
	}
}

func TestSnapshotReturnsCopies(t *testing.T) {
	s := testSnapshot()
	l, _ := s.Get(2)
	l.CIDRs[0] = netip.MustParsePrefix("1.1.1.0/24")
	s.CIDRs(2)[0] = netip.MustParsePrefix("1.1.1.0/24")
	s.List()[0].CIDRs[0] = netip.MustParsePrefix("1.1.1.0/24")
	if m, ok := s.Match(netip.MustParseAddr("10.0.20.1")); !ok || m.LabelID != 2 {
		t.Error("changing a returned label changed the snapshot")
	}
	if got := s.CIDRs(2)[0].String(); got != "10.0.20.0/24" {
		t.Errorf("CIDRs(2)[0] = %s after modifying a copy", got)
	}
}

func TestEntries(t *testing.T) {
	got := testSnapshot().Entries()
	want := []Entry{
		{netip.MustParsePrefix("0.0.0.0/0"), 5, false},
		{netip.MustParsePrefix("10.0.0.0/8"), 1, false},
		{netip.MustParsePrefix("10.0.20.0/24"), 2, true},
		{netip.MustParsePrefix("10.0.20.9/32"), 3, false},
		{netip.MustParsePrefix("192.168.50.0/24"), 4, false},
		{netip.MustParsePrefix("2001:db8::/32"), 1, false},
		{netip.MustParsePrefix("2001:db8:20::/48"), 2, true},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Entries = %v\nwant %v", got, want)
	}
}

func BenchmarkMatch(b *testing.B) {
	var ls []Label
	for i := range 1000 {
		ls = append(ls, Label{
			ID:    uint32(i + 1),
			Name:  string(rune('a'+i%26)) + string(rune('0'+i)),
			CIDRs: []netip.Prefix{netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(i >> 8), byte(i), 0}), 24)},
		})
	}
	ls = append(ls, Label{ID: 5000, Name: "all", CIDRs: prefixes("10.0.0.0/8")})
	s := newSnapshot(1, ls)
	addr := netip.MustParseAddr("10.3.200.7")
	b.ResetTimer()
	for b.Loop() {
		s.Match(addr)
	}
}
