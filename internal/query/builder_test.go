package query_test

import (
	"context"
	"encoding/json"
	"net/netip"
	"strings"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/query"
	"github.com/jlbyh2o/Flowalyzer/internal/query/querytest"
)

func builderEngine() *query.Engine {
	return query.NewEngine(query.Sources{
		ASNames:   querytest.ASNames{13335: "Cloudflare", 15169: "Google", 36040: "Google", 8075: "Microsoft"},
		Services:  querytest.Services{"https": {443}, "http": {80}, "domain": {53}, "imap": {143}},
		Protocols: querytest.Protocols{"tcp": 6, "udp": 17, "icmp": 1},
		Devices: querytest.Devices{
			{ID: 1, Name: "Main Router", Addr: netip.MustParseAddr("192.0.2.1")},
			{ID: 2, Name: "Branch", Addr: netip.MustParseAddr("192.0.2.2")},
		},
		Interfaces: querytest.Interfaces{
			{Device: 1, IfIndex: 1, Name: "ether1", Description: "ISP Uplink"},
			{Device: 1, IfIndex: 2, Name: "ether2"},
			{Device: 2, IfIndex: 1, Name: "ether1"},
		},
		Labels: querytest.Labels{
			{ID: 12, Name: "Accounting", Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.20.0/24")}},
			{ID: 14, Name: "Guest WiFi", Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.50.0/24")}},
		},
	})
}

// shape describes builder items compactly: chip texts, OR groups in
// brackets, and text chips in braces.
func shape(items []query.BuilderItem) string {
	var parts []string
	for _, it := range items {
		switch it.Kind {
		case query.ItemChip:
			parts = append(parts, it.Chip.Text)
		case query.ItemOr:
			var cs []string
			for _, c := range it.Chips {
				cs = append(cs, c.Text)
			}
			parts = append(parts, "["+strings.Join(cs, " | ")+"]")
		case query.ItemText:
			parts = append(parts, "{"+it.Text+"}")
		}
	}
	return strings.Join(parts, " ; ")
}

func TestBuilder(t *testing.T) {
	eng := builderEngine()
	ctx := context.Background()
	for _, c := range []struct{ text, want string }{
		{"", ""},
		{"src.port = 80 and dst.port = 443", "src.port = 80 ; dst.port = 443"},
		{"dst.port in (80, 443)", "dst.port in (80, 443)"},
		{"src.port = 80 or dst.port = 443", "[src.port = 80 | dst.port = 443]"},
		{"(src.port = 80 or dst.port = 443) and protocol = tcp", "[src.port = 80 | dst.port = 443] ; protocol = tcp"},
		{"not src.port = 80", "src.port != 80"},
		{"not dst.port in (80, 443)", "dst.port not in (80, 443)"},
		{`not remote.as contains "goo"`, "remote.as not contains goo"},
		{`not src.addr within "Accounting"`, "src.addr not within Accounting"},
		{"not (src.port = 80 or dst.port = 443)", "{not (src.port = 80 or dst.port = 443)}"},
		{"(src.port = 80 and dst.port = 443) or protocol = udp", "{((src.port = 80 and dst.port = 443) or protocol = udp)}"},
		{"src.port = 1 or (dst.port = 2 and protocol = tcp)", "{(src.port = 1 or (dst.port = 2 and protocol = tcp))}"},
		{"not src.port > 1024", "{not src.port > 1024}"},
		{"not src.port != 80", "{not src.port != 80}"},
		{"src.port = 1 or src.port = 2", "[src.port = 1 | src.port = 2]"},
		{"not src.port = 1 or dst.port = 2", "[src.port != 1 | dst.port = 2]"},
		{"a.b = 1", ""},
	} {
		res, err := eng.Analyze(ctx, c.text)
		if err != nil {
			t.Fatal(err)
		}
		if c.text == "a.b = 1" {
			// An unknown field: still a builder model, as a text chip.
			if got := shape(eng.Builder(res.Filter)); got != "{a.b = 1}" {
				t.Errorf("%q: got %q", c.text, got)
			}
			continue
		}
		if !res.OK() {
			t.Fatalf("%q: %v", c.text, res.Problems)
		}
		items := eng.Builder(res.Filter)
		if got := shape(items); got != c.want {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}

		// Builder -> text -> builder: the items' texts, joined with and,
		// parse back to the same chips.
		var texts []string
		for _, it := range items {
			texts = append(texts, it.Text)
		}
		again, err := eng.Analyze(ctx, strings.Join(texts, " and "))
		if err != nil || !again.OK() {
			t.Fatalf("%q: reparse: %v %v", c.text, err, again.Problems)
		}
		if got := shape(eng.Builder(again.Filter)); got != c.want {
			t.Errorf("%q: round trip gives %q, want %q", c.text, got, c.want)
		}
	}
}

func TestBuilderLabels(t *testing.T) {
	eng := builderEngine()
	res, err := eng.Analyze(context.Background(), `src.as in (13335, 64999) and src.subnet = "guest wifi" and device = "main router" and in.if = "Branch/ether1"`)
	if err != nil || !res.OK() {
		t.Fatal(err, res.Problems)
	}
	items := eng.Builder(res.Filter)
	vals := items[0].Chip.Values
	if vals[0].Label != "AS13335 Cloudflare" || vals[0].Text != "13335" || vals[1].Label != "AS64999" {
		t.Errorf("AS values %+v", vals)
	}
	if v := items[1].Chip.Values[0]; v.Text != `"Guest WiFi"` || v.Label != "Guest WiFi" {
		t.Errorf("label value %+v", v)
	}
	if v := items[2].Chip.Values[0]; v.Text != `"Main Router"` || v.Label != "Main Router" {
		t.Errorf("device value %+v", v)
	}
	if v := items[3].Chip.Values[0]; v.Text != "Branch/ether1" {
		t.Errorf("interface value %+v", v)
	}
	c := items[0].Chip
	if c.FieldLabel != "Source AS" || c.OpLabel != "is one of" {
		t.Errorf("chip %+v", c)
	}
	// The builder model is plain JSON.
	if _, err := json.Marshal(items); err != nil {
		t.Fatal(err)
	}
}

func TestValueText(t *testing.T) {
	for _, c := range []struct {
		field string
		v     query.Value
		want  string
	}{
		{"internal.host", query.Value{Kind: query.KindIP, Addr: netip.MustParseAddr("::ffff:10.0.0.1")}, "10.0.0.1"},
		{"internal.subnet", query.Value{Kind: query.KindNone}, "none"},
		{"device", query.Value{Kind: query.KindDevice, ID: 1, Str: "Main Router"}, `"Main Router"`},
		{"tcp.flags", query.Value{Kind: query.KindNum, Num: 0x12}, "syn+ack"},
		{"nope", query.Value{Kind: query.KindNum, Num: 1}, ""},
	} {
		if got := query.ValueText(c.field, c.v); got != c.want {
			t.Errorf("ValueText(%s, %+v) = %q, want %q", c.field, c.v, got, c.want)
		}
	}
	if query.QuoteValue("Guest WiFi") != `"Guest WiFi"` || query.QuoteValue("ether1") != "ether1" || query.QuoteValue("in") != `"in"` {
		t.Error("QuoteValue")
	}
}

func inserts(s []query.Suggestion) []string {
	out := make([]string, len(s))
	for i, x := range s {
		out[i] = x.Insert
	}
	return out
}

func TestValues(t *testing.T) {
	eng := builderEngine()
	ctx := context.Background()
	for _, c := range []struct {
		field string
		op    query.Op
		q     string
		want  string
	}{
		{"direction", "", "in", "inbound internal"},
		{"direction", "", "", "outbound inbound internal router transit ignored unknown"},
		{"remote.as", "", "goo", `Google`},
		{"remote.as", "", "13335", `Cloudflare`},
		{"remote.as", "", "soft", `Microsoft`},
		{"remote.country", "", "germ", "Germany"},
		{"remote.country", "", "united s", `"United States"`},
		{"remote.country", "", "none", "none"},
		{"service", "", "http", "http https"},
		{"service", "", "dn", "dns mdns"},
		{"protocol", "", "ud", "udp"},
		{"device", "", "", `Branch "Main Router"`},
		{"device", "", "192.0.2.2", `Branch`},
		{"in.if", "", "ether1", `Branch/ether1 "Main Router/ether1"`},
		{"in.if", "", "ether2", "ether2"},
		{"in.if", "", "uplink", `"Main Router/ether1"`},
		{"in.if", "", "rou", `router "Main Router/ether1"`},
		{"src.subnet", "", "", `Accounting "Guest WiFi" none`},
		{"src.subnet", "", `"gue`, `"Guest WiFi"`},
		{"src.subnet", query.OpContains, "", `Accounting "Guest WiFi"`},
		{"src.addr", query.OpWithin, "acc", "Accounting"},
		{"src.addr", query.OpEq, "acc", ""},
		{"internal.host", query.OpEq, "no", "none"},
		{"tcp.flags", "", "s", "syn rst psh"},
	} {
		got, err := eng.Values(ctx, c.field, c.op, c.q, 0)
		if err != nil {
			t.Fatal(err)
		}
		if g := strings.Join(inserts(got), " "); g != c.want {
			t.Errorf("Values(%s %s %q) = %q, want %q", c.field, c.op, c.q, g, c.want)
		}
	}

	got, _ := eng.Values(ctx, "remote.as", "", "google", 0)
	if len(got) != 1 || got[0].Label != "Google" || got[0].Detail != "2 ASes" {
		t.Errorf("Google: %+v", got)
	}
	got, _ = eng.Values(ctx, "remote.country", "", "", 5)
	if len(got) != 5 {
		t.Errorf("limit: %d values", len(got))
	}
	if _, err := eng.Values(ctx, "nope", "", "", 0); err == nil {
		t.Error("unknown field: no error")
	}
}

func TestComplete(t *testing.T) {
	eng := builderEngine()
	ctx := context.Background()
	type want struct {
		kind       string
		start, end int
		first      string
		contains   string
	}
	for _, c := range []struct {
		text string // | marks the cursor
		want want
	}{
		{"|", want{kind: query.CompleteField, first: "direction"}},
		{"src.ad|", want{kind: query.CompleteField, start: 0, end: 6, first: "src.addr"}},
		{"sr|c.addr", want{kind: query.CompleteField, start: 0, end: 8, first: "src.addr"}},
		{"src.port = 80 and |", want{kind: query.CompleteField, start: 18, end: 18, contains: "dst.port"}},
		{"(|", want{kind: query.CompleteField, start: 1, end: 1}},
		{"src.port |", want{kind: query.CompleteOperator, first: "=", contains: ">="}},
		{"src.addr w|", want{kind: query.CompleteOperator, start: 9, end: 10, first: "within"}},
		{"src.addr not |", want{kind: query.CompleteOperator, first: "in", contains: "within"}},
		{"service = ht|", want{kind: query.CompleteValue, start: 10, end: 12, first: "http", contains: "https"}},
		{"service in |", want{kind: query.CompleteKeyword, first: "("}},
		{"service in (http, |", want{kind: query.CompleteValue, contains: "https"}},
		{`src.subnet = "Gue|`, want{kind: query.CompleteValue, start: 13, end: 17, first: `"Guest WiFi"`}},
		{`src.subnet = "Gue|" and x`, want{kind: query.CompleteValue, start: 13, end: 18, first: `"Guest WiFi"`}},
		{"src.addr not within |", want{kind: query.CompleteValue, first: "Accounting"}},
		{"src.port = 80 |", want{kind: query.CompleteKeyword, first: "and", contains: "or"}},
		{"src.port = 80 o|", want{kind: query.CompleteKeyword, start: 14, end: 15, first: "or"}},
		{"service in (80, 443) |", want{kind: query.CompleteKeyword, first: "and"}},
		{"nope = |", want{}},
		{"src.port == |", want{}},
		{"remote.country = \"Côte|", want{kind: query.CompleteValue, start: 17, end: 22}},
	} {
		cursor := strings.Index(c.text, "|")
		text := strings.Replace(c.text, "|", "", 1)
		// The cursor is a UTF-16 offset.
		u16 := len([]rune(text[:cursor]))
		got, err := eng.Complete(ctx, text, u16, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got.Kind != c.want.kind {
			t.Errorf("%q: kind %q, want %q", c.text, got.Kind, c.want.kind)
			continue
		}
		if c.want.kind == "" {
			if len(got.Items) != 0 {
				t.Errorf("%q: items %v", c.text, got.Items)
			}
			continue
		}
		if c.want.start != 0 || c.want.end != 0 {
			if got.Start != c.want.start || got.End != c.want.end {
				t.Errorf("%q: range [%d,%d), want [%d,%d)", c.text, got.Start, got.End, c.want.start, c.want.end)
			}
		} else if got.Start != u16 || got.End != u16 {
			t.Errorf("%q: range [%d,%d), want the cursor %d", c.text, got.Start, got.End, u16)
		}
		var ins []string
		for _, it := range got.Items {
			ins = append(ins, it.Insert)
		}
		if c.want.first != "" && (len(ins) == 0 || ins[0] != c.want.first) {
			t.Errorf("%q: items %v, want %q first", c.text, ins, c.want.first)
		}
		if c.want.contains != "" && !strings.Contains(" "+strings.Join(ins, " ")+" ", " "+c.want.contains+" ") {
			t.Errorf("%q: items %v, want %q", c.text, ins, c.want.contains)
		}
	}
}
