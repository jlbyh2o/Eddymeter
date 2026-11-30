package query_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/query"
	"github.com/jlbyh2o/Flowalyzer/internal/query/querytest"
)

func decode(t *testing.T, s string) *query.Filter {
	t.Helper()
	var f query.Filter
	if err := json.Unmarshal([]byte(s), &f); err != nil {
		t.Fatalf("Unmarshal(%s): %v", s, err)
	}
	return &f
}

func check(t *testing.T, eng *query.Engine, f *query.Filter) *query.Result {
	t.Helper()
	res, err := eng.Check(context.Background(), f)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	return res
}

func TestJSONExample(t *testing.T) {
	eng := testEngine()
	f := decode(t, `{"v":1,"expr":{"and":[
	  {"cmp":{"field":"internal.subnet","op":"=","values":[{"label":12,"text":"Accounting"}]}},
	  {"or":[
	    {"cmp":{"field":"remote.as","op":"in","values":[{"name":"Netflix"},{"num":15169}]}},
	    {"cmp":{"field":"service","op":"=","values":[{"name":"https"}]}}
	  ]},
	  {"not":{"cmp":{"field":"dst.port","op":"in","values":[{"num":53}]}}}
	]}}`)
	res := check(t, eng, f)
	if !res.OK() {
		t.Fatalf("problems: %v", res.Problems)
	}
	want := "internal.subnet = Accounting and (remote.as in (Netflix, 15169) or service = https) and not dst.port in (53)"
	if res.Canonical != want {
		t.Errorf("canonical = %s\nwant        %s", res.Canonical, want)
	}
	// Text -> AST -> JSON -> AST -> text.
	text := analyze(t, eng, want)
	again := check(t, eng, decode(t, astJSON(t, text.Filter)))
	if again.Canonical != want || astJSON(t, again.Filter) != astJSON(t, text.Filter) {
		t.Errorf("JSON round trip: %s\n%s", again.Canonical, astJSON(t, again.Filter))
	}
}

func TestJSONEveryKind(t *testing.T) {
	eng := testEngine()
	text := `src.port = 80 and src.addr = 10.0.0.1 and dst.addr within (10.0.0.0/8, Accounting) and src.mac = aa:bb:cc:dd:ee:ff ` +
		`and direction = inbound and remote.as = Google and remote.as contains micro and nat.dst.addr = none ` +
		`and device = Branch and in.if = vlan20 and out.if = ether1 and internal.subnet = Cameras`
	res := analyze(t, eng, text)
	got := astJSON(t, res.Filter)
	for _, want := range []string{
		`{"num":80}`, `{"ip":"10.0.0.1"}`, `{"cidr":"10.0.0.0/8"}`, `{"label":12,"text":"Accounting"}`,
		`{"mac":"aa:bb:cc:dd:ee:ff"}`, `{"enum":"inbound"}`, `{"name":"Google"}`, `{"text":"micro"}`,
		`{"none":true}`, `{"device":2,"text":"Branch"}`, `{"iface":{"device":2,"index":5},"text":"vlan20"}`,
		`{"field":"out.if","op":"=","values":[{"name":"ether1"}]}`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("JSON lacks %s:\n%s", want, got)
		}
	}
	back := check(t, eng, decode(t, got))
	if !back.OK() || back.Canonical != res.Canonical || astJSON(t, back.Filter) != got {
		t.Errorf("round trip: %v\n%s\n%s", back.Problems, back.Canonical, res.Canonical)
	}
}

func TestJSONEmpty(t *testing.T) {
	eng := testEngine()
	res := analyze(t, eng, "")
	if got := astJSON(t, res.Filter); got != `{"v":1}` {
		t.Errorf("empty filter JSON = %s", got)
	}
	f := decode(t, `{"v":1,"expr":null}`)
	if f.Expr != nil || query.Render(f) != "" {
		t.Errorf("null expr = %+v", f)
	}
}

// Entities are stored by ID: a rename changes how a saved filter is shown,
// not what it matches; a deleted entity is an error.
func TestJSONRenameAndDelete(t *testing.T) {
	saved := `{"v":1,"expr":{"and":[` +
		`{"cmp":{"field":"src.subnet","op":"=","values":[{"label":12,"text":"Accounting"}]}},` +
		`{"cmp":{"field":"device","op":"=","values":[{"device":1,"text":"Main Router"}]}},` +
		`{"cmp":{"field":"in.if","op":"=","values":[{"iface":{"device":1,"index":2},"text":"ether2"}]}}]}}`

	src := testSources()
	labels := src.Labels.(querytest.Labels)
	labels[0].Name = "Finance"
	devices := src.Devices.(querytest.Devices)
	devices[0].Name = "Core"
	ifaces := src.Interfaces.(querytest.Interfaces)
	ifaces[1].Name = "ether2-lan"
	res := check(t, query.NewEngine(src), decode(t, saved))
	if !res.OK() || res.Canonical != "src.subnet = Finance and device = Core and in.if = ether2-lan" {
		t.Errorf("renamed: %v %s", res.Problems, res.Canonical)
	}

	src = testSources()
	src.Labels = querytest.Labels{}
	src.Devices = querytest.Devices{}
	src.Interfaces = querytest.Interfaces{}
	res = check(t, query.NewEngine(src), decode(t, saved))
	var msgs []string
	for _, p := range res.Problems {
		if p.Code != query.CodeDeletedEntity {
			t.Errorf("problem %v", p)
		}
		msgs = append(msgs, p.Message)
	}
	want := "Subnet label #12 was deleted. Remove this condition or pick another subnet label.|" +
		"Device #1 was deleted. Remove this condition or pick another device.|" +
		"Interface 2 on device #1 was deleted. Remove this condition or pick another interface."
	if got := strings.Join(msgs, "|"); got != want {
		t.Errorf("messages = %s", got)
	}
	if want := "src.subnet = #deleted label 12 and device = #deleted device 1 and in.if = #deleted interface 1/2"; res.Canonical != want {
		t.Errorf("canonical = %s", res.Canonical)
	}
	if _, problems := query.Parse(res.Canonical); len(problems) == 0 {
		t.Error("text with a deleted entity parses")
	}
	if _, err := query.NewEngine(src).Compile(context.Background(), decode(t, saved)); err == nil {
		t.Error("Compile with deleted entities succeeded")
	}
}

func TestJSONBadValues(t *testing.T) {
	eng := testEngine()
	tests := []struct {
		json, code string
	}{
		{`{"cmp":{"field":"dst.port","op":"=","values":[{"num":70000}]}}`, query.CodeOutOfRange},
		{`{"cmp":{"field":"dst.port","op":"=","values":[{"text":"x"}]}}`, query.CodeBadValue},
		{`{"cmp":{"field":"direction","op":"=","values":[{"enum":"sideways"}]}}`, query.CodeBadValue},
		{`{"cmp":{"field":"dst.port","op":"=","values":[{"num":1},{"num":2}]}}`, query.CodeListNeedsIn},
		{`{"cmp":{"field":"dst.port","op":"in","values":[]}}`, query.CodeEmptyList},
		{`{"cmp":{"field":"dst.prot","op":"=","values":[{"num":1}]}}`, query.CodeUnknownField},
		{`{"cmp":{"field":"src.addr","op":"=","values":[{"cidr":"10.0.0.0/8"}]}}`, query.CodeBadValue},
		{`{"cmp":{"field":"remote.as","op":"=","values":[{"name":"Nonexistent AS"}]}}`, query.CodeUnknownName},
		{`{"cmp":{"field":"src.country","op":">","values":[{"name":"US"}]}}`, query.CodeOperatorNotAllowed},
		{`{"cmp":{"field":"device","op":"=","values":[{"label":12,"text":"x"}]}}`, query.CodeBadValue},
	}
	for _, tt := range tests {
		t.Run(tt.json, func(t *testing.T) {
			res := check(t, eng, decode(t, `{"v":1,"expr":`+tt.json+`}`))
			if len(res.Problems) == 0 || res.Problems[0].Code != tt.code {
				t.Fatalf("problems = %v, want %s", res.Problems, tt.code)
			}
			if p := res.Problems[0]; p.Start != 0 || p.End != 0 || p.Fixes != nil {
				t.Errorf("JSON problem has a position: %v", p)
			}
		})
	}
}

func TestJSONMalformed(t *testing.T) {
	for _, s := range []string{
		`{"v":2}`,
		`{"v":1,"extra":1}`,
		`{"v":1,"expr":{}}`,
		`{"v":1,"expr":{"and":[]}}`,
		`{"v":1,"expr":{"and":[{"cmp":{"field":"a","op":"=","values":[{"num":1}]}}],"or":[]}}`,
		`{"v":1,"expr":{"cmp":{"field":"a","op":"~","values":[{"num":1}]}}}`,
		`{"v":1,"expr":{"cmp":{"field":"a","op":"=","values":[{"num":1,"name":"x"}]}}}`,
		`{"v":1,"expr":{"cmp":{"field":"a","op":"=","values":[{}]}}}`,
		`{"v":1,"expr":{"cmp":{"field":"a","op":"=","values":[{"ip":"nope"}]}}}`,
		`{"v":1,"expr":{"cmp":{"field":"a","op":"=","values":[{"mac":"nope"}]}}}`,
		`{"v":1,"expr":{"cmp":{"field":"a","op":"=","values":[{"label":1,"text":"x","name":"y"}]}}}`,
		`{"v":1} {}`,
		`[]`,
		`{"v":1,"expr":` + strings.Repeat(`{"not":`, 40) + `{"cmp":{"field":"a","op":"=","values":[{"num":1}]}}` + strings.Repeat("}", 40) + `}`,
	} {
		var f query.Filter
		if err := json.Unmarshal([]byte(s), &f); err == nil {
			t.Errorf("Unmarshal(%s) succeeded: %s", s, query.Render(&f))
		}
	}
}

// Nested groups from JSON are flattened, so they render and parse back to
// the same AST.
func TestJSONNormalizes(t *testing.T) {
	eng := testEngine()
	f := decode(t, `{"v":1,"expr":{"and":[{"and":[`+
		`{"cmp":{"field":"src.port","op":"=","values":[{"num":1}]}},`+
		`{"cmp":{"field":"src.port","op":"=","values":[{"num":2}]}}]},`+
		`{"or":[{"cmp":{"field":"src.port","op":"=","values":[{"num":3}]}}]}]}}`)
	res := check(t, eng, f)
	if res.Canonical != "src.port = 1 and src.port = 2 and src.port = 3" {
		t.Errorf("canonical = %s", res.Canonical)
	}
	checkRoundTrip(t, eng, res)
}
