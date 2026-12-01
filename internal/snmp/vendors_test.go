package snmp_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/jlbyh2o/Eddymeter/internal/setuphelp"
	"github.com/jlbyh2o/Eddymeter/internal/snmp"
)

func TestDetectVendor(t *testing.T) {
	tests := []struct {
		objectID, descr string
		want            snmp.Vendor
	}{
		{"1.3.6.1.4.1.14988.1", "RouterOS RB5009UG+S+", snmp.Vendor{Name: "MikroTik RouterOS", Guide: "mikrotik"}},
		{".1.3.6.1.4.1.14988.1", "RouterOS CCR2004-1G-12S+2XS", snmp.Vendor{Name: "MikroTik RouterOS", Guide: "mikrotik"}},
		{"1.3.6.1.4.1.14988.2", "MikroTik SwOS CSS610-8G-2S+", snmp.Vendor{Name: "MikroTik SwOS"}},
		{"1.3.6.1.4.1.41112.1.5", "EdgeOS v2.0.9-hotfix.7.5622731.230615.0857", snmp.Vendor{Name: "Ubiquiti EdgeOS", Guide: "edgeos"}},
		{"1.3.6.1.4.1.8072.3.2.10", "EdgeOS v1.10.11", snmp.Vendor{Name: "Ubiquiti EdgeOS", Guide: "edgeos"}},
		{"1.3.6.1.4.1.41112.1.6", "UniFi UAP-AC-Pro 6.6.77", snmp.Vendor{Name: "Ubiquiti UniFi"}},
		{"1.3.6.1.4.1.41112", "", snmp.Vendor{Name: "Ubiquiti"}},
		{"1.3.6.1.4.1.8072.3.2.10", "Linux OpenWrt 6.6.73 #0 SMP Sun Jan 26 2025 aarch64", snmp.Vendor{Name: "OpenWrt", Guide: "openwrt"}},
		{"1.3.6.1.4.1.8072.3.2.10", "VyOS 1.4.1", snmp.Vendor{Name: "VyOS", Guide: "vyos"}},
		{"1.3.6.1.4.1.44641", "VyOS 2026.12.01-0023-rolling", snmp.Vendor{Name: "VyOS", Guide: "vyos"}},
		{"1.3.6.1.4.1.8072.3.2.10", "Linux gw 6.6.73 #1 SMP x86_64", snmp.Vendor{Name: "Linux (net-snmp)"}},
		{"1.3.6.1.4.1.8072.3.2.8", "FreeBSD fw.example.net 14.2-RELEASE-p1 FreeBSD 14.2-RELEASE-p1 amd64",
			snmp.Vendor{Name: "FreeBSD (net-snmp)"}},
		{"1.3.6.1.4.1.8072.3.2.8", "OPNsense fw 25.1", snmp.Vendor{Name: "OPNsense", Guide: "opnsense"}},
		{"1.3.6.1.4.1.12325.1.1.2.1.1",
			"pfSense fw.example.net 2.7.2-RELEASE FreeBSD 14.0-CURRENT amd64", snmp.Vendor{Name: "pfSense", Guide: "pfsense"}},
		{"1.3.6.1.4.1.12325.1.1.2.1.1", "FreeBSD fw 14.2-RELEASE amd64", snmp.Vendor{Name: "FreeBSD (bsnmpd)"}},
		{"1.3.6.1.4.1.8072.3.2.255", "", snmp.Vendor{Name: "net-snmp"}},
		{"1.3.6.1.4.1.9.1.2494", "Cisco IOS Software [Cupertino], Catalyst L3 Switch Software (CAT9K_IOSXE), Version 17.9.4a",
			snmp.Vendor{Name: "Cisco IOS XE"}},
		{"1.3.6.1.4.1.9.1.1041", "Cisco IOS Software, C2900 Software (C2900-UNIVERSALK9-M), Version 15.7(3)M8",
			snmp.Vendor{Name: "Cisco IOS"}},
		{"1.3.6.1.4.1.9.1.2313", "Cisco Adaptive Security Appliance Version 9.16(4)", snmp.Vendor{Name: "Cisco ASA"}},
		{"1.3.6.1.4.1.9.12.3.1.3.1812", "Cisco NX-OS(tm) n9000, Software (n9000-dk9)", snmp.Vendor{Name: "Cisco NX-OS"}},
		{"1.3.6.1.4.1.9.1.1", "", snmp.Vendor{Name: "Cisco"}},
		{"1.3.6.1.4.1.12356.101.1.60", "", snmp.Vendor{Name: "Fortinet FortiGate"}},
		{"1.3.6.1.4.1.12356.106.1", "", snmp.Vendor{Name: "Fortinet"}},
		{"1.3.6.1.4.1.29671.2.109", "Meraki MX68", snmp.Vendor{Name: "Cisco Meraki"}},
		{"1.3.6.1.4.1.2636.1.1.1.2.164", "Juniper Networks, Inc. srx300", snmp.Vendor{Name: "Juniper Junos"}},
		{"1.3.6.1.4.1.11.2.3.7.11.181", "Aruba JL256A 2930F-48G-PoE+-4SFP+ Switch, revision WC.16.11.0016",
			snmp.Vendor{Name: "HPE Aruba"}},
		{"1.3.6.1.4.1.11.2.3.9.1", "HP LaserJet", snmp.Vendor{Name: "HP"}},
		{"1.3.6.1.4.1.47196.4.1.1.1.300", "Aruba JL658A 6300M", snmp.Vendor{Name: "HPE Aruba"}},
		{"1.3.6.1.4.1.1991.1.3.62.2.3", "Ruckus Wireless, Inc. ICX7150-24P-POE", snmp.Vendor{Name: "Ruckus ICX"}},
		// TP-Link is 11863, not 11.
		{"1.3.6.1.4.1.11863.1.1.3", "JetStream 24-Port Gigabit Managed Switch", snmp.Vendor{Name: "TP-Link Omada switch", Guide: "omada-switch"}},
		{"1.3.6.1.4.1.11863.1", "TL-SG108E", snmp.Vendor{Name: "TP-Link"}},
	}
	for _, tt := range tests {
		got, ok := snmp.DetectVendor(tt.objectID, tt.descr)
		if !ok || got != tt.want {
			t.Errorf("DetectVendor(%q, %q) = %+v, %v; want %+v", tt.objectID, tt.descr, got, ok, tt.want)
		}
	}

	for _, oid := range []string{"", "1.3.6.1.4.1.99999999.1", "1.3.6.1.2.1.1", "1.3.6.1.4.1.149880.1", "nonsense"} {
		if got, ok := snmp.DetectVendor(oid, "RouterOS"); ok {
			t.Errorf("DetectVendor(%q) = %+v, want none", oid, got)
		}
	}
}

// webOnlyGuides are the device guides that exist only in the web UI's
// registry (steps guides, with no script in internal/setuphelp), sorted.
// TestWebOnlyGuides keeps the list in sync with
// web/src/lib/device-guides/guides/index.ts.
var webOnlyGuides = []string{"omada-switch", "opnsense", "pfsense"}

// notDetected lists device guides that no vendor row may name, because
// their devices can't be told apart over SNMP. Every other device guide
// needs a row in vendors.go.
var notDetected = []string{}

// webGuide is a device guide in the web UI's registry.
type webGuide struct {
	id, kind, vendorHint string
}

// webGuides reads the guides listed in the web UI's registry index.
func webGuides(t *testing.T) []webGuide {
	t.Helper()
	dir := filepath.Join("..", "..", "web", "src", "lib", "device-guides", "guides")
	index, err := os.ReadFile(filepath.Join(dir, "index.ts"))
	if err != nil {
		t.Fatal(err)
	}
	export := regexp.MustCompile(`(?m)^export \{ \w+ \} from "\./([a-z0-9-]+)";$`)
	field := func(b []byte, name string) string {
		m := regexp.MustCompile(`(?m)^  ` + name + `:\s*"([^"]*)"`).FindSubmatch(b)
		if m == nil {
			return ""
		}
		return string(m[1])
	}
	var out []webGuide
	for _, m := range export.FindAllSubmatch(index, -1) {
		b, err := os.ReadFile(filepath.Join(dir, string(m[1])+".ts"))
		if err != nil {
			t.Fatal(err)
		}
		g := webGuide{id: field(b, "id"), kind: field(b, "kind"), vendorHint: field(b, "vendorHint")}
		if g.id == "" || g.kind == "" {
			t.Fatalf("can't read the id and kind of %s.ts", m[1])
		}
		out = append(out, g)
	}
	if len(out) == 0 {
		t.Fatal("no guides in index.ts")
	}
	return out
}

// TestWebOnlyGuides checks that webOnlyGuides lists exactly the web UI's
// steps guides for a device type (those with a vendor hint).
func TestWebOnlyGuides(t *testing.T) {
	var steps []string
	for _, g := range webGuides(t) {
		if g.kind == "steps" && g.vendorHint != "" {
			steps = append(steps, g.id)
		}
	}
	slices.Sort(steps)
	if !slices.Equal(steps, webOnlyGuides) {
		t.Errorf("webOnlyGuides = %v; the web registry's steps device guides are %v", webOnlyGuides, steps)
	}
	for _, id := range webOnlyGuides {
		if _, ok := setuphelp.LookupGuide(id); ok {
			t.Errorf("%q is in webOnlyGuides but has a script in internal/setuphelp", id)
		}
	}
}

// TestVendorGuidesExist checks that every guide the vendor table names is a
// device guide: a script guide in internal/setuphelp or a web-only steps
// guide, and in either case in the web UI's registry with a vendor hint, so
// the device page can set a device's type to it.
func TestVendorGuidesExist(t *testing.T) {
	web := map[string]webGuide{}
	for _, g := range webGuides(t) {
		web[g.id] = g
	}
	named := snmp.VendorGuides()
	if len(named) == 0 {
		t.Fatal("the vendor table names no guides")
	}
	for _, id := range named {
		if _, ok := setuphelp.LookupGuide(id); !ok && !slices.Contains(webOnlyGuides, id) {
			t.Errorf("vendors.go names guide %q, which is neither in internal/setuphelp nor in webOnlyGuides", id)
		}
		if web[id].vendorHint == "" {
			t.Errorf("vendors.go names guide %q, which the web registry doesn't have as a device type", id)
		}
	}
	for _, g := range web {
		if g.vendorHint == "" || slices.Contains(notDetected, g.id) {
			continue
		}
		if !slices.Contains(named, g.id) {
			t.Errorf("device guide %q has no row in internal/snmp/vendors.go; add one, "+
				"or list it in notDetected if its devices can't be told apart over SNMP", g.id)
		}
	}
}
