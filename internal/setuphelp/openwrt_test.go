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

// uciTargets returns the UCI paths that the uci set and uci delete
// commands in script change, without their options.
func uciTargets(script string) []string {
	cmd := regexp.MustCompile(`(?m)^uci(?: -q)? (?:set|delete) ([a-z0-9_]+\.[a-z0-9_]+)`)
	var out []string
	for _, m := range cmd.FindAllStringSubmatch(script, -1) {
		out = append(out, m[1])
	}
	return out
}

func TestOpenWrtScriptChangesOnlyItsOwnInstance(t *testing.T) {
	script, err := OpenWrtScript(docsFlowOptions)
	if err != nil {
		t.Fatal(err)
	}
	for name, commands := range map[string]string{"setup": script.Setup, "undo": script.Undo} {
		targets := uciTargets(commands)
		if len(targets) == 0 {
			t.Fatalf("%s has no uci commands:\n%s", name, commands)
		}
		for _, target := range targets {
			if target != "softflowd.eddymeter" {
				t.Errorf("%s changes %s, want only softflowd.eddymeter", name, target)
			}
		}
	}
	// Setup deletes the section before writing it, so pasting it twice
	// leaves one instance with one target.
	del := strings.Index(script.Setup, "uci -q delete softflowd.eddymeter\n")
	add := strings.Index(script.Setup, "uci set softflowd.eddymeter=softflowd\n")
	if del < 0 || add < del {
		t.Errorf("setup must delete softflowd.eddymeter before writing it:\n%s", script.Setup)
	}
	if strings.Count(script.Setup, "host_port=") != 1 {
		t.Errorf("setup must set exactly one target:\n%s", script.Setup)
	}
}

func TestOpenWrtScriptTarget(t *testing.T) {
	tests := []struct {
		addr string
		want string
	}{
		{"192.0.2.10", "host_port='192.0.2.10:9995'"},
		{"::ffff:192.0.2.10", "host_port='192.0.2.10:9995'"},
		{"2001:db8::10", "host_port='[2001:db8::10]:9995'"},
	}
	for _, tt := range tests {
		script, err := OpenWrtScript(FlowOptions{Addr: netip.MustParseAddr(tt.addr), Port: 9995})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(script.Setup, tt.want) {
			t.Errorf("%s: setup has no %s:\n%s", tt.addr, tt.want, script.Setup)
		}
	}
}

func TestOpenWrtSNMPScriptChangesOnlyItsOwnSections(t *testing.T) {
	for _, creds := range []snmp.Credentials{
		{Version: snmp.V2c, Community: "monitoring"},
		{Version: snmp.V3, SecurityLevel: snmp.AuthPriv, AuthProtocol: snmp.AuthSHA256, PrivProtocol: snmp.PrivAES},
	} {
		script, err := OpenWrtSNMPScript(SNMPOptions{Addr: docAddr, Credentials: creds})
		if err != nil {
			t.Fatal(err)
		}
		for _, target := range uciTargets(script.Setup + script.Undo) {
			if !strings.HasPrefix(target, "snmpd.eddymeter") && target != "snmpd.general" {
				t.Errorf("%s: setup or undo changes %s", creds.Version, target)
			}
		}
		for _, target := range uciTargets(script.Restrict) {
			if target != "snmpd.public" && target != "snmpd.public6" {
				t.Errorf("%s: restrict changes %s", creds.Version, target)
			}
		}
		// Setup first deletes every section that undo deletes, so switching
		// versions leaves nothing behind.
		if !strings.Contains(script.Setup, strings.TrimSuffix(script.Undo, "uci commit snmpd\n/etc/init.d/snmpd restart\n")) {
			t.Errorf("%s: setup doesn't delete what undo deletes:\n%s", creds.Version, script.Setup)
		}
	}
}

func TestOpenWrtSNMPScriptPackages(t *testing.T) {
	v2c, err := OpenWrtSNMPScript(SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{Version: snmp.V2c}})
	if err != nil {
		t.Fatal(err)
	}
	// SNMPv2c works with whichever snmpd is installed.
	if !strings.Contains(v2c.Setup, "[ -x /usr/sbin/snmpd ] || { $pkg update && $pkg $add snmpd-nossl; }") {
		t.Errorf("v2c setup = %q", v2c.Setup)
	}
	// SNMPv3 needs the OpenSSL build.
	v3, err := OpenWrtSNMPScript(SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V3, SecurityLevel: snmp.NoAuthNoPriv,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v3.Setup, "\n$pkg update && $pkg $add snmpd-ssl\n") {
		t.Errorf("v3 setup = %q", v3.Setup)
	}
}

func TestOpenWrtSNMPScriptQuotesKeys(t *testing.T) {
	script, err := OpenWrtSNMPScript(SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V3, SecurityLevel: snmp.AuthPriv, Username: "monitor",
		AuthProtocol: snmp.AuthSHA, AuthKey: "it's $(reboot)", PrivProtocol: snmp.PrivDES, PrivKey: "p r i v k e y",
	}})
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "openwrt-snmp-v3-sha-des-quoted", sections("setup", script.Setup))
	if script.Placeholders {
		t.Error("Placeholders = true, want false")
	}
}

func TestOpenWrtSNMPScriptPlaceholders(t *testing.T) {
	script, err := OpenWrtSNMPScript(SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V3, SecurityLevel: snmp.AuthPriv, AuthProtocol: snmp.AuthSHA256, AuthKey: "auth-key-1",
		PrivProtocol: snmp.PrivAES,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !script.Placeholders || !strings.Contains(script.Setup, PlaceholderPrivKey) ||
		strings.Contains(script.Setup, PlaceholderAuthKey) || !strings.Contains(script.Setup, "username='eddymeter'") {
		t.Errorf("Setup = %q, placeholders %v", script.Setup, script.Placeholders)
	}
	script, err = OpenWrtSNMPScript(SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V2c, Community: "x",
	}})
	if err != nil || script.Placeholders {
		t.Errorf("Placeholders = %v, %v; want false", script.Placeholders, err)
	}
}

func TestOpenWrtSNMPScriptRejectsBadInput(t *testing.T) {
	v3 := func(c snmp.Credentials) SNMPOptions {
		c.Version = snmp.V3
		return SNMPOptions{Addr: docAddr, Credentials: c}
	}
	v2c := func(community string) SNMPOptions {
		return SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{Version: snmp.V2c, Community: community}}
	}
	tests := []struct {
		name string
		opts SNMPOptions
	}{
		{"public", v2c("Public")},
		{"private", v2c("private")},
		{"space in a community", v2c("read only")},
		{"quote in a community", v2c(`it's`)},
		{"backslash in a community", v2c(`a\b`)},
		{"space in a user name", v3(snmp.Credentials{SecurityLevel: snmp.NoAuthNoPriv, Username: "my user"})},
		{"double quote in a key", v3(snmp.Credentials{
			SecurityLevel: snmp.AuthNoPriv, AuthProtocol: snmp.AuthSHA256, AuthKey: `abc"defgh`})},
		{"backslash in a key", v3(snmp.Credentials{
			SecurityLevel: snmp.AuthNoPriv, AuthProtocol: snmp.AuthSHA256, AuthKey: `abc\defgh`})},
		{"short key", v3(snmp.Credentials{SecurityLevel: snmp.AuthNoPriv, AuthProtocol: snmp.AuthSHA256, AuthKey: "short"})},
		{"no security level", v3(snmp.Credentials{})},
		{"no auth protocol", v3(snmp.Credentials{SecurityLevel: snmp.AuthNoPriv})},
		{"AES-256", v3(snmp.Credentials{
			SecurityLevel: snmp.AuthPriv, AuthProtocol: snmp.AuthSHA256, PrivProtocol: snmp.PrivAES256})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := OpenWrtSNMPScript(tt.opts)
			if _, ok := errors.AsType[*InputError](err); !ok {
				t.Fatalf("OpenWrtSNMPScript() error = %v, want an InputError", err)
			}
		})
	}
}

// TestOpenWrtDocsShowSNMPv3 checks that the docs page shows the SNMPv3
// commands the helper writes for its recommended protocols. The commands
// shared by every guide are checked by TestGuideDocsMatchScripts.
func TestOpenWrtDocsShowSNMPv3(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", OpenWrt.Docs))
	if err != nil {
		t.Fatal(err)
	}
	v3, err := OpenWrtSNMPScript(SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V3, SecurityLevel: snmp.AuthPriv, AuthProtocol: snmp.AuthSHA256, PrivProtocol: snmp.PrivAES,
	}})
	if err != nil {
		t.Fatal(err)
	}
	block := "```sh\n" + v3.Setup + "```"
	if !strings.Contains(string(doc), block) {
		t.Errorf("docs/%s has no code block with the SNMPv3 setup commands:\n%s", OpenWrt.Docs, block)
	}
}

// TestOpenWrtSNMPScriptIgnoresUnusedKeys checks that a key the security
// level doesn't use, such as one saved for an earlier setting, doesn't
// block the commands.
func TestOpenWrtSNMPScriptIgnoresUnusedKeys(t *testing.T) {
	script, err := OpenWrtSNMPScript(SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V3, SecurityLevel: snmp.AuthNoPriv, AuthProtocol: snmp.AuthSHA256,
		AuthKey: "auth-key-1", PrivKey: "short",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(script.Setup, "short") || strings.Contains(script.Setup, "privacy_") {
		t.Errorf("setup uses the unused privacy key:\n%s", script.Setup)
	}
}
