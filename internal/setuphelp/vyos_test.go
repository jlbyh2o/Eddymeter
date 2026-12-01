package setuphelp

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jlbyh2o/Eddymeter/internal/snmp"
)

// The guide tests in guides_test.go cover the VyOS flow commands and the
// SNMP cases every guide shares, most of which VyOS rejects. These cover
// what VyOS accepts.

// vyosRealRandom is the random source the SNMPv3 engine ID comes from
// outside tests. Package variables are set before init runs.
var vyosRealRandom = vyosRandom

// docsEngineID is the SNMPv3 engine ID the tests' commands, and so the
// golden files and the docs page, show.
const docsEngineID = "000000000123456789abcdef"

// vyosTestRandom makes the SNMPv3 engine ID docsEngineID.
func vyosTestRandom(b []byte) { copy(b, []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}) }

func init() {
	// Make the SNMPv3 engine ID, and so the commands, the same on every run.
	vyosRandom = vyosTestRandom
}

func TestVyOSEngineID(t *testing.T) {
	// VyOS accepts 2 to 36 lowercase hex digits.
	form := regexp.MustCompile(`^00000000[0-9a-f]{16}$`)
	a, b := vyosEngineID(7), vyosEngineID(8)
	if !form.MatchString(a) || !form.MatchString(b) || a == b || vyosEngineID(7) != a {
		t.Errorf("vyosEngineID(7), (8) = %q, %q; want two different IDs of 8 zeros and 16 hex digits, "+
			"the same on every call", a, b)
	}
	v3 := func(deviceID int64) string {
		t.Helper()
		script, err := VyOSSNMPScript(SNMPOptions{Addr: docAddr, DeviceID: deviceID, Credentials: snmp.Credentials{
			Version: snmp.V3, SecurityLevel: snmp.AuthPriv, AuthProtocol: snmp.AuthSHA, PrivProtocol: snmp.PrivAES,
		}})
		if err != nil {
			t.Fatal(err)
		}
		return script.Setup
	}
	if setup := v3(7); !strings.Contains(setup, "v3 engineid '"+a+"'\n") {
		t.Errorf("Setup for device 7 = %q, want engine ID %s", setup, a)
	}

	// Without a device, the ID is random.
	if got := v3(0); !strings.Contains(got, "v3 engineid '"+docsEngineID+"'\n") {
		t.Errorf("Setup without a device, with the test source = %q, want engine ID %s", got, docsEngineID)
	}
	vyosRandom = vyosRealRandom
	t.Cleanup(func() { vyosRandom = vyosTestRandom })
	a, b = vyosEngineID(0), vyosEngineID(0)
	if !form.MatchString(a) || !form.MatchString(b) || a == b {
		t.Errorf("vyosEngineID(0) = %q, %q; want two different random IDs", a, b)
	}
}

func TestVyOSFlowScriptCapturesLANOnly(t *testing.T) {
	script, err := VyOSScript(FlowOptions{Addr: docAddr, Port: 2055})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"netflow interface eth1\n", "enable-egress\n", "netflow version 10\n",
		"netflow active-timeout 60\n"} {
		if !strings.Contains(script.Setup, want) {
			t.Errorf("Setup has no %q:\n%s", want, script.Setup)
		}
	}
	if strings.Contains(script.Setup, "eth0") || strings.Contains(script.Setup, "disable-imt") {
		t.Errorf("Setup captures on the WAN or uses a 1.4/1.5 command:\n%s", script.Setup)
	}
}

func TestVyOSSNMPScriptGolden(t *testing.T) {
	tests := []struct {
		name string
		opts SNMPOptions
	}{
		{"vyos-snmp-v2c-community", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V2c, Community: "r3ad-0nly!#*",
		}}},
		{"vyos-snmp-v3-sha-aes", SNMPOptions{Addr: netip.MustParseAddr("2001:db8::10"), Credentials: snmp.Credentials{
			Version: snmp.V3, SecurityLevel: snmp.AuthPriv, Username: "monitor",
			AuthProtocol: snmp.AuthSHA, AuthKey: `it's a "key" $HOME`, PrivProtocol: snmp.PrivAES, PrivKey: "priv-key-1",
		}}},
		{"vyos-snmp-v3-placeholder", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V3, SecurityLevel: snmp.AuthPriv, AuthProtocol: snmp.AuthMD5, PrivProtocol: snmp.PrivDES,
		}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script, err := VyOSSNMPScript(tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			checkGolden(t, tt.name, sections("setup", script.Setup, "restrict", script.Restrict,
				"undo", script.Undo, "verify", script.Verify))
		})
	}
}

func TestVyOSSNMPScriptPlaceholders(t *testing.T) {
	script, err := VyOSSNMPScript(SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V3, SecurityLevel: snmp.AuthPriv, AuthProtocol: snmp.AuthSHA, AuthKey: "auth-key-1",
		PrivProtocol: snmp.PrivAES,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !script.Placeholders || !strings.Contains(script.Setup, PlaceholderPrivKey) ||
		strings.Contains(script.Setup, PlaceholderAuthKey) || !strings.Contains(script.Setup, "v3 user 'eddymeter'") {
		t.Errorf("Setup = %q, placeholders %v", script.Setup, script.Placeholders)
	}
	script, err = VyOSSNMPScript(SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V2c, Community: "x",
	}})
	if err != nil || script.Placeholders {
		t.Errorf("Placeholders = %v, %v; want false", script.Placeholders, err)
	}
}

func TestVyOSRejectsBadInput(t *testing.T) {
	v3 := func(c snmp.Credentials) SNMPOptions {
		c.Version, c.SecurityLevel = snmp.V3, snmp.AuthPriv
		if c.AuthProtocol == "" {
			c.AuthProtocol = snmp.AuthSHA
		}
		if c.PrivProtocol == "" {
			c.PrivProtocol = snmp.PrivAES
		}
		return SNMPOptions{Addr: docAddr, Credentials: c}
	}
	tests := []struct {
		name string
		opts SNMPOptions
	}{
		{"community with a space", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{Version: snmp.V2c, Community: "a b"}}},
		{"community with a quote", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{Version: snmp.V2c, Community: "a'b"}}},
		{"long community", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V2c, Community: strings.Repeat("a", 101)}}},
		{"user with a hyphen", v3(snmp.Credentials{Username: "eddy-meter"})},
		{"user with a space", v3(snmp.Credentials{Username: "eddy meter"})},
		{"short key", v3(snmp.Credentials{AuthKey: "short"})},
		{"newline in a key", v3(snmp.Credentials{PrivKey: "abcdefgh\ncommit"})},
		{"SHA-256", v3(snmp.Credentials{AuthProtocol: snmp.AuthSHA256})},
		{"AES-256", v3(snmp.Credentials{PrivProtocol: snmp.PrivAES256})},
		{"authNoPriv", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V3, SecurityLevel: snmp.AuthNoPriv, AuthProtocol: snmp.AuthSHA}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := VyOSSNMPScript(tt.opts)
			if _, ok := errors.AsType[*InputError](err); !ok {
				t.Fatalf("VyOSSNMPScript() error = %v, want an InputError", err)
			}
		})
	}
	for _, port := range []uint16{161, 1024} {
		_, err := VyOSScript(FlowOptions{Addr: docAddr, Port: port})
		if _, ok := errors.AsType[*InputError](err); !ok {
			t.Errorf("VyOSScript(port %d) error = %v, want an InputError", port, err)
		}
	}
}

// TestVyOSDocsMatchSNMPv3Script checks that the SNMPv3 commands on the
// VyOS page are the ones the helper writes. TestGuideDocsMatchScripts
// covers the others.
func TestVyOSDocsMatchSNMPv3Script(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", VyOS.Docs))
	if err != nil {
		t.Fatal(err)
	}
	v3, err := VyOSSNMPScript(SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V3, SecurityLevel: snmp.AuthPriv, AuthProtocol: snmp.AuthSHA, PrivProtocol: snmp.PrivAES,
	}})
	if err != nil {
		t.Fatal(err)
	}
	for name, commands := range map[string]string{"v3 setup": v3.Setup, "v3 undo": v3.Undo} {
		block := "```" + VyOS.Language + "\n" + commands + "```"
		if !strings.Contains(string(doc), block) {
			t.Errorf("docs/%s has no code block with the %s commands:\n%s", VyOS.Docs, name, block)
		}
	}
}
