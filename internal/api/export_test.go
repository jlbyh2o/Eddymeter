package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/auth"
	"github.com/jlbyh2o/Flowalyzer/internal/explore"
	"github.com/jlbyh2o/Flowalyzer/internal/query"
	"github.com/jlbyh2o/Flowalyzer/internal/query/querytest"
)

// summaryReporter returns a fixed result for any request.
type summaryReporter struct {
	got explore.Request
	res *explore.Result
	err error
}

func (f *summaryReporter) Run(_ context.Context, req explore.Request) (*explore.Result, error) {
	f.got = req
	return f.res, f.err
}

// fakeStream sends n records, or records until the request is canceled if
// n < 0, then fails with err if set.
type fakeStream struct {
	req      explore.RecordsRequest
	n        int
	err      error
	validErr error
	ended    chan error
}

func (f *fakeStream) source(_ context.Context, req explore.RecordsRequest) (RecordStream, error) {
	f.req = req
	if f.validErr != nil {
		return nil, f.validErr
	}
	return f, nil
}

func (f *fakeStream) Range() (time.Time, time.Time) { return f.req.From, f.req.To }

func (f *fakeStream) Each(ctx context.Context, fn func(*explore.Record) error) (n int, capped bool, err error) {
	defer func() {
		if f.ended != nil {
			f.ended <- err
		}
	}()
	at := f.req.From
	for i := 0; f.n < 0 || i < f.n; i++ {
		if i == f.req.Limit {
			return i, true, nil
		}
		if err := ctx.Err(); err != nil {
			return i, false, err
		}
		rec := explore.Record{
			TimeReceived: at.Add(time.Duration(i) * time.Second), DeviceID: 1, DeviceName: "=Main Router",
			SrcAddr: netip.MustParseAddr("10.0.20.15"), DstAddr: netip.MustParseAddr("203.0.113.5"), Bytes: uint64(i),
		}
		if err := fn(&rec); err != nil {
			return i, false, err
		}
	}
	if f.err != nil {
		return f.n, false, f.err
	}
	return f.n, false, nil
}

func exportClients(t *testing.T, rep Reporter, stream *fakeStream, rowCap int) (viewer, anon *client, h http.Handler) {
	t.Helper()
	eng := query.NewEngine(query.Sources{
		ASNames: querytest.ASNames{13335: "Cloudflare"},
		Devices: querytest.Devices{{ID: 1, Name: "Main Router", Addr: netip.MustParseAddr("192.0.2.1")}},
	})
	h, _ = newTestHandlerWithAuth(nil, WithExport(slog.New(slog.DiscardHandler), ExportOptions{
		Engine: eng, Reports: rep, Records: stream.source,
		RawRowCap: func() int { return rowCap },
		Location:  func() *time.Location { return time.FixedZone("UTC-7", -7*3600) },
	}))
	admin := &client{t: t, h: h}
	expectStatus(t, admin.do(http.MethodPost, "/api/setup/admin",
		`{"username":"admin","password":"`+adminPassword+`"}`), http.StatusCreated)
	expectStatus(t, admin.do(http.MethodPost, "/api/users",
		`{"username":"viewer","password":"`+viewerPassword+`","role":"viewer"}`), http.StatusCreated)
	viewer = &client{t: t, h: h}
	expectStatus(t, viewer.do(http.MethodPost, "/api/auth/login",
		`{"username":"viewer","password":"`+viewerPassword+`"}`), http.StatusOK)
	return viewer, &client{t: t, h: h}, h
}

var (
	exportFrom = time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC)
	exportTo   = exportFrom.Add(time.Hour)
)

func exportQuery(extra url.Values) string {
	q := url.Values{"from": {exportFrom.Format(time.RFC3339)}, "to": {exportTo.Format(time.RFC3339)}}
	for k, v := range extra {
		q[k] = v
	}
	return q.Encode()
}

func readCSV(t *testing.T, body []byte) [][]string {
	t.Helper()
	rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v\n%s", err, body)
	}
	return rows
}

func TestExportRequiresSignIn(t *testing.T) {
	rep := &summaryReporter{res: &explore.Result{From: exportFrom, To: exportTo, Metric: explore.MetricBPS}}
	viewer, anon, _ := exportClients(t, rep, &fakeStream{}, 10)
	for _, path := range []string{"/api/export/summary?" + exportQuery(nil), "/api/export/flows?" + exportQuery(nil)} {
		expectStatus(t, anon.do(http.MethodGet, path, ""), http.StatusUnauthorized)
		// Viewers can export.
		expectStatus(t, viewer.do(http.MethodGet, path, ""), http.StatusOK)
	}
	expectStatus(t, viewer.do(http.MethodPost, "/api/export/flows", `{}`), http.StatusMethodNotAllowed)
}

func TestExportSummary(t *testing.T) {
	res := &explore.Result{
		From: exportFrom, To: exportTo, Metric: explore.MetricBytes,
		GroupBy: []explore.Dimension{{Field: "remote.as", Label: "Remote AS"}, {Field: "direction", Label: "Direction"}},
		Rows: []explore.Row{{Values: []explore.GroupValue{
			{Value: "13335", Name: "Cloudflare", Label: "AS13335 Cloudflare"},
			{Value: "outbound", Label: "Outbound"},
		}, Bytes: 100, Packets: 2, Flows: 1, Value: 100, Percent: 80}},
		Other: &explore.Row{Other: true, Bytes: 25, Packets: 1, Flows: 1, Value: 25, Percent: 20},
		Total: explore.Row{Bytes: 125, Packets: 3, Flows: 2, Value: 125, Percent: 100},
	}
	rep := &summaryReporter{res: res}
	viewer, _, _ := exportClients(t, rep, &fakeStream{}, 10)

	rec := viewer.do(http.MethodGet, "/api/export/summary?"+exportQuery(url.Values{
		"filter": {"remote.as = cloudflare"}, "group_by": {"remote.as,direction"}, "metric": {"bytes"},
		"limit": {"5"}, "include_ignored": {"1"},
	}), "")
	expectStatus(t, rec, http.StatusOK)
	got := rep.got
	if !got.From.Equal(exportFrom) || !got.To.Equal(exportTo) || got.Metric != explore.MetricBytes || got.Limit != 5 ||
		!got.IncludeIgnored || strings.Join(got.GroupBy, ",") != "remote.as,direction" || got.Filter == nil {
		t.Errorf("request %+v", got)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/csv; charset=utf-8" {
		t.Errorf("Content-Type %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != "attachment; filename=flowalyzer-top-remote.as_direction-2026-11-30T1100Z-2026-11-30T1200Z.csv" {
		t.Errorf("Content-Disposition %q", cd)
	}
	rows := readCSV(t, rec.Body.Bytes())
	want := [][]string{
		{"rank", "remote.as", "remote.as_name", "direction", "direction_name", "bytes", "percent", "packets", "flows"},
		{"1", "13335", "Cloudflare", "outbound", "Outbound", "100", "80", "2", "1"},
		{"Other", "", "", "", "", "25", "20", "1", "1"},
		{"Total", "", "", "", "", "125", "100", "3", "2"},
	}
	if len(rows) != len(want) {
		t.Fatalf("rows %q", rows)
	}
	for i := range want {
		if strings.Join(rows[i], "|") != strings.Join(want[i], "|") {
			t.Errorf("row %d %q, want %q", i, rows[i], want[i])
		}
	}

	// HEAD checks the request without running the report.
	rep.got = explore.Request{}
	rec = viewer.do(http.MethodHead, "/api/export/summary?"+exportQuery(url.Values{"group_by": {"direction"}}), "")
	expectStatus(t, rec, http.StatusOK)
	if rep.got.GroupBy != nil || rec.Body.Len() != 0 {
		t.Errorf("HEAD ran the report: %+v", rep.got)
	}
	expectStatus(t, viewer.do(http.MethodHead, "/api/export/summary?"+exportQuery(url.Values{"filter": {"src.port = 70000"}}), ""), http.StatusBadRequest)

	// Repeated group_by parameters work too.
	expectStatus(t, viewer.do(http.MethodGet, "/api/export/summary?"+exportQuery(url.Values{"group_by": {"remote.as", "direction"}}), ""), http.StatusOK)
	if strings.Join(rep.got.GroupBy, ",") != "remote.as,direction" {
		t.Errorf("group by %q", rep.got.GroupBy)
	}
	// A relative range.
	expectStatus(t, viewer.do(http.MethodGet, "/api/export/summary?range=24h", ""), http.StatusOK)
	if d := rep.got.To.Sub(rep.got.From); d != 24*time.Hour {
		t.Errorf("range %v", d)
	}
}

func TestExportBadRequests(t *testing.T) {
	rep := &summaryReporter{err: &explore.RequestError{Message: "Group by at most 4 dimensions."}}
	stream := &fakeStream{validErr: explore.ErrNamesUnavailable}
	viewer, _, _ := exportClients(t, rep, stream, 10)
	for _, c := range []struct {
		path string
		code int
		msg  string
	}{
		{"/api/export/summary", http.StatusBadRequest, "set range"},
		{"/api/export/summary?range=1y", http.StatusBadRequest, "range must be"},
		{"/api/export/summary?from=yesterday&to=now", http.StatusBadRequest, "RFC 3339"},
		{"/api/export/summary?" + exportQuery(url.Values{"limit": {"ten"}}), http.StatusBadRequest, "limit must"},
		{"/api/export/summary?" + exportQuery(url.Values{"include_ignored": {"yes"}}), http.StatusBadRequest, "include_ignored"},
		{"/api/export/summary?" + exportQuery(url.Values{"filter": {"remote.as = Clodflare"}}), http.StatusBadRequest, "the filter has errors"},
		{"/api/export/summary?" + exportQuery(nil), http.StatusBadRequest, "at most 4"},
		{"/api/export/flows?" + exportQuery(url.Values{"filter": {"src.port = 70000"}}), http.StatusBadRequest, "the filter has errors"},
		{"/api/export/flows?" + exportQuery(nil), http.StatusConflict, "interface roles"},
	} {
		rec := viewer.do(http.MethodGet, c.path, "")
		expectStatus(t, rec, c.code)
		if !strings.Contains(rec.Body.String(), c.msg) || rec.Header().Get("Content-Disposition") != "" {
			t.Errorf("%s: %s", c.path, rec.Body.String())
		}
	}
}

func TestExportFlows(t *testing.T) {
	stream := &fakeStream{n: 5}
	viewer, _, _ := exportClients(t, &summaryReporter{}, stream, 3)

	rec := viewer.do(http.MethodGet, "/api/export/flows?"+exportQuery(url.Values{
		"filter": {"device = \"Main Router\""}, "include_ignored": {"true"}, "group_by": {"remote.as"},
	}), "")
	expectStatus(t, rec, http.StatusOK)
	if r := stream.req; r.Limit != 3 || !r.IncludeIgnored || r.Filter == nil || !r.From.Equal(exportFrom) {
		t.Errorf("request %+v", r)
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != "attachment; filename=flowalyzer-flows-2026-11-30T1100Z-2026-11-30T1200Z.csv" {
		t.Errorf("Content-Disposition %q", cd)
	}
	if v := rec.Header().Get("X-Flowalyzer-Row-Cap"); v != "3" {
		t.Errorf("row cap header %q", v)
	}
	rows := readCSV(t, rec.Body.Bytes())
	if len(rows) != 4 || rows[0][0] != "time_received" || rows[1][1] != "2026-11-30T04:00:00-07:00" || rows[3][5] != "'=Main Router" {
		t.Errorf("rows %q", rows)
	}
	tr := rec.Result().Trailer
	if tr.Get("X-Flowalyzer-Rows") != "3" || tr.Get("X-Flowalyzer-Capped") != "true" {
		t.Errorf("trailers %v", tr)
	}

	// Under the cap.
	stream.n = 2
	rec = viewer.do(http.MethodGet, "/api/export/flows?"+exportQuery(nil), "")
	if tr := rec.Result().Trailer; tr.Get("X-Flowalyzer-Rows") != "2" || tr.Get("X-Flowalyzer-Capped") != "false" {
		t.Errorf("trailers %v", tr)
	}

	// No records: just the header.
	stream.n = 0
	rec = viewer.do(http.MethodGet, "/api/export/flows?"+exportQuery(nil), "")
	if rows := readCSV(t, rec.Body.Bytes()); len(rows) != 1 {
		t.Errorf("rows %q", rows)
	}

	// HEAD doesn't run the query.
	stream.n = -1
	rec = viewer.do(http.MethodHead, "/api/export/flows?"+exportQuery(nil), "")
	expectStatus(t, rec, http.StatusOK)
	if rec.Body.Len() != 0 {
		t.Errorf("HEAD body %d bytes", rec.Body.Len())
	}

	// An error before anything was sent is a normal error response.
	stream.n, stream.err = 1, explore.ErrTimeout
	rec = viewer.do(http.MethodGet, "/api/export/flows?"+exportQuery(nil), "")
	expectStatus(t, rec, http.StatusUnprocessableEntity)
	if rec.Header().Get("Content-Disposition") != "" || rec.Header().Get("Trailer") != "" ||
		!strings.Contains(rec.Body.String(), "the export took too long") {
		t.Errorf("headers %v body %s", rec.Header(), rec.Body.String())
	}
}

// newExportRequest returns a request for path on a test server for h, with
// the viewer's session cookie.
func newExportRequest(ctx context.Context, t *testing.T, h http.Handler, viewer *client, path string) (*http.Client, *http.Request) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: viewer.session})
	return srv.Client(), req
}

func TestExportFlowsFailsMidStream(t *testing.T) {
	// Enough records to fill the buffers, so the response has started.
	stream := &fakeStream{n: 5000, err: errors.New("connection to ClickHouse lost")}
	viewer, _, h := exportClients(t, &summaryReporter{}, stream, 100_000)
	hc, req := newExportRequest(context.Background(), t, h, viewer, "/api/export/flows?"+exportQuery(nil))
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if _, err := io.ReadAll(resp.Body); err == nil {
		t.Error("the download ended without an error")
	}
}

func TestExportFlowsClientGoesAway(t *testing.T) {
	stream := &fakeStream{n: -1, ended: make(chan error, 1)}
	viewer, _, h := exportClients(t, &summaryReporter{}, stream, 100_000_000)
	ctx, cancel := context.WithCancel(context.Background())
	hc, req := newExportRequest(ctx, t, h, viewer, "/api/export/flows?"+exportQuery(nil))
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if _, err := io.ReadFull(resp.Body, make([]byte, 64<<10)); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-stream.ended:
		if err == nil {
			t.Error("the export ended without an error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the export didn't stop after the client went away")
	}
}
