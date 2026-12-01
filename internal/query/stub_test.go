package query_test

import (
	"strings"
	"testing"

	"github.com/jlbyh2o/Eddymeter/internal/query"
)

func TestWithoutDictionaries(t *testing.T) {
	all := func(string) bool { return true }
	for _, f := range query.Fields() {
		expr, ok := query.GroupExpr(f.Name)
		if !ok {
			continue
		}
		out, _ := query.WithoutDictionaries(expr, all)
		if strings.Contains(out, "dictGet") || strings.Count(out, "(") != strings.Count(out, ")") {
			t.Errorf("%s: %s", f.Name, out)
		}
	}

	expr, _ := query.GroupExpr("internal.subnet")
	out, stubbed := query.WithoutDictionaries(expr, func(n string) bool { return n == query.DictSubnets })
	if strings.Contains(out, query.DictSubnets) || !strings.Contains(out, query.DictInterfaces) ||
		len(stubbed) != 1 || stubbed[0] != query.DictSubnets {
		t.Errorf("subnets only: %s %v", out, stubbed)
	}

	in := `if(x = 'a)b', dictGetString('dict_labels', 'name', toUInt64(f(y, '(')))) + dictGetUInt32('dict_subnets', 'label_id', z)`
	out, stubbed = query.WithoutDictionaries(in, all)
	if want := `if(x = 'a)b', '') + toUInt32(0)`; out != want {
		t.Errorf("got %s, want %s", out, want)
	}
	if strings.Join(stubbed, ",") != "dict_labels,dict_subnets" {
		t.Errorf("stubbed %v", stubbed)
	}
	if out, stubbed := query.WithoutDictionaries(in, func(string) bool { return false }); out != in || stubbed != nil {
		t.Errorf("nothing missing: %s %v", out, stubbed)
	}
	// Lookups that only derive direction from addresses are stubbed but
	// not reported; the interface roles' lookups are.
	direction, _ := query.GroupExpr("direction")
	out, stubbed = query.WithoutDictionaries(direction, all)
	if !strings.Contains(out, "toIPv6('::')") || strings.Join(stubbed, ",") != query.DictInterfaces {
		t.Errorf("direction: %s %v", out, stubbed)
	}
	if out, _ := query.WithoutDictionaries("dictGetString(", all); out != "dictGetString(" {
		t.Errorf("unbalanced: %s", out)
	}
}
