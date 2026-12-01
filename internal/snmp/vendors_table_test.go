package snmp

import (
	"regexp"
	"strings"
	"testing"
)

// TestVendorTable checks the rows of the vendor table: valid prefixes, a
// name for each, and no row that another row hides.
func TestVendorTable(t *testing.T) {
	prefix := regexp.MustCompile(`^[1-9][0-9]*(\.[0-9]+)*$`)
	guideID := regexp.MustCompile(`^([a-z0-9]+(-[a-z0-9]+)*)?$`)
	type key struct{ prefix, descr string }
	seen := map[key]bool{}
	for _, r := range vendors {
		if !prefix.MatchString(r.prefix) {
			t.Errorf("row %q: the prefix must be an enterprise number, optionally followed by more arcs", r.prefix)
		}
		if r.vendor.Name == "" || !guideID.MatchString(r.vendor.Guide) {
			t.Errorf("row %q %q: needs a name, and a guide ID or none: %+v", r.prefix, r.descr, r.vendor)
		}
		k := key{r.prefix, r.descr}
		if seen[k] {
			t.Errorf("two rows for prefix %q with sysDescr pattern %q; only the first is ever used", r.prefix, r.descr)
		}
		seen[k] = true
	}
	// Rows with a pattern come before rows without, and longer prefixes
	// before shorter ones.
	for i := 1; i < len(vendorRules); i++ {
		a, b := vendorRules[i-1], vendorRules[i]
		if a.descr == nil && b.descr != nil {
			t.Errorf("rule %q without a pattern is tried before %q with one", a.prefix, b.prefix)
		}
		if (a.descr == nil) == (b.descr == nil) && strings.Count(a.prefix, ".") <
			strings.Count(b.prefix, ".") {
			t.Errorf("rule %q is tried before the longer %q", a.prefix, b.prefix)
		}
	}
}

func TestNormalOID(t *testing.T) {
	for in, want := range map[string]string{
		".1.3.6.1.4.1.14988.1": "1.3.6.1.4.1.14988.1",
		"1.3.6.1.4.1.9":        "1.3.6.1.4.1.9",
		"":                     "",
		".":                    "",
		"1..3":                 "",
		"1.3.x":                "",
		"1.3.6.1.4.1.9.":       "",
	} {
		if got := normalOID(in); got != want {
			t.Errorf("normalOID(%q) = %q, want %q", in, got, want)
		}
	}
}
