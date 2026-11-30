package query_test

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/query"
)

func readDoc(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../docs/filter-language.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Every field of the catalog is documented.
func TestDocsListEveryField(t *testing.T) {
	doc := readDoc(t)
	for _, f := range query.Fields() {
		if !strings.Contains(doc, "`"+f.Name+"`") {
			t.Errorf("docs/filter-language.md doesn't mention `%s`", f.Name)
		}
	}
}

// Every filter in the documentation's table of examples is valid.
func TestDocsExamplesAreValid(t *testing.T) {
	doc := readDoc(t)
	eng := testEngine()
	code := regexp.MustCompile("`([^`]+)`")
	section := func(start, end string) string {
		i, j := strings.Index(doc, start), strings.Index(doc, end)
		if i < 0 || j < i {
			t.Fatalf("sections %q and %q not found", start, end)
		}
		return doc[i:j]
	}
	n := 0
	for line := range strings.SplitSeq(section("## Quick examples", "## Syntax"), "\n") {
		cells := strings.Split(line, "|")
		if len(cells) != 4 || !strings.Contains(cells[2], "`") {
			continue
		}
		for _, m := range code.FindAllStringSubmatch(cells[2], -1) {
			n++
			res := analyze(t, eng, m[1])
			checkRoundTrip(t, eng, res)
			if _, err := eng.Compile(context.Background(), res.Filter); err != nil {
				t.Errorf("Compile(%q): %v", m[1], err)
			}
		}
	}
	if n < 20 {
		t.Errorf("found only %d examples", n)
	}
}
