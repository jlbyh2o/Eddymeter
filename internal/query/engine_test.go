package query_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/query"
	"github.com/jlbyh2o/Flowalyzer/internal/query/querytest"
	"github.com/jlbyh2o/Flowalyzer/internal/refdata"
)

// The reference data manager provides AS names.
var _ query.ASNames = (*refdata.Manager)(nil)

func testSources() query.Sources {
	return query.Sources{
		ASNames: querytest.ASNames{
			13335: "Cloudflare", 15169: "Google", 36040: "Google", 396982: "Google",
			8075: "Microsoft", 2906: "Netflix", 64500: `O'Brien \ Net`, 64501: "Example Transit",
		},
		Services: querytest.Services{
			"https": {443}, "domain": {53}, "sip": {5060, 5061}, "ms-wbt-server": {3389}, "http": {80}, "imaps": {993},
		},
		Protocols: querytest.Protocols{"tcp": 6, "udp": 17, "icmp": 1, "ipv6-icmp": 58, "gre": 47, "esp": 50},
		Devices: querytest.Devices{
			{ID: 1, Name: "Main Router", Addr: netip.MustParseAddr("192.0.2.1")},
			{ID: 2, Name: "Branch", Addr: netip.MustParseAddr("2001:db8::2")},
		},
		Interfaces: querytest.Interfaces{
			{Device: 1, IfIndex: 1, Name: "ether1", Description: "ISP Uplink"},
			{Device: 1, IfIndex: 2, Name: "ether2", Description: "LAN"},
			{Device: 1, IfIndex: 3, Name: "bridge-lan"},
			{Device: 2, IfIndex: 1, Name: "ether1", Description: "Branch uplink"},
			{Device: 2, IfIndex: 5, Name: "vlan20"},
		},
		Labels: querytest.Labels{
			{ID: 12, Name: "Accounting", Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.20.0/24"), netip.MustParsePrefix("2001:db8:20::/48")}},
			{ID: 13, Name: "Office", Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}},
			{ID: 14, Name: "Guest WiFi", Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.50.0/24")}},
			{ID: 15, Name: "Cameras", Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.60.0/24")}},
			{ID: 16, Name: "none", Prefixes: []netip.Prefix{netip.MustParsePrefix("192.168.99.0/24")}},
		},
	}
}

func testEngine() *query.Engine {
	return query.NewEngine(testSources())
}

// analyze checks text and fails the test on errors.
func analyze(t *testing.T, eng *query.Engine, text string) *query.Result {
	t.Helper()
	res, err := eng.Analyze(context.Background(), text)
	if err != nil {
		t.Fatalf("Analyze(%q): %v", text, err)
	}
	if !res.OK() {
		t.Fatalf("Analyze(%q) problems: %v", text, res.Problems)
	}
	return res
}

func astJSON(t *testing.T, f *query.Filter) string {
	t.Helper()
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

// checkRoundTrip verifies that the canonical text parses back to the same
// AST and renders to itself.
func checkRoundTrip(t *testing.T, eng *query.Engine, res *query.Result) {
	t.Helper()
	again := analyze(t, eng, res.Canonical)
	if again.Canonical != res.Canonical {
		t.Errorf("canonical text not stable:\n %s\n %s", res.Canonical, again.Canonical)
	}
	if a, b := astJSON(t, res.Filter), astJSON(t, again.Filter); a != b {
		t.Errorf("round trip changed the AST:\n %s\n %s", a, b)
	}
}

func TestCanonical(t *testing.T) {
	eng := testEngine()
	tests := []struct {
		in, want string
	}{
		{"", ""},
		{"   ", ""},
		{"src.port = 80", "src.port = 80"},
		{"SRC.Port=80", "src.port = 80"},
		{"src.port=80 AND dst.port!=443", "src.port = 80 and dst.port != 443"},
		{"protocol = TCP", "protocol = tcp"},
		{"protocol = 6", "protocol = 6"},
		{"protocol in (tcp, 'UDP',)", "protocol in (tcp, udp)"},
		{"src.port = 80 or dst.port = 80 and protocol = tcp", "src.port = 80 or (dst.port = 80 and protocol = tcp)"},
		{"(src.port = 80 or dst.port = 80) and protocol = tcp", "(src.port = 80 or dst.port = 80) and protocol = tcp"},
		{"((src.port = 80))", "src.port = 80"},
		{"(src.port = 80 and dst.port = 81) and protocol = 6", "src.port = 80 and dst.port = 81 and protocol = 6"},
		{"src.port = 1 or (src.port = 2 or src.port = 3)", "src.port = 1 or src.port = 2 or src.port = 3"},
		{"not src.port = 80", "not src.port = 80"},
		{"NOT (src.port = 80 or src.port = 81)", "not (src.port = 80 or src.port = 81)"},
		{"not not src.port = 80", "not not src.port = 80"},
		{"not (src.port = 80) and dst.port = 1", "not src.port = 80 and dst.port = 1"},
		{"src.port not in (80, 443)", "src.port not in (80, 443)"},
		{"src.port in (80)", "src.port in (80)"},
		{"service = HTTPS", "service = https"},
		{`dst.port = "443 (HTTPS)"`, "dst.port = 443"},
		{"src.addr = 10.0.0.1", "src.addr = 10.0.0.1"},
		{"src.addr = ::ffff:10.0.0.1", "src.addr = 10.0.0.1"},
		{"src.addr = 2001:DB8:0:0::1", "src.addr = 2001:db8::1"},
		{`src.addr = "10.0.20.15 (Accounting)"`, "src.addr = 10.0.20.15"},
		{"src.addr within 10.0.0.0/8", "src.addr within 10.0.0.0/8"},
		{"src.addr within (10.0.0.0/8, accounting, 2001:db8::/32)", `src.addr within (10.0.0.0/8, Accounting, 2001:db8::/32)`},
		{"src.addr within (10.0.0.0/8)", "src.addr within 10.0.0.0/8"},
		{"src.addr not within 'guest wifi'", `src.addr not within "Guest WiFi"`},
		{"src.addr within 10.0.0.1", "src.addr within 10.0.0.1"},
		{"nat.dst.addr = none", "nat.dst.addr = none"},
		{"src.as = 13335", "src.as = 13335"},
		{"src.as = as13335", "src.as = 13335"},
		{`src.as = "AS13335 Cloudflare"`, "src.as = 13335"},
		{"src.as = cloudflare", "src.as = Cloudflare"},
		{`src.as = "o'brien \\ net"`, `src.as = "O'Brien \\ Net"`},
		{"src.as > 64511", "src.as > 64511"},
		{"remote.as contains microsoft", "remote.as contains microsoft"},
		{`remote.as not contains "Micro soft"`, `remote.as not contains "Micro soft"`},
		{"remote.country = cn", "remote.country = CN"},
		{`remote.country in ("russia", "North Korea", iran, usa)`, `remote.country in (Russia, "North Korea", Iran, USA)`},
		{"internal.subnet = accounting", "internal.subnet = Accounting"},
		{"internal.subnet != 'Guest WiFi'", `internal.subnet != "Guest WiFi"`},
		{"internal.subnet = none", "internal.subnet = none"},
		{"src.subnet contains guest", "src.subnet contains guest"},
		{`device = "main router"`, `device = "Main Router"`},
		{"device = 192.0.2.1", `device = "Main Router"`},
		{"device = 2001:db8::2", "device = Branch"},
		{"device contains main", "device contains main"},
		{"in.if = bridge-lan", "in.if = bridge-lan"},
		{"in.if = ether2", "in.if = ether2"},
		{`in.if = "ether2 – LAN"`, "in.if = ether2"},
		{`in.if = "isp uplink"`, `in.if = "Main Router/ether1"`},
		{`in.if = "Main Router/ether1"`, `in.if = "Main Router/ether1"`},
		{"in.if = ether1", "in.if = ether1"},
		{"in.if = 7", "in.if = 7"},
		{"in.if = Router", "in.if = router"},
		{"out.if = 0", "out.if = router"},
		{"if contains uplink", "if contains uplink"},
		{"direction = OUTBOUND", "direction = outbound"},
		{"in.role in (lan, Unassigned)", "in.role in (lan, unassigned)"},
		{"ip.version = 6", "ip.version = 6"},
		{"tcp.flags = SYN", "tcp.flags = syn"},
		{"tcp.flags = ack+syn", "tcp.flags = syn+ack"},
		{"tcp.flags = 18", "tcp.flags = syn+ack"},
		{"tcp.flags = 0", "tcp.flags = 0"},
		{"tcp.flags contains rst", "tcp.flags contains rst"},
		{"bytes > 500M", "bytes > 500M"},
		{"bytes > 500000000", "bytes > 500M"},
		{"bytes > 1500k", "bytes > 1500k"},
		{"bytes > 1500000", "bytes > 1500k"},
		{"packets >= 2g", "packets >= 2G"},
		{"bytes < 1001", "bytes < 1001"},
		{"src.vlan = none", "src.vlan = none"},
		{"src.vlan = 20", "src.vlan = 20"},
		{"src.mac = AA-BB-CC-DD-EE-FF", "src.mac = aa:bb:cc:dd:ee:ff"},
		{"mac = aabb.ccdd.eeff", "mac = aa:bb:cc:dd:ee:ff"},
		{"addr = 203.0.113.5", "addr = 203.0.113.5"},
		{"port != 22", "port != 22"},
		{"as in (13335, google)", "as in (13335, Google)"},
		{"vlan = 10", "vlan = 10"},
		{"subnet = cameras", "subnet = Cameras"},
		{"service in (dns, dot, rdp, smb, ntp)", "service in (dns, dot, rdp, smb, ntp)"},
		{"service = domain", "service = domain"},
		{"service = sip", "service = sip"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			res := analyze(t, eng, tt.in)
			if res.Canonical != tt.want {
				t.Errorf("canonical = %q, want %q", res.Canonical, tt.want)
			}
			checkRoundTrip(t, eng, res)
		})
	}
}

// A quoted "none" is a name, the bare keyword means no value.
func TestNoneLiteral(t *testing.T) {
	eng := testEngine()
	res := analyze(t, eng, `src.subnet = "none"`)
	if got := astJSON(t, res.Filter); !strings.Contains(got, `{"label":16,"text":"none"}`) {
		t.Errorf("quoted none = %s, want label 16", got)
	}
	if res.Canonical != `src.subnet = "none"` {
		t.Errorf("canonical = %s", res.Canonical)
	}
	checkRoundTrip(t, eng, res)
	res = analyze(t, eng, `src.subnet = none`)
	if got := astJSON(t, res.Filter); !strings.Contains(got, `{"none":true}`) {
		t.Errorf("bare none = %s", got)
	}
}

func TestNotices(t *testing.T) {
	eng := testEngine()
	tests := []struct {
		in, code, msg string
		start, end    int
	}{
		{`remote.as = google`, query.CodeNameMatchesMany, `"Google" matches 3 ASes: AS15169, AS36040, AS396982.`, 12, 18},
		{`in.if = ether1`, query.CodeIfaceOnManyDevices, "\"ether1\" exists on 2 devices; add `device = …` to pick one.", 8, 14},
		{`src.addr within 10.0.0.5/24`, query.CodeCIDRNormalized, "`10.0.0.5/24` was read as `10.0.0.0/24`.", 16, 27},
		{`nat.dst.addr = 2001:db8::1`, query.CodeNoNATIPv6, "`nat.dst.addr` is never set for IPv6 traffic.", 15, 26},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			res := analyze(t, eng, tt.in)
			if len(res.Problems) != 1 {
				t.Fatalf("problems = %v", res.Problems)
			}
			p := res.Problems[0]
			if p.Severity != query.SeverityInfo || p.Code != tt.code || p.Message != tt.msg || p.Start != tt.start || p.End != tt.end {
				t.Errorf("notice = %v\nwant %s %q [%d,%d)", p, tt.code, tt.msg, tt.start, tt.end)
			}
		})
	}
}

func TestErrors(t *testing.T) {
	eng := testEngine()
	tests := []struct {
		in         string
		code       string
		start, end int
		msg        string
		hint       string
		fix        string // the text after applying the first fix, if any
	}{
		{"src.port = 80 ; x", query.CodeUnexpectedChar, 14, 15, "Unexpected character `;`.", "", ""},
		{`src.subnet = "Guest`, query.CodeUnterminatedString, 13, 19, "This quote is never closed.", "", `src.subnet = "Guest"`},
		{`src.subnet = "a\qb"`, query.CodeBadEscape, 15, 17, "`\\q` isn't a valid escape. Use `\\\"`, `\\'`, or `\\\\`.", "", ""},
		{"src.port =", query.CodeExpected, 10, 10, "Expected a value after `=`.", "", ""},
		{"(src.port = 80", query.CodeExpected, 14, 14, "Expected `)` to close the `(` at column 1.", "", "(src.port = 80)"},
		{"src.port = 80 dst.port = 443", query.CodeMissingAnd, 14, 22, "Expected `and` or `or` before `dst.port`.", "", "src.port = 80 and dst.port = 443"},
		{"remote.as = Google LLC", query.CodeMissingAnd, 19, 22, "Expected `and` or `or` before `LLC`.",
			`To use a name with spaces, put it in quotes: "Google LLC".`, "remote.as = Google and LLC"},
		{"a == 1 && b = 2", query.CodeSymbolOperator, 2, 4, "Use `=` instead of `==`.", "", "a = 1 && b = 2"},
		{"src.port = 1 && b = 2", query.CodeSymbolOperator, 13, 15, "Use `and` instead of `&&`.", "", "src.port = 1 and b = 2"},
		{"src.port = 1 || b = 2", query.CodeSymbolOperator, 13, 15, "Use `or` instead of `||`.", "", ""},
		{"!src.port = 1", query.CodeSymbolOperator, 0, 1, "Use `not` instead of `!`.", "", ""},
		{"src.port <> 1", query.CodeSymbolOperator, 9, 11, "Use `!=` instead of `<>`.", "", ""},
		{"src.subnet = in", query.CodeKeywordAsValue, 13, 15, "`in` is a keyword. To use it as a name, quote it: \"in\".", "", `src.subnet = "in"`},
		{"scr.addr = 10.0.0.1", query.CodeUnknownField, 0, 8, "Unknown field `scr.addr`.", "Did you mean `src.addr`?", "src.addr = 10.0.0.1"},
		{"src.country > US", query.CodeOperatorNotAllowed, 12, 13, "`>` can't be used with Source country.", "Use `=`, `!=`, `in`, or `not in`.", ""},
		{"port > 1024", query.CodeOperatorNotAllowed, 5, 6, "`>` can't be used with Port (either side).", "Use a field for one side, such as `src.port`.", ""},
		{"dst.port = (80, 443)", query.CodeListNeedsIn, 9, 10, "Use `in` to compare with a list: `dst.port in (…)`.", "`=` takes a single value.", "dst.port in (80, 443)"},
		{"src.addr = 10.0.0.0/24", query.CodeCIDRNeedsWithin, 11, 22, "`10.0.0.0/24` is a network. Use `within` to match addresses in it.", "", "src.addr within 10.0.0.0/24"},
		{"src.addr != 10.0.0.0/24", query.CodeCIDRNeedsWithin, 12, 23, "`10.0.0.0/24` is a network. Use `not within` to match addresses in it.", "", "src.addr not within 10.0.0.0/24"},
		{`src.addr = "Accounting"`, query.CodeLabelNeedsWithin, 11, 23, `"Accounting" is a subnet label.`,
			"Use `src.addr within Accounting` or `src.subnet = Accounting`.", ""},
		{"src.addr = 10.0.0.300", query.CodeBadValue, 11, 21, "`10.0.0.300` isn't a valid IP address.", "", ""},
		{"src.addr within 10.0.0.300/8", query.CodeBadValue, 16, 28, "`10.0.0.300/8` isn't a valid IP address or network.", "", ""},
		{"dst.port = 70000", query.CodeOutOfRange, 11, 16, "Port must be between 0 and 65535.", "", ""},
		{"remote.country = Germeny", query.CodeUnknownName, 17, 24, `Unknown country "Germeny".`, "Did you mean Germany (DE)?", "remote.country = Germany"},
		{"remote.as = Clodflare", query.CodeUnknownName, 12, 21, `Unknown AS "Clodflare".`, "Did you mean Cloudflare (AS13335)?", "remote.as = Cloudflare"},
		{"in.if = ether9", query.CodeUnknownName, 8, 14, `No interface named "ether9".`, "Did you mean ether1 or ether2?", "in.if = ether1"},
		{"in.if = wlan", query.CodeUnknownName, 8, 12, `No interface named "wlan".`, "Interfaces include bridge-lan, ether1, ether2.", ""},
		{`device = "Main Ruter"`, query.CodeUnknownName, 9, 21, `No device named "Main Ruter".`, "Did you mean Main Router?", `device = "Main Router"`},
		{"device = 198.51.100.1", query.CodeUnknownName, 9, 21, "No device has the address 198.51.100.1.", "", ""},
		{"internal.subnet = Acounting", query.CodeUnknownName, 18, 27, `No subnet label named "Acounting".`, "Did you mean Accounting?", "internal.subnet = Accounting"},
		{"service = htps", query.CodeUnknownName, 10, 14, `Unknown service "htps".`, "Did you mean https?", "service = https"},
		{"protocol = tpc", query.CodeUnknownName, 11, 14, `Unknown protocol "tpc".`, "Did you mean tcp?", "protocol = tcp"},
		{"direction = outbund", query.CodeBadValue, 12, 19, "`outbund` isn't a valid value for Direction.", "Did you mean outbound?", "direction = outbound"},
		{"dst.port in ()", query.CodeEmptyList, 12, 14, "A list needs at least one value.", "", ""},
		{"src.port >= sip", query.CodeBadValue, 12, 15, "\"sip\" is several ports; use a port number with `>=`.", "", ""},
		{"src.as > google", query.CodeBadValue, 9, 15, "Use an AS number with `>`.", "", ""},
		{"src.port = none", query.CodeBadValue, 11, 15, "`none` can't be used with Source port `=`.", "", ""},
		{"tcp.flags = syn+foo", query.CodeBadValue, 12, 19, "`foo` isn't a TCP flag.", "Use fin, syn, rst, psh, ack, urg, ece, or cwr, joined with + for several.", ""},
		{"src.mac = 00:11:22", query.CodeBadValue, 10, 18, "`00:11:22` isn't a valid MAC address.", "Use the form 00:11:22:33:44:55.", ""},
		{"bytes > 5X", query.CodeBadValue, 8, 10, "`5X` isn't a valid number.", "Use a whole number, optionally with k, M, G, or T, such as 500M.", ""},
		{"bytes > 99999999999T", query.CodeOutOfRange, 8, 20, "`99999999999T` is too large.", "", ""},
		{"src.vlan = 5000", query.CodeOutOfRange, 11, 15, "Source VLAN must be between 0 and 4095.", "", ""},
		{"src.as contains ''", query.CodeBadValue, 16, 18, "`contains` needs some text to search for.", "", ""},
		{"src.port = 80 and", query.CodeExpected, 17, 17, "Expected a condition, such as `src.port = 443`.", "", ""},
		{"src.port = 80)", query.CodeExpected, 13, 14, "Unexpected `)`: there is no `(` to close.", "", ""},
		{"10.0.0.1", query.CodeExpected, 0, 8, "Expected a field name, not `10.0.0.1`.", "A condition starts with a field, as in `addr = 192.0.2.1`.", ""},
		{"src.port", query.CodeExpected, 8, 8, "Expected an operator after `src.port`, such as `=`, `!=`, or `in`.", "", ""},
		{"src.port not = 1", query.CodeExpected, 13, 14, "Expected `in`, `contains`, or `within` after `not`.", "To negate a whole condition, put `not` before it: `not src.port = …`.", ""},
		{"src.port in 80", query.CodeExpected, 12, 14, "Expected a list in parentheses after `in`, such as `(80, 443)`.", "", "src.port in (80)"},
		{"src.port in (80 443)", query.CodeExpected, 16, 19, "Expected `,` or `)` before `443`.", "", "src.port in (80, 443)"},
		{"src.port in (80", query.CodeExpected, 15, 15, "Expected `)` to close the list at column 13.", "", "src.port in (80)"},
		{`remote.country = "Ü😀x" and é`, query.CodeUnexpectedChar, 28, 29, "Unexpected character `é`.", "To use it in a name, put the name in quotes.", ""},
		{`remote.country = "Ü😀x"`, query.CodeUnknownName, 17, 23, `Unknown country "Ü😀x".`, "", ""},
		{"src.port = 80 # comment", query.CodeUnexpectedChar, 14, 15, "Unexpected character `#`.", "To use it in a name, put the name in quotes.", ""},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			res, err := eng.Analyze(context.Background(), tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Problems) == 0 {
				t.Fatalf("no problems; canonical %q", res.Canonical)
			}
			p := res.Problems[0]
			if p.Severity != query.SeverityError || p.Code != tt.code || p.Start != tt.start || p.End != tt.end || p.Message != tt.msg {
				t.Errorf("problem = %v\nwant       error %s [%d,%d): %s", p, tt.code, tt.start, tt.end, tt.msg)
			}
			if tt.hint != "" && p.Hint != tt.hint {
				t.Errorf("hint = %q, want %q", p.Hint, tt.hint)
			}
			if tt.fix != "" {
				if len(p.Fixes) == 0 {
					t.Fatalf("no fix")
				}
				if got := applyFix(tt.in, p.Fixes[0]); got != tt.fix {
					t.Errorf("fixed text = %q, want %q", got, tt.fix)
				}
			}
			if res.OK() {
				t.Error("OK() with errors")
			}
		})
	}
}

// applyFix applies a fix with UTF-16 offsets.
func applyFix(text string, f query.Fix) string {
	units := []rune(text) // test inputs with fixes are BMP-only
	return string(units[:f.Start]) + f.Replace + string(units[f.End:])
}

// Semantic errors are all reported, not just the first.
func TestSeveralErrors(t *testing.T) {
	res, err := testEngine().Analyze(context.Background(), "scr.addr = 1 and dst.port = 99999 and remote.country = Germeny")
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, p := range res.Problems {
		codes = append(codes, p.Code)
	}
	if got := strings.Join(codes, ","); got != "unknown_field,out_of_range,unknown_name" {
		t.Errorf("codes = %s", got)
	}
}

func TestLimits(t *testing.T) {
	eng := testEngine()
	ctx := context.Background()

	many := strings.Repeat("src.port = 1 or ", 200) + "src.port = 1"
	res, _ := eng.Analyze(ctx, many)
	if len(res.Problems) != 1 || res.Problems[0].Code != query.CodeTooComplex ||
		res.Problems[0].Message != "This filter has 201 conditions; the limit is 200." {
		t.Errorf("201 conditions: %v", res.Problems)
	}

	deep := strings.Repeat("(", 33) + "src.port = 1" + strings.Repeat(")", 33)
	res, _ = eng.Analyze(ctx, deep)
	if len(res.Problems) != 1 || res.Problems[0].Code != query.CodeTooComplex {
		t.Errorf("deep nesting: %v", res.Problems)
	}
	ok := strings.Repeat("(", 32) + "src.port = 1" + strings.Repeat(")", 32)
	analyze(t, eng, ok)

	long := "src.port in (" + strings.Repeat("1, ", 1400) + "1)"
	res, _ = eng.Analyze(ctx, long)
	if len(res.Problems) != 1 || res.Problems[0].Code != query.CodeTooComplex {
		t.Errorf("long text: %v", res.Problems)
	}
	list := "src.port in (" + strings.Repeat("1,", 1001) + "1)"
	res, _ = eng.Analyze(ctx, list)
	if len(res.Problems) != 1 || res.Problems[0].Code != query.CodeTooComplex {
		t.Errorf("long list: %v", res.Problems)
	}
}

func TestFieldsUsed(t *testing.T) {
	res := analyze(t, testEngine(), "direction = outbound and (remote.as = 1 or dst.port = 2) and remote.as = 3")
	if got := strings.Join(res.FieldsUsed, ","); got != "direction,remote.as,dst.port" {
		t.Errorf("FieldsUsed = %s", got)
	}
	if !res.NeedsRaw {
		t.Error("NeedsRaw = false; dst.port is raw-only")
	}
	res = analyze(t, testEngine(), "direction = outbound and remote.as = 1")
	if res.NeedsRaw {
		t.Error("NeedsRaw = true for rollup fields")
	}
}

func TestSourceErrors(t *testing.T) {
	boom := errors.New("database is down")
	src := testSources()
	src.Labels = querytest.Failing{Err: boom}
	eng := query.NewEngine(src)
	if _, err := eng.Analyze(context.Background(), "src.subnet = x"); !errors.Is(err, boom) {
		t.Errorf("Analyze error = %v, want %v", err, boom)
	}
	// Fields that don't need labels still work.
	analyze(t, eng, "src.port = 1")
}

// Without sources, numbers and built-in names still work, and other names
// are errors.
func TestNoSources(t *testing.T) {
	eng := query.NewEngine(query.Sources{})
	for _, text := range []string{
		"src.as = 13335", "protocol = tcp", "service = https", "remote.country = Germany", "in.if = 3", "src.addr within 10.0.0.0/8",
	} {
		analyze(t, eng, text)
	}
	res, _ := eng.Analyze(context.Background(), "src.as = cloudflare")
	if len(res.Problems) != 1 || res.Problems[0].Hint != "AS names aren't available; use an AS number." {
		t.Errorf("problems = %v", res.Problems)
	}
	res, _ = eng.Analyze(context.Background(), "device = x")
	if len(res.Problems) != 1 || res.Problems[0].Code != query.CodeUnknownName {
		t.Errorf("problems = %v", res.Problems)
	}
}

func TestParseOnly(t *testing.T) {
	f, problems := query.Parse(`src.as = "Cloud flare" and not (x.y in (a, 'b') or z = none)`)
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	// Unchecked values render as typed.
	if got := query.Render(f); got != `src.as = "Cloud flare" and not (x.y in (a, "b") or z = none)` {
		t.Errorf("Render = %s", got)
	}
	if _, err := json.Marshal(f); err == nil {
		t.Error("marshaling an unchecked filter succeeded")
	}
	_, problems = query.Parse("x = ")
	if len(problems) != 1 || problems[0].Code != query.CodeExpected {
		t.Errorf("problems = %v", problems)
	}
}

func TestFieldCatalog(t *testing.T) {
	f, ok := query.LookupField("SRC.ADDR")
	if !ok || f.Name != "src.addr" || f.Type != query.TypeAddr || !f.GroupBy || !f.Rollup {
		t.Errorf("LookupField(src.addr) = %+v, %v", f, ok)
	}
	f, _ = query.LookupField("port")
	if !f.EitherSide || f.GroupBy || f.Rollup {
		t.Errorf("port = %+v", f)
	}
	f, _ = query.LookupField("direction")
	if len(f.Values) != 7 || !f.Rollup || !f.Derived {
		t.Errorf("direction = %+v", f)
	}
	if _, ok := query.LookupField("nope"); ok {
		t.Error("LookupField(nope) succeeded")
	}
	b, err := json.Marshal(query.Fields()[0])
	if err != nil || !strings.Contains(string(b), `"name":"direction"`) || !strings.Contains(string(b), `"group_by":true`) {
		t.Errorf("field JSON = %s, %v", b, err)
	}
}

// Interface names can contain "/", and the canonical "Device/interface"
// form still resolves to the same interface.
func TestInterfaceNamesWithSlash(t *testing.T) {
	src := testSources()
	src.Interfaces = querytest.Interfaces{
		{Device: 1, IfIndex: 5, Name: "Gi0/1"},
		{Device: 2, IfIndex: 9, Name: "Gi0/1"},
		{Device: 1, IfIndex: 1, Name: "ether1", Description: "uplink"},
		{Device: 1, IfIndex: 2, Name: "uplink"},
	}
	eng := query.NewEngine(src)
	res := analyze(t, eng, `in.if = "Main Router/Gi0/1"`)
	if got := astJSON(t, res.Filter); !strings.Contains(got, `{"iface":{"device":1,"index":5},"text":"Main Router/Gi0/1"}`) {
		t.Errorf("JSON = %s", got)
	}
	checkRoundTrip(t, eng, res)

	// "uplink" is ether2's name and ether1's description: qualified, the
	// name wins, and the canonical text refers to ether2 alone.
	res = check(t, eng, decode(t, `{"v":1,"expr":{"cmp":{"field":"in.if","op":"=","values":[{"iface":{"device":1,"index":2}}]}}}`))
	if !res.OK() || res.Canonical != `in.if = "Main Router/uplink"` {
		t.Fatalf("canonical = %s, %v", res.Canonical, res.Problems)
	}
	checkRoundTrip(t, eng, res)

	// Unqualified, it matches both, on one device.
	res = analyze(t, eng, "in.if = uplink")
	if len(res.Problems) != 1 || res.Problems[0].Message != `"uplink" matches 2 interfaces.` {
		t.Errorf("problems = %v", res.Problems)
	}
}

// A number followed by text is an AS number only in a display form; an AS
// whose name starts with digits is found by name.
func TestASNameWithDigits(t *testing.T) {
	src := testSources()
	src.ASNames = querytest.ASNames{13280: "3 Ireland", 13335: "Cloudflare"}
	eng := query.NewEngine(src)
	for text, want := range map[string]string{
		`as = "3 Ireland"`:             `as = "3 Ireland"`,
		`as = "AS13335 Cloudflare"`:    "as = 13335",
		`as = "13335 (Cloudflare)"`:    "as = 13335",
		`as = "as13335"`:               "as = 13335",
		`as = "AS13335 Anything Else"`: "as = 13335",
	} {
		if res := analyze(t, eng, text); res.Canonical != want {
			t.Errorf("%s: canonical = %s, want %s", text, res.Canonical, want)
		}
	}
	res, _ := eng.Analyze(context.Background(), `as = "4 Ireland"`)
	if len(res.Problems) != 1 || res.Problems[0].Code != query.CodeUnknownName {
		t.Errorf("problems = %v", res.Problems)
	}
}

func TestMoreBadValues(t *testing.T) {
	eng := testEngine()
	for text, msg := range map[string]string{
		`tcp.flags = "syn+"`:                           "`syn+` has an empty flag; join flags with a single +, as in syn+ack.",
		"src.port = 1 or " + strings.Repeat("é", 2100): "This filter is too long: 4216 bytes; the limit is 4096.",
	} {
		res, _ := eng.Analyze(context.Background(), text)
		if len(res.Problems) != 1 || res.Problems[0].Message != msg {
			t.Errorf("%.30s: problems = %v", text, res.Problems)
		}
	}
}
