package labels

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
)

func TestParseCIDR(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"10.0.20.0/24", "10.0.20.0/24"},
		{"  10.0.20.0/24 ", "10.0.20.0/24"},
		{"10.0.20.15/24", "10.0.20.0/24"}, // host bits zeroed
		{"10.0.20.15", "10.0.20.15/32"},   // single address
		{"0.0.0.0/0", "0.0.0.0/0"},
		{"2001:db8:20::/48", "2001:db8:20::/48"},
		{"2001:DB8:20:0:0::1/48", "2001:db8:20::/48"},
		{"2001:db8::1", "2001:db8::1/128"},
		{"::ffff:10.0.20.0/120", "10.0.20.0/24"}, // IPv4-mapped becomes IPv4
		{"::ffff:10.0.20.15", "10.0.20.15/32"},
		{"::ffff:0.0.0.0/96", "0.0.0.0/0"},
		{"::/0", "::/0"},
	}
	for _, tt := range tests {
		got, err := ParseCIDR(tt.in)
		if err != nil {
			t.Errorf("ParseCIDR(%q): %v", tt.in, err)
			continue
		}
		if got.String() != tt.want {
			t.Errorf("ParseCIDR(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

func TestParseCIDRRejects(t *testing.T) {
	for _, in := range []string{
		"", "Accounting", "10.0.20.0/33", "10.0.20.300/24", "10.0.20/24",
		"2001:db8::/129", "fe80::1%eth0", "fe80::%eth0/64", "::ffff:10.0.0.0/95", "10.0.0.0/-1",
	} {
		_, err := ParseCIDR(in)
		if _, ok := errors.AsType[*ValidationError](err); !ok {
			t.Errorf("ParseCIDR(%q) error = %v, want a ValidationError", in, err)
		}
	}
}

func TestParseCIDRsKeepsNil(t *testing.T) {
	got, err := ParseCIDRs(nil)
	if err != nil || got != nil {
		t.Errorf("ParseCIDRs(nil) = %v, %v; want nil, nil", got, err)
	}
	got, err = ParseCIDRs([]string{})
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("ParseCIDRs([]) = %#v, %v; want an empty slice", got, err)
	}
	if _, err := ParseCIDRs([]string{"10.0.0.0/8", "nope"}); err == nil {
		t.Error("ParseCIDRs accepted an invalid network")
	}
}

func TestCleanName(t *testing.T) {
	if got, err := cleanName("  Guest WiFi "); err != nil || got != "Guest WiFi" {
		t.Errorf("cleanName = %q, %v", got, err)
	}
	for _, bad := range []string{"", "   ", "a\nb", "tab\there", strings.Repeat("x", MaxNameLength+1), "\xff"} {
		if _, err := cleanName(bad); err == nil {
			t.Errorf("cleanName(%q) succeeded", bad)
		}
	}
	if _, err := cleanName(strings.Repeat("é", MaxNameLength)); err != nil {
		t.Errorf("cleanName counts bytes, not characters: %v", err)
	}
}

func TestCleanDescription(t *testing.T) {
	if got, err := cleanDescription(" line 1\nline 2 "); err != nil || got != "line 1\nline 2" {
		t.Errorf("cleanDescription = %q, %v", got, err)
	}
	for _, bad := range []string{"bell\a", strings.Repeat("x", MaxDescriptionLength+1)} {
		if _, err := cleanDescription(bad); err == nil {
			t.Errorf("cleanDescription(%q) succeeded", bad)
		}
	}
}

func TestCleanCIDRs(t *testing.T) {
	in := []netip.Prefix{
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("10.0.20.5/24"),
		netip.MustParsePrefix("10.0.20.0/24"),
		netip.MustParsePrefix("::ffff:192.168.0.0/112"),
	}
	got, err := cleanCIDRs(in)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"10.0.20.0/24", "192.168.0.0/16", "2001:db8::/32"}
	if len(got) != len(want) {
		t.Fatalf("cleanCIDRs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i].String() != want[i] {
			t.Errorf("cleanCIDRs[%d] = %s, want %s", i, got[i], want[i])
		}
	}

	if _, err := cleanCIDRs(nil); err == nil {
		t.Error("cleanCIDRs accepted a label without networks")
	}
	many := make([]netip.Prefix, MaxCIDRsPerLabel+1)
	for i := range many {
		many[i] = netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(i >> 8), byte(i), 0}), 24)
	}
	if _, err := cleanCIDRs(many); err == nil {
		t.Error("cleanCIDRs accepted too many networks")
	}
}
