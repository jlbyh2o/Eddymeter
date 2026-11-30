package query

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestLex(t *testing.T) {
	toks := lex(`src.addr!=10.0.0.1 AND Not "a\"b" in('x',)`)
	var got []string
	for _, tk := range toks {
		got = append(got, string(rune('0'+tk.kind))+":"+tk.text)
	}
	want := []string{
		"1:src.addr", "4:!=", "1:10.0.0.1", "3:and", "3:not", `2:a"b`, "3:in", "5:(", "2:x", "7:,", "6:)", "0:",
	}
	if !slices.Equal(got, want) {
		t.Errorf("lex = %q\nwant  %q", got, want)
	}
}

func TestCanBeBare(t *testing.T) {
	for s, want := range map[string]bool{
		"tcp": true, "10.0.0.0/8": true, "fe80::1": true, "syn+ack": true, "ipv6-icmp": true,
		"": false, "and": false, "NONE": false, "Guest WiFi": false, "a,b": false, "ä": false, `a"b`: false,
	} {
		if got := canBeBare(s); got != want {
			t.Errorf("canBeBare(%q) = %v, want %v", s, got, want)
		}
	}
	if got := quote(`O'Brien "x" \ y`); got != `"O'Brien \"x\" \\ y"` {
		t.Errorf("quote = %s", got)
	}
}

func TestDamerauLevenshtein(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"germany", "germany", 0},
		{"germeny", "germany", 1},
		{"gremany", "germany", 1}, // transposition
		{"scr.addr", "src.addr", 1},
		{"abc", "", 3},
		{"clodflare", "cloudflare", 1},
	}
	for _, tt := range tests {
		if got := damerauLevenshtein(tt.a, tt.b, 5); got != tt.want {
			t.Errorf("damerauLevenshtein(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
	if got := damerauLevenshtein("abcdefgh", "zzzzzzzz", 2); got != 3 {
		t.Errorf("limited distance = %d, want 3", got)
	}
}

func TestSuggest(t *testing.T) {
	names := []string{"src.addr", "dst.addr", "src.port", "src.as", "addr", "internal.host"}
	tests := []struct {
		in   string
		want []string
	}{
		{"scr.addr", []string{"src.addr"}},
		{"src.a", []string{"src.as", "src.addr"}},
		{"internal", []string{"internal.host"}},
		{"zzz", nil},
		{"", nil},
	}
	for _, tt := range tests {
		if got := suggest(tt.in, slices.Values(names)); !slices.Equal(got, tt.want) {
			t.Errorf("suggest(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestToUTF16(t *testing.T) {
	text := `remote.country = "Ü😀x" and y`
	start := strings.Index(text, "x")
	p := toUTF16(text, []Problem{{Start: start, End: start + 1, Fixes: []Fix{{Start: start, End: len(text) + 5}}}})[0]
	// "remote.country = " is 17 units, the quote 1, Ü 1, the emoji 2.
	if p.Start != 21 || p.End != 22 {
		t.Errorf("UTF-16 span = %d,%d; want 21,22", p.Start, p.End)
	}
	if p.Fixes[0].Start != 21 || p.Fixes[0].End != 29 {
		t.Errorf("fix span = %d,%d; want 21,29", p.Fixes[0].Start, p.Fixes[0].End)
	}
}

func TestPrefixRange(t *testing.T) {
	tests := []struct {
		prefix, lo, hi string
	}{
		{"10.0.0.0/8", "::ffff:10.0.0.0", "::ffff:10.255.255.255"},
		{"192.0.2.7/32", "::ffff:192.0.2.7", "::ffff:192.0.2.7"},
		{"0.0.0.0/0", "::ffff:0.0.0.0", "::ffff:255.255.255.255"},
		{"2001:db8::/32", "2001:db8::", "2001:db8:ffff:ffff:ffff:ffff:ffff:ffff"},
		{"::/0", "::", "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff"},
	}
	for _, tt := range tests {
		lo, hi := prefixRange(netip.MustParsePrefix(tt.prefix))
		if lo != tt.lo || hi != tt.hi {
			t.Errorf("prefixRange(%s) = %s, %s; want %s, %s", tt.prefix, lo, hi, tt.lo, tt.hi)
		}
	}
}

func TestCountryTable(t *testing.T) {
	codes := map[string]bool{}
	names := map[string]bool{}
	for _, c := range countryTable {
		if len(c.code) != 2 || strings.ToUpper(c.code) != c.code {
			t.Errorf("bad code %q", c.code)
		}
		if codes[c.code] || names[matchKey(c.name)] {
			t.Errorf("duplicate %s %s", c.code, c.name)
		}
		codes[c.code], names[matchKey(c.name)] = true, true
	}
	// 249 assigned ISO 3166-1 codes plus XK.
	if len(codes) != 250 {
		t.Errorf("%d countries, want 250", len(codes))
	}
	for _, a := range countryAliases {
		if !codes[a.code] {
			t.Errorf("alias %q maps to unknown code %s", a.alias, a.code)
		}
		if names[matchKey(a.alias)] {
			t.Errorf("alias %q duplicates a name", a.alias)
		}
	}
	c := EmbeddedCountries()
	for in, want := range map[string]string{"de": "DE", "germany": "DE", " United  States ": "US", "usa": "US", "côte d’ivoire": "CI"} {
		if code, _, ok := c.LookupCountry(in); !ok || code != want {
			t.Errorf("LookupCountry(%q) = %s, %v; want %s", in, code, ok, want)
		}
	}
	if got := c.CountryName("gb"); got != "United Kingdom" {
		t.Errorf("CountryName(gb) = %q", got)
	}
}

func TestCatalog(t *testing.T) {
	seen := map[string]bool{}
	for _, f := range catalog {
		if seen[f.Name] {
			t.Errorf("duplicate field %s", f.Name)
		}
		seen[f.Name] = true
		if !isFieldName(f.Name) || f.Name != strings.ToLower(f.Name) {
			t.Errorf("bad field name %q", f.Name)
		}
		if f.Label == "" || f.Hint == "" || f.Description == "" || len(f.Operators) == 0 {
			t.Errorf("field %s is missing catalog data: %+v", f.Name, f)
		}
		if f.EitherSide {
			if f.GroupBy {
				t.Errorf("either-side field %s is a group-by dimension", f.Name)
			}
			for _, s := range f.sides {
				sf, ok := fieldsByName[s]
				if !ok || sf.Type != f.Type {
					t.Errorf("field %s: bad side %s", f.Name, s)
				}
			}
			if slices.ContainsFunc(f.Operators, Op.ordering) {
				t.Errorf("either-side field %s allows ordering", f.Name)
			}
			continue
		}
		if _, ok := fieldSQL[f.Name]; !ok {
			t.Errorf("field %s has no SQL", f.Name)
		}
		if expr, ok := GroupExpr(f.Name); ok != f.GroupBy || (ok && expr == "") {
			t.Errorf("GroupExpr(%s) = %q, %v", f.Name, expr, ok)
		}
	}
	if len(fieldSQL) != len(catalog)-countEither() {
		t.Errorf("fieldSQL has %d entries for %d fields", len(fieldSQL), len(catalog)-countEither())
	}
	// Fields returns a copy.
	fs := Fields()
	fs[0].Operators[0] = "x"
	if catalog[0].Operators[0] == "x" {
		t.Error("Fields shares memory with the catalog")
	}
}

func countEither() int {
	n := 0
	for _, f := range catalog {
		if f.EitherSide {
			n++
		}
	}
	return n
}

// flowsColumns are the columns of the raw flows table.
var flowsColumns = []string{
	"time_received", "flow_start", "flow_end", "exporter_addr", "observation_domain",
	"device_id", "in_if", "out_if", "src_addr", "dst_addr", "src_port", "dst_port", "protocol", "tcp_flags",
	"nat_src_addr", "nat_dst_addr", "nat_src_port", "nat_dst_port", "src_vlan", "dst_vlan", "src_mac", "dst_mac",
	"src_as", "dst_as", "src_country", "dst_country", "bytes", "packets", "sampling_rate", "service_port",
}

// Every field's Rollup flag says whether its SQL reads only the rollup's
// columns.
func TestRollupFlagsMatchColumns(t *testing.T) {
	for _, f := range catalog {
		names := []string{f.Name}
		if f.EitherSide {
			names = f.sides
		}
		var missing []string
		for _, n := range names {
			c, ok := fieldSQL[n]
			if !ok {
				t.Fatalf("%s has no SQL", n)
			}
			for _, col := range flowsColumns {
				used := regexp.MustCompile(`\b` + col + `\b`).MatchString(c.expr)
				if used && !slices.Contains(hourlyColumns, col) {
					missing = append(missing, col)
				}
			}
		}
		if want := len(missing) == 0; f.Rollup != want {
			t.Errorf("%s: Rollup = %v, but it reads %v, which the rollup lacks", f.Name, f.Rollup, missing)
		}
	}
	for _, col := range hourlyColumns {
		if !slices.Contains(flowsColumns, col) {
			t.Errorf("rollup column %s is not a flows column", col)
		}
	}
}
