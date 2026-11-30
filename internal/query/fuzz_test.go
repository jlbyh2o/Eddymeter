package query

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"unicode/utf16"
)

// stripSpans returns a copy of e without source positions.
func stripSpans(e Expr) Expr {
	switch e := e.(type) {
	case *And:
		out := &And{}
		for _, t := range e.Terms {
			out.Terms = append(out.Terms, stripSpans(t))
		}
		return out
	case *Or:
		out := &Or{}
		for _, t := range e.Terms {
			out.Terms = append(out.Terms, stripSpans(t))
		}
		return out
	case *Not:
		return &Not{X: stripSpans(e.X)}
	case *Cmp:
		c := &Cmp{Field: e.Field, Op: e.Op}
		for _, v := range e.Values {
			v.Span = Span{}
			c.Values = append(c.Values, v)
		}
		return c
	}
	return e
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"", "src.port = 80", `a = "x\"y" and (b in (1, 'two',) or not c contains none)`,
		"src.addr within (10.0.0.0/8, Accounting)", "x not within y", "a == 1", `"unterminated`,
		"direction in (outbound, inbound) and internal.subnet != \"Guest WiFi\"", "tcp.flags = syn+ack",
		"bytes > 500M", "in.if = router", "remote.country in (\"Russia\", Iran)", "((((a = 1))))", "not not a = 1",
		"src.mac = aabb.ccdd.eeff", "src.addr = ::ffff:10.0.0.1", "src.addr within 10.0.0.5/24",
	} {
		f.Add(s)
	}
	eng := NewEngine(Sources{})
	f.Fuzz(func(t *testing.T, text string) {
		units := len(utf16.Encode([]rune(text)))
		ast, problems := Parse(text)
		if ast == nil {
			if len(problems) != 1 {
				t.Fatalf("Parse(%q) failed with %d problems", text, len(problems))
			}
			p := problems[0]
			if p.Start < 0 || p.End < p.Start || p.End > units {
				t.Fatalf("Parse(%q): bad span %v", text, p)
			}
		} else {
			rendered := Render(ast)
			again, problems := Parse(rendered)
			if again == nil {
				t.Fatalf("Parse(Render(Parse(%q))) = %q: %v", text, rendered, problems)
			}
			if r2 := Render(again); r2 != rendered {
				t.Fatalf("render not stable: %q -> %q -> %q", text, rendered, r2)
			}
			if !reflect.DeepEqual(stripSpans(normalizeOrNil(ast.Expr)), stripSpans(normalizeOrNil(again.Expr))) {
				t.Fatalf("round trip changed the AST: %q -> %q", text, rendered)
			}
		}

		res, err := eng.Analyze(context.Background(), text)
		if err != nil {
			t.Fatalf("Analyze(%q): %v", text, err)
		}
		for _, p := range res.Problems {
			if p.Start < 0 || p.End < p.Start || p.End > units {
				t.Fatalf("Analyze(%q): bad span %v", text, p)
			}
		}
		if !res.OK() {
			return
		}
		res2, err := eng.Analyze(context.Background(), res.Canonical)
		if err != nil || !res2.OK() || res2.Canonical != res.Canonical {
			t.Fatalf("canonical %q of %q doesn't round-trip: %v", res.Canonical, text, res2.Problems)
		}
		j1, err1 := json.Marshal(res.Filter)
		j2, err2 := json.Marshal(res2.Filter)
		if err1 != nil || err2 != nil || string(j1) != string(j2) {
			t.Fatalf("JSON differs for %q: %s %s %v %v", text, j1, j2, err1, err2)
		}
		var decoded Filter
		if err := json.Unmarshal(j1, &decoded); err != nil {
			t.Fatalf("Unmarshal(%s): %v", j1, err)
		}
		if _, err := eng.Compile(context.Background(), &decoded); err != nil {
			t.Fatalf("Compile(%q): %v", text, err)
		}
	})
}

func normalizeOrNil(e Expr) Expr {
	if e == nil {
		return nil
	}
	return normalize(e)
}
