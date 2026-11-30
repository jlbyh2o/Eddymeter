package explore_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/jlbyh2o/Flowalyzer/internal/explore"
	"github.com/jlbyh2o/Flowalyzer/internal/export"
	"github.com/jlbyh2o/Flowalyzer/internal/query"
	"github.com/jlbyh2o/Flowalyzer/internal/query/querytest"
)

// recordSources are testSources with interface names.
func recordSources() query.Sources {
	src := testSources
	src.Interfaces = querytest.Interfaces{
		{Device: 1, IfIndex: 1, Name: "ether1", Description: "ISP Uplink"},
		{Device: 1, IfIndex: 2, Name: "ether2"},
	}
	return src
}

func newRecordService(conn driver.Conn, base time.Time) *explore.Service {
	src := recordSources()
	return explore.New(explore.Options{
		Conn: conn, Engine: query.NewEngine(src), Sources: src,
		Now: func() time.Time { return base.Add(2 * time.Hour) },
	})
}

// collect runs a record query and returns the records' bytes in order.
func collect(t *testing.T, svc *explore.Service, req explore.RecordsRequest) ([]explore.Record, bool) {
	t.Helper()
	q, err := svc.Records(context.Background(), req)
	if err != nil {
		t.Fatalf("Records: %v", err)
	}
	var out []explore.Record
	n, capped, err := q.Each(context.Background(), func(r *explore.Record) error {
		out = append(out, *r)
		return nil
	})
	if err != nil || n != len(out) {
		t.Fatalf("Each: %d records, n %d, %v", len(out), n, err)
	}
	return out, capped
}

func byteList(recs []explore.Record) string {
	parts := make([]string, len(recs))
	for i, r := range recs {
		parts[i] = fmt.Sprint(r.Bytes)
	}
	return strings.Join(parts, " ")
}

func TestRecords(t *testing.T) {
	conn, base := setup(t, "", true)
	svc := newRecordService(conn, base)
	hour := explore.RecordsRequest{From: base, To: base.Add(time.Hour), Limit: 100}

	t.Run("in time order, without ignored interfaces", func(t *testing.T) {
		recs, capped := collect(t, svc, hour)
		if got, want := byteList(recs), "1000 500 3000 200 100 50"; got != want || capped {
			t.Fatalf("bytes %s (capped %v), want %s", got, capped, want)
		}
		for i := 1; i < len(recs); i++ {
			if recs[i].TimeReceived.Before(recs[i-1].TimeReceived) {
				t.Fatalf("record %d is out of order", i)
			}
		}
		in := recs[2] // Inbound through NAT.
		if !in.TimeReceived.Equal(base.Add(2*time.Minute)) || in.TimeReceived.Location() != time.UTC {
			t.Errorf("time %v", in.TimeReceived)
		}
		if in.Direction != "inbound" || in.DeviceName != "Main Router" || in.InIfName != "ether1" || in.OutIfName != "ether2" ||
			in.SrcAddr.String() != "203.0.113.5" || in.DstAddr.String() != "198.51.100.7" ||
			in.NATDstAddr.String() != "10.0.20.15" || in.NATSrcAddr.IsValid() ||
			in.SrcAS != 13335 || in.SrcASName != "Cloudflare" || in.DstASName != "" ||
			in.Protocol != 6 || in.ProtocolName != "TCP" || in.ServicePort != 443 || in.ServiceName != "HTTPS" ||
			!in.FlowStart.IsZero() {
			t.Errorf("record %+v", in)
		}
		if r := recs[4]; r.Direction != "router" || r.OutIfName != "router" || r.ProtocolName != "UDP" || r.ServiceName != "DNS" {
			t.Errorf("router record %+v", r)
		}
		if r := recs[5]; r.Direction != "unknown" || r.InIfName != "" || r.ServicePort != 0 || r.ServiceName != "" {
			t.Errorf("unknown record %+v", r)
		}
	})

	t.Run("include ignored", func(t *testing.T) {
		req := hour
		req.IncludeIgnored = true
		recs, _ := collect(t, svc, req)
		if got, want := byteList(recs), "1000 500 3000 7000 200 100 50"; got != want {
			t.Fatalf("bytes %s, want %s", got, want)
		}
		if recs[3].Direction != "ignored" {
			t.Errorf("direction %q", recs[3].Direction)
		}
	})

	t.Run("filter", func(t *testing.T) {
		req := hour
		req.Filter = filter(t, "remote.as = Cloudflare")
		if recs, _ := collect(t, svc, req); byteList(recs) != "1000 3000" {
			t.Fatalf("bytes %s", byteList(recs))
		}
	})

	t.Run("row cap", func(t *testing.T) {
		req := hour
		req.Limit = 2
		recs, capped := collect(t, svc, req)
		if byteList(recs) != "1000 500" || !capped {
			t.Fatalf("bytes %s, capped %v", byteList(recs), capped)
		}
		// Exactly as many records as the cap isn't capped.
		req.Limit = 6
		if recs, capped := collect(t, svc, req); len(recs) != 6 || capped {
			t.Fatalf("%d records, capped %v", len(recs), capped)
		}
		req.Limit = 0
		var rerr *explore.RequestError
		if _, err := svc.Records(context.Background(), req); !errors.As(err, &rerr) {
			t.Fatalf("limit 0: %v", err)
		}
	})

	t.Run("range is clamped and validated as in reports", func(t *testing.T) {
		req := hour
		req.To = base.Add(48 * time.Hour)
		q, err := svc.Records(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if from, to := q.Range(); !from.Equal(base) || !to.Equal(base.Add(2*time.Hour)) {
			t.Errorf("range %v %v", from, to)
		}
		req.To = req.From
		var rerr *explore.RequestError
		if _, err := svc.Records(context.Background(), req); !errors.As(err, &rerr) {
			t.Fatalf("empty range: %v", err)
		}
	})

	t.Run("stops on an error from the caller and on cancel", func(t *testing.T) {
		q, err := svc.Records(context.Background(), hour)
		if err != nil {
			t.Fatal(err)
		}
		stop := errors.New("disk full")
		n, _, err := q.Each(context.Background(), func(*explore.Record) error { return stop })
		if n != 0 || !errors.Is(err, stop) {
			t.Fatalf("n %d, err %v", n, err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		n, _, err = q.Each(ctx, func(*explore.Record) error {
			cancel()
			return nil
		})
		if n != 1 || !errors.Is(err, context.Canceled) {
			t.Fatalf("n %d, err %v", n, err)
		}
		// The connection still works afterward.
		if recs, _ := collect(t, svc, hour); len(recs) != 6 {
			t.Fatalf("%d records", len(recs))
		}
	})

	t.Run("CSV", func(t *testing.T) {
		q, err := svc.Records(context.Background(), hour)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		w := export.NewRecordWriter(&buf, nil)
		if err := w.WriteHeader(); err != nil {
			t.Fatal(err)
		}
		if _, _, err := q.Each(context.Background(), w.Write); err != nil {
			t.Fatal(err)
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
		rows, err := csv.NewReader(&buf).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 7 || rows[3][slices.Index(export.RecordHeader, "nat_dst_addr")] != "10.0.20.15" ||
			rows[3][slices.Index(export.RecordHeader, "time_received")] != base.Add(2*time.Minute).Format(time.RFC3339) {
			t.Fatalf("rows %q", rows)
		}
	})
}

func TestSummaryMatchesReport(t *testing.T) {
	conn, base := setup(t, "", true)
	svc := newRecordService(conn, base)
	for _, req := range []explore.Request{
		{GroupBy: []string{"internal.host", "direction"}, Limit: 2},
		{GroupBy: []string{"remote.as"}, Metric: explore.MetricBytes},
		{},
	} {
		req.From, req.To = base, base.Add(time.Hour)
		res := run(t, svc, req)
		var buf bytes.Buffer
		if err := export.WriteSummary(&buf, res); err != nil {
			t.Fatal(err)
		}
		rows, err := csv.NewReader(&buf).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		// The rows are the table's rows, then Other and Total.
		want := len(res.Rows) + 1
		if len(req.GroupBy) == 0 {
			want = 1
		} else if res.Other != nil {
			want++
		}
		if len(rows) != want+1 {
			t.Fatalf("%v: %d rows, want %d: %q", req.GroupBy, len(rows)-1, want, rows)
		}
		bytesCol := slices.Index(rows[0], "bytes")
		for i, r := range res.Rows {
			if len(req.GroupBy) == 0 {
				break
			}
			got := rows[i+1]
			for d, v := range r.Values {
				if got[1+2*d] != v.Value {
					t.Errorf("%v row %d dim %d = %q, want %q", req.GroupBy, i, d, got[1+2*d], v.Value)
				}
			}
			if got[bytesCol] != fmt.Sprint(r.Bytes) {
				t.Errorf("%v row %d bytes %s, want %d", req.GroupBy, i, got[bytesCol], r.Bytes)
			}
		}
		if last := rows[len(rows)-1]; last[0] != "Total" || last[bytesCol] != fmt.Sprint(res.Total.Bytes) {
			t.Errorf("%v total %q", req.GroupBy, last)
		}
	}
}

func TestRecordsWithoutDictionaries(t *testing.T) {
	conn, base := setup(t, "_nodict", false)
	svc := newRecordService(conn, base)
	recs, _ := collect(t, svc, explore.RecordsRequest{From: base, To: base.Add(time.Hour), Limit: 100})
	if len(recs) != 7 {
		t.Fatalf("%d records", len(recs))
	}
	var dirs []string
	for _, r := range recs {
		dirs = append(dirs, r.Direction)
	}
	if got := strings.Join(dirs, " "); got != "unknown unknown unknown unknown unknown router unknown" {
		t.Errorf("directions %s", got)
	}
}
