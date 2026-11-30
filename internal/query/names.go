package query

import (
	"cmp"
	"iter"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// matchKey normalizes a name for comparison: Unicode NFC, trimmed, lower
// case, en and em dashes as "-", and runs of spaces as one space.
func matchKey(s string) string {
	s = norm.NFC.String(strings.TrimSpace(s))
	s = strings.NewReplacer("–", "-", "—", "-", "’", "'").Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	return strings.ToLower(s)
}

// countries is the built-in Countries implementation.
type countries struct {
	names  map[string]string // code -> name
	lookup map[string]struct{ code, canonical string }
	all    []string
}

var embeddedCountries = func() *countries {
	c := &countries{
		names:  make(map[string]string, len(countryTable)),
		lookup: make(map[string]struct{ code, canonical string }, 3*len(countryTable)),
	}
	for _, e := range countryTable {
		c.names[e.code] = e.name
		c.lookup[matchKey(e.code)] = struct{ code, canonical string }{e.code, e.code}
		c.lookup[matchKey(e.name)] = struct{ code, canonical string }{e.code, e.name}
		c.all = append(c.all, e.code, e.name)
	}
	for _, a := range countryAliases {
		c.lookup[matchKey(a.alias)] = struct{ code, canonical string }{a.code, a.alias}
		c.all = append(c.all, a.alias)
	}
	return c
}()

// EmbeddedCountries returns the built-in table of ISO 3166-1 alpha-2 codes
// with English names and common aliases.
func EmbeddedCountries() Countries {
	return embeddedCountries
}

func (c *countries) CountryName(code string) string {
	return c.names[strings.ToUpper(code)]
}

func (c *countries) LookupCountry(s string) (code, canonical string, ok bool) {
	e, ok := c.lookup[matchKey(s)]
	return e.code, e.canonical, ok
}

func (c *countries) CountryNames() iter.Seq[string] {
	return slices.Values(c.all)
}

// serviceAliases are short names people use for services whose IANA name
// is different. They are tried before the Services source.
var serviceAliases = map[string][]uint16{
	"dns":    {53},
	"dot":    {853},
	"rdp":    {3389},
	"smb":    {445},
	"ntp":    {123},
	"http":   {80},
	"https":  {443},
	"ssh":    {22},
	"dhcp":   {67, 68},
	"snmp":   {161, 162},
	"syslog": {514},
	"sip":    {5060, 5061},
	"ike":    {500, 4500},
	"mdns":   {5353},
}

// protocolAliases are protocol names that work even without a Protocols
// source, and spellings that differ from the IANA keyword.
var protocolAliases = map[string]uint8{
	"icmp":      1,
	"igmp":      2,
	"tcp":       6,
	"udp":       17,
	"gre":       47,
	"esp":       50,
	"ah":        51,
	"icmpv6":    58,
	"ipv6-icmp": 58,
	"ospf":      89,
	"pim":       103,
	"vrrp":      112,
	"l2tp":      115,
	"sctp":      132,
}

// suggest returns up to three candidates close to input: names starting
// with it first, then names within a small edit distance, then names that
// contain it. Comparison ignores letter case.
func suggest(input string, candidates iter.Seq[string]) []string {
	in := matchKey(input)
	if in == "" {
		return nil
	}
	maxDist := 1
	if n := utf8.RuneCountInString(in); n >= 5 {
		maxDist = 2
	}
	if n := utf8.RuneCountInString(in); n >= 12 {
		maxDist = 3
	}
	type scored struct {
		name string
		rank int // 0 prefix, 1 distance, 2 substring
		dist int
	}
	var found []scored
	seen := map[string]bool{}
	for c := range candidates {
		k := matchKey(c)
		if k == "" || seen[k] || k == in {
			continue
		}
		var s scored
		switch {
		case strings.HasPrefix(k, in):
			s = scored{c, 0, len(k) - len(in)}
		default:
			d := damerauLevenshtein(in, k, maxDist)
			switch {
			case d <= maxDist:
				s = scored{c, 1, d}
			case len(in) >= 3 && strings.Contains(k, in):
				s = scored{c, 2, len(k)}
			default:
				continue
			}
		}
		seen[k] = true
		found = append(found, s)
	}
	slices.SortFunc(found, func(a, b scored) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.dist, b.dist),
			cmp.Compare(len(a.name), len(b.name)), strings.Compare(a.name, b.name))
	})
	var out []string
	for _, s := range found[:min(3, len(found))] {
		out = append(out, s.name)
	}
	return out
}

// damerauLevenshtein returns the optimal string alignment distance between
// a and b, or limit+1 if it is larger than limit.
func damerauLevenshtein(a, b string, limit int) int {
	ra, rb := []rune(a), []rune(b)
	if d := len(ra) - len(rb); d > limit || -d > limit {
		return limit + 1
	}
	prev2 := make([]int, len(rb)+1)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		rowMin := cur[0]
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
			rowMin = min(rowMin, cur[j])
		}
		if rowMin > limit {
			return limit + 1
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(rb)]
}

// didYouMean formats suggestions as a hint.
func didYouMean(sugg []string) string {
	switch len(sugg) {
	case 0:
		return ""
	case 1:
		return "Did you mean " + sugg[0] + "?"
	case 2:
		return "Did you mean " + sugg[0] + " or " + sugg[1] + "?"
	}
	return "Did you mean " + strings.Join(sugg[:len(sugg)-1], ", ") + ", or " + sugg[len(sugg)-1] + "?"
}
