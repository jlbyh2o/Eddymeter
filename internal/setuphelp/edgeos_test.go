package setuphelp

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jlbyh2o/Eddymeter/internal/snmp"
)

// TestEdgeOSSNMPScriptGolden covers the SNMP cases EdgeOS supports, which
// the shared cases in guides_test.go mostly reject.
func TestEdgeOSSNMPScriptGolden(t *testing.T) {
	tests := []struct {
		name string
		opts SNMPOptions
	}{
		{"edgeos-snmp-v2c-shell-characters", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V2c, Community: `r3ad-$ecret?;*`,
		}}},
		{"edgeos-snmp-v3-sha-aes", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V3, SecurityLevel: snmp.AuthPriv, Username: "monitor",
			AuthProtocol: snmp.AuthSHA, AuthKey: "auth-key-1", PrivProtocol: snmp.PrivAES, PrivKey: "priv-key-1",
		}}},
		{"edgeos-snmp-v3-placeholders", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V3, SecurityLevel: snmp.AuthPriv, AuthProtocol: snmp.AuthSHA, PrivProtocol: snmp.PrivAES,
		}}},
		{"edgeos-snmp-v3-md5-authnopriv", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V3, SecurityLevel: snmp.AuthNoPriv, Username: "monitor",
			AuthProtocol: snmp.AuthMD5, AuthKey: "auth-key-1",
		}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script, err := EdgeOSSNMPScript(tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			checkGolden(t, tt.name, sections("setup", script.Setup, "restrict", script.Restrict,
				"undo", script.Undo, "verify", script.Verify))
		})
	}
}

func TestEdgeOSSNMPScriptPlaceholders(t *testing.T) {
	script, err := EdgeOSSNMPScript(SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V3, SecurityLevel: snmp.AuthPriv, AuthProtocol: snmp.AuthSHA, AuthKey: "auth-key-1",
		PrivProtocol: snmp.PrivDES,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !script.Placeholders || !strings.Contains(script.Setup, PlaceholderPrivKey) ||
		strings.Contains(script.Setup, PlaceholderAuthKey) || !strings.Contains(script.Setup, "user 'eddymeter'") ||
		!strings.Contains(script.Setup, "privacy type des") {
		t.Errorf("Setup = %q, placeholders %v", script.Setup, script.Placeholders)
	}
	script, err = EdgeOSSNMPScript(SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V2c, Community: "x",
	}})
	if err != nil || script.Placeholders {
		t.Errorf("Placeholders = %v, %v; want false", script.Placeholders, err)
	}
}

func TestEdgeOSSNMPScriptRejectsBadInput(t *testing.T) {
	v3 := func(c snmp.Credentials) SNMPOptions {
		c.Version = snmp.V3
		return SNMPOptions{Addr: docAddr, Credentials: c}
	}
	tests := []struct {
		name string
		opts SNMPOptions
	}{
		{"public", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{Version: snmp.V2c, Community: "PUBLIC"}}},
		{"single quote", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{Version: snmp.V2c, Community: "it's"}}},
		{"space", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{Version: snmp.V2c, Community: "a b"}}},
		{"backslash", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{Version: snmp.V2c, Community: `a\b`}}},
		{"non-ASCII", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{Version: snmp.V2c, Community: "café"}}},
		{"too long", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V2c, Community: strings.Repeat("a", snmp.MaxSecretLength+1)}}},
		{"quote in a user name", v3(snmp.Credentials{SecurityLevel: snmp.AuthNoPriv, AuthProtocol: snmp.AuthSHA, Username: "a'b"})},
		{"short key", v3(snmp.Credentials{SecurityLevel: snmp.AuthNoPriv, AuthProtocol: snmp.AuthSHA, AuthKey: "short"})},
		{"no security level", v3(snmp.Credentials{})},
		{"noAuthNoPriv", v3(snmp.Credentials{SecurityLevel: snmp.NoAuthNoPriv})},
		{"SHA-256", v3(snmp.Credentials{SecurityLevel: snmp.AuthNoPriv, AuthProtocol: snmp.AuthSHA256})},
		{"AES-256", v3(snmp.Credentials{SecurityLevel: snmp.AuthPriv, AuthProtocol: snmp.AuthSHA, PrivProtocol: snmp.PrivAES256})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := EdgeOSSNMPScript(tt.opts)
			if _, ok := errors.AsType[*InputError](err); !ok {
				t.Fatalf("EdgeOSSNMPScript() error = %v, want an InputError", err)
			}
		})
	}
}

// TestEdgeOSScriptReplacesPort checks that the setup commands name the
// collector once, by address, whatever ports the collector listens on: EdgeOS
// keeps one port per collector address, so setting it again replaces it.
func TestEdgeOSScriptReplacesPort(t *testing.T) {
	script, err := EdgeOSScript(FlowOptions{
		Addr: netip.MustParseAddr("::ffff:192.0.2.10"), Port: 4739, ListenPorts: []uint16{2055, 4739, 6343},
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(script.Setup, "netflow server "); n != 1 ||
		!strings.Contains(script.Setup, "netflow server 192.0.2.10 port 4739\n") {
		t.Errorf("Setup = %q, want one server line for 192.0.2.10 port 4739", script.Setup)
	}
	for _, s := range []string{script.Setup, script.Undo} {
		if !strings.HasPrefix(s, "configure\n") || !strings.HasSuffix(s, "commit\nsave\nexit\n") {
			t.Errorf("commands don't enter configuration mode, commit, save, and exit:\n%s", s)
		}
	}
	if strings.Contains(script.Setup, "enable-egress") {
		t.Error("Setup turns on egress capture, which counts every forwarded packet twice")
	}
}

// TestEdgeOSDocsShowSNMPv3 checks that the page shows the SNMPv3 commands
// the helper writes with placeholders.
func TestEdgeOSDocsShowSNMPv3(t *testing.T) {
	script, err := EdgeOSSNMPScript(SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V3, SecurityLevel: snmp.AuthPriv, AuthProtocol: snmp.AuthSHA, PrivProtocol: snmp.PrivAES,
	}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", EdgeOS.Docs))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	for name, commands := range map[string]string{"setup": script.Setup, "undo": script.Undo} {
		if block := "```edgeos\n" + commands + "```"; !strings.Contains(doc, block) {
			t.Errorf("docs/%s has no code block with the SNMPv3 %s commands:\n%s", EdgeOS.Docs, name, block)
		}
	}
}
