package setuphelp

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/snmp"
)

var docAddr = netip.MustParseAddr("192.0.2.2")

func TestMikroTikSNMPScriptGolden(t *testing.T) {
	tests := []struct {
		name string
		opts MikroTikSNMPOptions
	}{
		{"mikrotik-snmp-v2c", MikroTikSNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V2c, Community: `r3ad "only" $ecret?`,
		}}},
		{"mikrotik-snmp-v2c-placeholder-ipv6", MikroTikSNMPOptions{Addr: netip.MustParseAddr("2001:db8::10"),
			Credentials: snmp.Credentials{Version: snmp.V2c}}},
		{"mikrotik-snmp-v3-authpriv", MikroTikSNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V3, SecurityLevel: snmp.AuthPriv, Username: "monitor",
			AuthProtocol: snmp.AuthSHA256, AuthKey: "auth-key-1", PrivProtocol: snmp.PrivAES, PrivKey: "priv-key-1",
		}}},
		{"mikrotik-snmp-v3-authnopriv", MikroTikSNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V3, SecurityLevel: snmp.AuthNoPriv, AuthProtocol: snmp.AuthSHA512,
		}}},
		{"mikrotik-snmp-v3-noauth", MikroTikSNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V3, SecurityLevel: snmp.NoAuthNoPriv, Username: "monitor",
		}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script, err := MikroTikSNMPScript(tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			got := "# setup\n" + script.Setup + "# restrict\n" + script.Restrict +
				"# undo\n" + script.Undo + "# verify\n" + script.Verify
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

func TestMikroTikSNMPScriptPlaceholders(t *testing.T) {
	script, err := MikroTikSNMPScript(MikroTikSNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V3, SecurityLevel: snmp.AuthPriv, AuthProtocol: snmp.AuthSHA, AuthKey: "auth-key-1",
		PrivProtocol: snmp.PrivDES,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !script.Placeholders || !strings.Contains(script.Setup, PlaceholderPrivKey) ||
		strings.Contains(script.Setup, PlaceholderAuthKey) || !strings.Contains(script.Setup, "name=\"flowalyzer\"") {
		t.Errorf("Setup = %q, placeholders %v", script.Setup, script.Placeholders)
	}
	script, err = MikroTikSNMPScript(MikroTikSNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V2c, Community: "x",
	}})
	if err != nil || script.Placeholders {
		t.Errorf("Placeholders = %v, %v; want false", script.Placeholders, err)
	}
}

func TestMikroTikSNMPScriptRejectsBadInput(t *testing.T) {
	v2c := snmp.Credentials{Version: snmp.V2c, Community: "x"}
	tests := []struct {
		name string
		opts MikroTikSNMPOptions
	}{
		{"no address", MikroTikSNMPOptions{Credentials: v2c}},
		{"loopback", MikroTikSNMPOptions{Addr: netip.MustParseAddr("127.0.0.1"), Credentials: v2c}},
		{"no version", MikroTikSNMPOptions{Addr: docAddr}},
		{"public", MikroTikSNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{Version: snmp.V2c, Community: "Public"}}},
		{"control character", MikroTikSNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{Version: snmp.V2c, Community: "a\nb"}}},
		{"newline in a key", MikroTikSNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V3, SecurityLevel: snmp.AuthNoPriv, AuthProtocol: snmp.AuthSHA256, AuthKey: "abcdefgh\n/system reboot"}}},
		{"short key", MikroTikSNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V3, SecurityLevel: snmp.AuthNoPriv, AuthProtocol: snmp.AuthSHA256, AuthKey: "short"}}},
		{"no security level", MikroTikSNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{Version: snmp.V3}}},
		{"SHA-224", MikroTikSNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V3, SecurityLevel: snmp.AuthNoPriv, AuthProtocol: snmp.AuthSHA224}}},
		{"AES-256", MikroTikSNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V3, SecurityLevel: snmp.AuthPriv, AuthProtocol: snmp.AuthSHA256, PrivProtocol: snmp.PrivAES256}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := MikroTikSNMPScript(tt.opts)
			if _, ok := errors.AsType[*InputError](err); !ok {
				t.Fatalf("MikroTikSNMPScript() error = %v, want an InputError", err)
			}
		})
	}
}

// TestMikroTikSNMPDocsMatchScript checks that the SNMP commands in the
// public MikroTik guide are the ones the helper produces.
func TestMikroTikSNMPDocsMatchScript(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "exporters", "mikrotik-routeros.md"))
	if err != nil {
		t.Fatal(err)
	}
	v2c, err := MikroTikSNMPScript(MikroTikSNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{Version: snmp.V2c}})
	if err != nil {
		t.Fatal(err)
	}
	v3, err := MikroTikSNMPScript(MikroTikSNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V3, SecurityLevel: snmp.AuthPriv, AuthProtocol: snmp.AuthSHA256, PrivProtocol: snmp.PrivAES,
	}})
	if err != nil {
		t.Fatal(err)
	}
	blocks := map[string]string{
		"v2c setup": v2c.Setup, "v3 setup": v3.Setup, "restrict": v2c.Restrict,
		"undo": v2c.Undo, "verify": v2c.Verify, "v3 undo": v3.Undo,
	}
	for name, commands := range blocks {
		block := "```routeros\n" + commands + "```" //nolint:misspell // the code block language
		if !strings.Contains(string(doc), block) {
			t.Errorf("docs/exporters/mikrotik-routeros.md has no code block with the %s commands:\n%s", name, block)
		}
	}
}
