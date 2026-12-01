package setuphelp

import (
	"errors"
	"flag"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jlbyh2o/Eddymeter/internal/snmp"
)

// The tests in this file run for every guide in guides, so a new guide
// only needs its golden files: run
//
//	go test ./internal/setuphelp -update
//
// and read every file it writes in testdata before committing them.

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// flowCases are the inputs of each guide's Flow golden files,
// testdata/<id>-<name>.golden.
var flowCases = []struct {
	name string
	opts FlowOptions
}{
	{"ipv4", FlowOptions{Addr: netip.MustParseAddr("192.0.2.10"), Port: 2055, ListenPorts: []uint16{2055, 4739}}},
	{"ipv4-port-4739", FlowOptions{
		Addr: netip.MustParseAddr("198.51.100.20"), Port: 4739, ListenPorts: []uint16{4739, 2055},
	}},
	{"ipv6", FlowOptions{Addr: netip.MustParseAddr("2001:db8::10"), Port: 2055}},
	{"unlisted-port", FlowOptions{Addr: netip.MustParseAddr("192.0.2.10"), Port: 9995, ListenPorts: []uint16{2055}}},
}

var docAddr = netip.MustParseAddr("192.0.2.2")

// snmpCases are the inputs of each guide's SNMP golden files,
// testdata/<id>-<name>.golden. A guide that rejects one, for example
// because the device doesn't support a protocol, records the error.
var snmpCases = []struct {
	name string
	opts SNMPOptions
}{
	{"snmp-v2c", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V2c, Community: `r3ad "only" $ecret?`,
	}}},
	{"snmp-v2c-placeholder-ipv6", SNMPOptions{Addr: netip.MustParseAddr("2001:db8::10"),
		Credentials: snmp.Credentials{Version: snmp.V2c}}},
	{"snmp-v3-authpriv", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V3, SecurityLevel: snmp.AuthPriv, Username: "monitor",
		AuthProtocol: snmp.AuthSHA256, AuthKey: "auth-key-1", PrivProtocol: snmp.PrivAES, PrivKey: "priv-key-1",
	}}},
	{"snmp-v3-authnopriv", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V3, SecurityLevel: snmp.AuthNoPriv, AuthProtocol: snmp.AuthSHA512,
	}}},
	{"snmp-v3-noauth", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
		Version: snmp.V3, SecurityLevel: snmp.NoAuthNoPriv, Username: "monitor",
	}}},
}

// docsFlowOptions and docsSNMPOptions are the inputs of the commands a
// guide's docs page must show.
var (
	docsFlowOptions = FlowOptions{Addr: docAddr, Port: 2055, ListenPorts: []uint16{2055, 4739, 6343}}
	docsSNMPOptions = SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{Version: snmp.V2c}}
)

func checkGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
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
}

// sections joins named blocks of commands, leaving out empty ones.
func sections(kv ...string) string {
	var b strings.Builder
	for i := 0; i < len(kv); i += 2 {
		if kv[i+1] != "" {
			b.WriteString("# " + kv[i] + "\n" + kv[i+1])
		}
	}
	return b.String()
}

func TestGuideRegistry(t *testing.T) {
	id := regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	var ids []string
	for _, g := range Guides() {
		if !id.MatchString(g.ID) {
			t.Errorf("guide ID %q must be lowercase letters, digits, and hyphens", g.ID)
		}
		if slices.Contains(ids, g.ID) {
			t.Errorf("two guides have the ID %q", g.ID)
		}
		ids = append(ids, g.ID)
		if g.Flow == nil || g.Language == "" {
			t.Errorf("guide %q needs Flow and Language", g.ID)
		}
		if _, err := os.Stat(filepath.Join("..", "..", "docs", g.Docs)); err != nil || !strings.HasSuffix(g.Docs, ".md") {
			t.Errorf("guide %q: Docs %q must be a page in docs/: %v", g.ID, g.Docs, err)
		}
		if got, ok := LookupGuide(g.ID); !ok || got.ID != g.ID {
			t.Errorf("LookupGuide(%q) = %q, %v", g.ID, got.ID, ok)
		}
	}
	if !slices.IsSorted(ids) {
		t.Errorf("guides are not sorted by ID: %v", ids)
	}
	if _, ok := LookupGuide("no-such-device"); ok {
		t.Error("LookupGuide found a guide that doesn't exist")
	}
}

func TestGuideFlowGolden(t *testing.T) {
	for _, g := range Guides() {
		for _, tt := range flowCases {
			name := g.ID + "-" + tt.name
			t.Run(name, func(t *testing.T) {
				script, err := g.Flow(tt.opts)
				if err != nil {
					t.Fatal(err)
				}
				checkGolden(t, name, sections("setup", script.Setup, "undo", script.Undo, "verify", script.Verify))
			})
		}
	}
}

func TestGuideSNMPGolden(t *testing.T) {
	for _, g := range Guides() {
		if g.SNMP == nil {
			continue
		}
		for _, tt := range snmpCases {
			name := g.ID + "-" + tt.name
			t.Run(name, func(t *testing.T) {
				script, err := g.SNMP(tt.opts)
				var got string
				if err != nil {
					if _, ok := errors.AsType[*InputError](err); !ok {
						t.Fatalf("error = %v, want an InputError", err)
					}
					got = "# error\n" + err.Error() + "\n"
				} else {
					got = sections("setup", script.Setup, "restrict", script.Restrict,
						"undo", script.Undo, "verify", script.Verify)
				}
				checkGolden(t, name, got)
			})
		}
	}
}

func TestGuidesRejectBadInput(t *testing.T) {
	flows := []struct {
		name string
		opts FlowOptions
	}{
		{"no address", FlowOptions{Port: 2055}},
		{"loopback", FlowOptions{Addr: netip.MustParseAddr("127.0.0.1"), Port: 2055}},
		{"unspecified", FlowOptions{Addr: netip.MustParseAddr("0.0.0.0"), Port: 2055}},
		{"link-local", FlowOptions{Addr: netip.MustParseAddr("fe80::1"), Port: 2055}},
		{"zone", FlowOptions{Addr: netip.MustParseAddr("fe80::1%eth0"), Port: 2055}},
		{"multicast", FlowOptions{Addr: netip.MustParseAddr("239.1.1.1"), Port: 2055}},
		{"broadcast", FlowOptions{Addr: netip.MustParseAddr("255.255.255.255"), Port: 2055}},
		{"port zero", FlowOptions{Addr: netip.MustParseAddr("192.0.2.10")}},
	}
	v2c := snmp.Credentials{Version: snmp.V2c, Community: "x"}
	snmps := []struct {
		name string
		opts SNMPOptions
	}{
		{"no address", SNMPOptions{Credentials: v2c}},
		{"loopback", SNMPOptions{Addr: netip.MustParseAddr("127.0.0.1"), Credentials: v2c}},
		{"no version", SNMPOptions{Addr: docAddr}},
		{"control character", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{Version: snmp.V2c, Community: "a\nb"}}},
		{"newline in a key", SNMPOptions{Addr: docAddr, Credentials: snmp.Credentials{
			Version: snmp.V3, SecurityLevel: snmp.AuthNoPriv, AuthProtocol: snmp.AuthSHA256, AuthKey: "abcdefgh\nreboot"}}},
	}
	for _, g := range Guides() {
		for _, tt := range flows {
			t.Run(g.ID+" "+tt.name, func(t *testing.T) {
				_, err := g.Flow(tt.opts)
				if _, ok := errors.AsType[*InputError](err); !ok {
					t.Fatalf("Flow() error = %v, want an InputError", err)
				}
			})
		}
		if g.SNMP == nil {
			continue
		}
		for _, tt := range snmps {
			t.Run(g.ID+" SNMP "+tt.name, func(t *testing.T) {
				_, err := g.SNMP(tt.opts)
				if _, ok := errors.AsType[*InputError](err); !ok {
					t.Fatalf("SNMP() error = %v, want an InputError", err)
				}
			})
		}
	}
}

// TestGuideDocsMatchScripts checks that each guide's docs page shows the
// commands the guide writes, so the page and the web UI never disagree.
func TestGuideDocsMatchScripts(t *testing.T) {
	for _, g := range Guides() {
		t.Run(g.ID, func(t *testing.T) {
			doc, err := os.ReadFile(filepath.Join("..", "..", "docs", g.Docs))
			if err != nil {
				t.Fatal(err)
			}
			script, err := g.Flow(docsFlowOptions)
			if err != nil {
				t.Fatal(err)
			}
			blocks := map[string]string{"setup": script.Setup, "undo": script.Undo, "verify": script.Verify}
			if g.SNMP != nil {
				s, err := g.SNMP(docsSNMPOptions)
				if err != nil {
					t.Fatal(err)
				}
				blocks["SNMP setup"], blocks["SNMP restrict"] = s.Setup, s.Restrict
				blocks["SNMP undo"], blocks["SNMP verify"] = s.Undo, s.Verify
			}
			for name, commands := range blocks {
				if commands == "" {
					continue
				}
				block := "```" + g.Language + "\n" + commands + "```"
				if !strings.Contains(string(doc), block) {
					t.Errorf("docs/%s has no code block with the %s commands:\n%s", g.Docs, name, block)
				}
			}
		})
	}
}

// TestWebRegistryMatchesGuides checks that the web UI's guide registry and
// the guides here name the same scripts.
func TestWebRegistryMatchesGuides(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "web", "src", "lib", "device-guides", "guides", "*.ts"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no web guides found: %v", err)
	}
	script := regexp.MustCompile(`\bscript:\s*"([^"]*)"`)
	var web []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range script.FindAllSubmatch(b, -1) {
			id := string(m[1])
			web = append(web, id)
			if _, ok := LookupGuide(id); !ok {
				t.Errorf("%s uses script %q, which isn't in guides (guides.go)", filepath.Base(f), id)
			}
		}
	}
	for _, g := range Guides() {
		if !slices.Contains(web, g.ID) {
			t.Errorf("guide %q has no entry in web/src/lib/device-guides/guides", g.ID)
		}
	}
}
