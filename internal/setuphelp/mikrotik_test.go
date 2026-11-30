package setuphelp

import (
	"errors"
	"flag"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

func TestMikroTikScriptGolden(t *testing.T) {
	tests := []struct {
		name string
		opts MikroTikOptions
	}{
		{"mikrotik-ipv4", MikroTikOptions{
			Addr: netip.MustParseAddr("192.0.2.10"), Port: 2055, ListenPorts: []uint16{2055, 4739},
		}},
		{"mikrotik-ipv4-port-4739", MikroTikOptions{
			Addr: netip.MustParseAddr("198.51.100.20"), Port: 4739, ListenPorts: []uint16{4739, 2055},
		}},
		{"mikrotik-ipv6", MikroTikOptions{Addr: netip.MustParseAddr("2001:db8::10"), Port: 2055}},
		{"mikrotik-unlisted-port", MikroTikOptions{
			Addr: netip.MustParseAddr("192.0.2.10"), Port: 9995, ListenPorts: []uint16{2055},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script, err := MikroTikScript(tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			got := "# setup\n" + script.Setup + "# undo\n" + script.Undo + "# verify\n" + script.Verify
			path := filepath.Join("testdata", tt.name+".golden")
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run go test -update to create it)", err)
			}
			if got != string(want) {
				t.Errorf("script differs from %s (run go test -update after checking the change)\ngot:\n%s\nwant:\n%s",
					path, got, want)
			}
		})
	}
}

func TestMikroTikScriptRejectsBadInput(t *testing.T) {
	tests := []struct {
		name string
		opts MikroTikOptions
	}{
		{"no address", MikroTikOptions{Port: 2055}},
		{"loopback", MikroTikOptions{Addr: netip.MustParseAddr("127.0.0.1"), Port: 2055}},
		{"unspecified", MikroTikOptions{Addr: netip.MustParseAddr("0.0.0.0"), Port: 2055}},
		{"link-local", MikroTikOptions{Addr: netip.MustParseAddr("fe80::1"), Port: 2055}},
		{"zone", MikroTikOptions{Addr: netip.MustParseAddr("fe80::1%eth0"), Port: 2055}},
		{"multicast", MikroTikOptions{Addr: netip.MustParseAddr("239.1.1.1"), Port: 2055}},
		{"broadcast", MikroTikOptions{Addr: netip.MustParseAddr("255.255.255.255"), Port: 2055}},
		{"port zero", MikroTikOptions{Addr: netip.MustParseAddr("192.0.2.10")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := MikroTikScript(tt.opts)
			if _, ok := errors.AsType[*InputError](err); !ok {
				t.Fatalf("MikroTikScript() error = %v, want an InputError", err)
			}
		})
	}
}

// TestMikroTikDocsMatchScript checks that the commands in the public
// MikroTik guide are the ones the helper produces.
func TestMikroTikDocsMatchScript(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "exporters", "mikrotik-routeros.md"))
	if err != nil {
		t.Fatal(err)
	}
	script, err := MikroTikScript(MikroTikOptions{
		Addr: netip.MustParseAddr("192.0.2.2"), Port: 2055, ListenPorts: []uint16{2055, 4739, 6343},
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, commands := range map[string]string{"setup": script.Setup, "undo": script.Undo, "verify": script.Verify} {
		block := "```routeros\n" + commands + "```" //nolint:misspell // the code block language
		if !strings.Contains(string(doc), block) {
			t.Errorf("docs/exporters/mikrotik-routeros.md has no code block with the %s commands:\n%s", name, block)
		}
	}
}
