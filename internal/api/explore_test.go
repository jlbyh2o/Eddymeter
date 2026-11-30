package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/explore"
	"github.com/jlbyh2o/Flowalyzer/internal/query"
	"github.com/jlbyh2o/Flowalyzer/internal/query/querytest"
)

// fakeReporter records report requests and returns a fixed result or error.
type fakeReporter struct {
	got explore.Request
	err error
}

func (f *fakeReporter) Run(_ context.Context, req explore.Request) (*explore.Result, error) {
	f.got = req
	if f.err != nil {
		return nil, f.err
	}
	return &explore.Result{From: req.From, To: req.To, Metric: explore.MetricBPS, Rows: []explore.Row{}}, nil
}

func exploreClients(t *testing.T) (viewer, anon *client, rep *fakeReporter) {
	t.Helper()
	eng := query.NewEngine(query.Sources{
		ASNames: querytest.ASNames{13335: "Cloudflare"},
		Devices: querytest.Devices{{ID: 1, Name: "Main Router", Addr: netip.MustParseAddr("192.0.2.1")}},
		Labels:  querytest.Labels{{ID: 12, Name: "Guest WiFi", Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.50.0/24")}}},
	})
	rep = &fakeReporter{}
	h, _ := newTestHandlerWithAuth(nil, WithFilter(slog.New(slog.DiscardHandler), eng), WithExplore(slog.New(slog.DiscardHandler), eng, rep))
	admin := &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer = &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	return viewer, &client{t: t, h: h}, rep
}

type parseJSON struct {
	AST       json.RawMessage     `json:"ast"`
	Canonical string              `json:"canonical"`
	Builder   []query.BuilderItem `json:"builder"`
	Problems  []query.Problem     `json:"problems"`
	Fields    []string            `json:"fields_used"`
	NeedsRaw  bool                `json:"needs_raw"`
	Valid     bool                `json:"valid"`
}

func TestFilterAndExploreRequireSignIn(t *testing.T) {
	_, anon, _ := exploreClients(t)
	for _, r := range [][3]string{
		{http.MethodGet, "/api/filter/fields", ""},
		{http.MethodPost, "/api/filter/parse", `{"text":""}`},
		{http.MethodPost, "/api/filter/render", `{"ast":null}`},
		{http.MethodGet, "/api/filter/values?field=service", ""},
		{http.MethodPost, "/api/filter/complete", `{"text":"","cursor":0}`},
		{http.MethodPost, "/api/explore/query", `{"range":"1h"}`},
	} {
		expectStatus(t, anon.do(r[0], r[1], r[2]), http.StatusUnauthorized)
	}
}

func TestFilterAPI(t *testing.T) {
	viewer, _, _ := exploreClients(t)

	fields := decode[fieldsResponse](t, viewer.do(http.MethodGet, "/api/filter/fields", ""))
	if len(fields.Fields) < 40 || fields.Fields[0].Name != "direction" || fields.Operators["not in"] != "is not one of" {
		t.Errorf("fields %d, first %+v", len(fields.Fields), fields.Fields[0])
	}

	// Text -> AST, canonical text, and builder.
	rec := viewer.do(http.MethodPost, "/api/filter/parse",
		`{"text":"SRC.SUBNET = 'guest wifi' and not Dst.Port in (443,80) or remote.as = cloudflare"}`)
	expectStatus(t, rec, http.StatusOK)
	p := decode[parseJSON](t, rec)
	if want := `(src.subnet = "Guest WiFi" and not dst.port in (443, 80)) or remote.as = Cloudflare`; p.Canonical != want || !p.Valid {
		t.Fatalf("canonical %q (valid %v), want %q", p.Canonical, p.Valid, want)
	}
	if len(p.Builder) != 1 || p.Builder[0].Kind != query.ItemText || !p.NeedsRaw || len(p.Fields) != 3 {
		t.Errorf("parse %+v", p)
	}
	if !strings.Contains(string(p.AST), `"label":12`) {
		t.Errorf("AST %s", p.AST)
	}

	// AST -> canonical text and builder.
	rec = viewer.do(http.MethodPost, "/api/filter/render", `{"ast":`+string(p.AST)+`}`)
	expectStatus(t, rec, http.StatusOK)
	if r := decode[parseJSON](t, rec); r.Canonical != p.Canonical || !r.Valid {
		t.Errorf("render %+v", r)
	}
	rec = viewer.do(http.MethodPost, "/api/filter/render", `{"ast":{"v":1,"expr":{"and":[{"cmp":{"field":"device","op":"=","values":[{"device":1,"text":"Old"}]}},{"cmp":{"field":"service","op":"=","values":[{"num":443}]}}]}}}`)
	if r := decode[parseJSON](t, rec); r.Canonical != `device = "Main Router" and service = 443` || len(r.Builder) != 2 {
		t.Errorf("render %+v", r)
	}
	expectStatus(t, viewer.do(http.MethodPost, "/api/filter/render", `{"ast":{"v":9}}`), http.StatusBadRequest)
	expectStatus(t, viewer.do(http.MethodPost, "/api/filter/render", `{"ast":null}`), http.StatusOK)

	// Problems carry positions; a filter with errors has no AST.
	rec = viewer.do(http.MethodPost, "/api/filter/parse", `{"text":"remote.as = Clodflare and src.port = 70000"}`)
	p = decode[parseJSON](t, rec)
	if p.Valid || string(p.AST) != "null" || len(p.Problems) != 2 {
		t.Fatalf("parse %+v", p)
	}
	if pr := p.Problems[0]; pr.Code != query.CodeUnknownName || pr.Start != 12 || pr.End != 21 || len(pr.Fixes) != 1 {
		t.Errorf("problem %+v", pr)
	}
	p = decode[parseJSON](t, viewer.do(http.MethodPost, "/api/filter/parse", `{"text":"src.port = 80 dst.port"}`))
	if p.Valid || p.Problems[0].Code != query.CodeMissingAnd || p.Builder != nil {
		t.Errorf("syntax error %+v", p)
	}
	expectStatus(t, viewer.do(http.MethodPost, "/api/filter/parse", `{"text":1}`), http.StatusBadRequest)

	// Suggestions.
	vals := decode[valuesResponse](t, viewer.do(http.MethodGet, "/api/filter/values?field=src.subnet&q=gue", ""))
	if len(vals.Values) != 1 || vals.Values[0].Insert != `"Guest WiFi"` {
		t.Errorf("values %+v", vals)
	}
	vals = decode[valuesResponse](t, viewer.do(http.MethodGet, "/api/filter/values?field=remote.as&q=cloud", ""))
	if len(vals.Values) != 1 || vals.Values[0].Insert != "Cloudflare" || vals.Values[0].Detail != "AS13335" {
		t.Errorf("values %+v", vals)
	}
	expectStatus(t, viewer.do(http.MethodGet, "/api/filter/values?field=nope", ""), http.StatusBadRequest)
	expectStatus(t, viewer.do(http.MethodGet, "/api/filter/values?field=service&limit=0", ""), http.StatusBadRequest)
	expectStatus(t, viewer.do(http.MethodGet, "/api/filter/values?field=service&limit=x", ""), http.StatusBadRequest)

	// Completions.
	rec = viewer.do(http.MethodPost, "/api/filter/complete", `{"text":"device = Ma","cursor":11}`)
	expectStatus(t, rec, http.StatusOK)
	c := decode[query.Completion](t, rec)
	if c.Kind != query.CompleteValue || c.Start != 9 || c.End != 11 || len(c.Items) != 1 || c.Items[0].Insert != `"Main Router"` {
		t.Errorf("completion %+v", c)
	}
	expectStatus(t, viewer.do(http.MethodPost, "/api/filter/complete", `{"text":"","cursor":0,"limit":1000}`), http.StatusBadRequest)
}

func TestExploreAPI(t *testing.T) {
	viewer, _, rep := exploreClients(t)

	before := time.Now()
	rec := viewer.do(http.MethodPost, "/api/explore/query",
		`{"range":"24h","filter":"device = 'main router'","group_by":["internal.host"],"metric":"bytes","limit":5,"include_ignored":true}`)
	expectStatus(t, rec, http.StatusOK)
	got := rep.got
	if d := got.To.Sub(got.From); d != 24*time.Hour || got.To.Before(before) {
		t.Errorf("range %v - %v", got.From, got.To)
	}
	if query.Render(got.Filter) != `device = "Main Router"` || got.Metric != explore.MetricBytes || got.Limit != 5 ||
		!got.IncludeIgnored || len(got.GroupBy) != 1 {
		t.Errorf("request %+v", got)
	}

	// An absolute range and the filter's JSON form.
	rec = viewer.do(http.MethodPost, "/api/explore/query",
		`{"from":"2026-11-01T00:00:00Z","to":"2026-11-02T00:00:00-05:00","ast":{"v":1,"expr":{"cmp":{"field":"service","op":"=","values":[{"num":443}]}}}}`)
	expectStatus(t, rec, http.StatusOK)
	if !rep.got.From.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) || !rep.got.To.Equal(time.Date(2026, 11, 2, 5, 0, 0, 0, time.UTC)) ||
		query.Render(rep.got.Filter) != "service = 443" {
		t.Errorf("request %+v", rep.got)
	}

	// Bad requests.
	for _, body := range []string{
		`{}`,
		`{"range":"1y"}`,
		`{"range":"0h"}`,
		`{"from":"2026-11-01T00:00:00Z"}`,
		`{"range":"1h","ast":{"v":2}}`,
	} {
		expectStatus(t, viewer.do(http.MethodPost, "/api/explore/query", body), http.StatusBadRequest)
	}
	rec = viewer.do(http.MethodPost, "/api/explore/query", `{"range":"1h","filter":"src.port = 70000"}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if pr := decode[problemsResponse](t, rec); len(pr.Problems) != 1 || pr.Problems[0].Code != query.CodeOutOfRange {
		t.Errorf("problems %+v", pr)
	}

	// Errors from the reporter.
	for _, c := range []struct {
		err    error
		status int
	}{
		{&explore.RequestError{Message: "bad"}, http.StatusBadRequest},
		{&query.ProblemsError{Problems: []query.Problem{{Severity: query.SeverityError, Code: "x"}}}, http.StatusBadRequest},
		{explore.ErrNamesUnavailable, http.StatusConflict},
		{explore.ErrTimeout, http.StatusUnprocessableEntity},
		{explore.ErrTooManyGroups, http.StatusUnprocessableEntity},
		{explore.ErrTooMuchMemory, http.StatusUnprocessableEntity},
		{errors.New("boom"), http.StatusInternalServerError},
	} {
		rep.err = c.err
		rec := viewer.do(http.MethodPost, "/api/explore/query", `{"range":"1h"}`)
		expectStatus(t, rec, c.status)
		if c.status == http.StatusInternalServerError && strings.Contains(rec.Body.String(), "boom") {
			t.Error("internal error details leaked")
		}
	}
}

func TestParseRange(t *testing.T) {
	for in, want := range map[string]time.Duration{"15m": 15 * time.Minute, "1h": time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour} {
		if got, ok := ParseRange(in); !ok || got != want {
			t.Errorf("ParseRange(%q) = %v %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "0m", "1w", "-1h", "1.5h", "999999d"} {
		if _, ok := ParseRange(in); ok {
			t.Errorf("ParseRange(%q) ok", in)
		}
	}
}
