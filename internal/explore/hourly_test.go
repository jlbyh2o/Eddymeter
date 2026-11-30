package explore_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/explore"
	"github.com/jlbyh2o/Flowalyzer/internal/query"
)

// rowsText describes a report's rows and totals, for comparing reports.
func rowsText(res *explore.Result) string {
	var b strings.Builder
	row := func(r explore.Row) {
		var labels []string
		for _, v := range r.Values {
			labels = append(labels, v.Label)
		}
		fmt.Fprintf(&b, "%s other=%v bytes=%d packets=%d flows=%d\n",
			strings.Join(labels, "|"), r.Other, r.Bytes, r.Packets, r.Flows)
	}
	for _, r := range res.Rows {
		row(r)
	}
	if res.Other != nil {
		row(*res.Other)
	}
	row(res.Total)
	fmt.Fprintf(&b, "unknown devices %v\n", res.UnknownDevices)
	return b.String()
}

// Reports that the rollup can answer give the same totals from hourly data
// as from raw flow records.
func TestHourlyMatchesRaw(t *testing.T) {
	conn, base := setup(t, "", true)
	svc := newService(conn, base)
	// Every test row is inside both ranges; the short one reads raw records
	// and the long one hourly totals.
	short := explore.Request{From: base.Add(-time.Hour), To: base.Add(2 * time.Hour), Metric: explore.MetricBytes}
	long := short
	long.From = base.Add(-72 * time.Hour)

	for _, c := range []struct {
		filter  string
		groupBy []string
	}{
		{"", nil},
		{"", []string{"direction"}},
		{"direction in (outbound, inbound)", []string{"internal.host"}},
		{"", []string{"remote.host", "service"}},
		{`remote.as = "Cloudflare"`, []string{"remote.as", "remote.country", "direction"}},
		{"internal.subnet = Accounting", []string{"internal.subnet", "protocol"}},
		{"", []string{"in.if", "out.role", "device"}},
		{"addr within 10.0.0.0/8", []string{"src.addr", "dst.subnet"}},
		{"not src.subnet = Office", []string{"ip.version", "src.vlan"}},
		{"nat.dst.addr != none", []string{"nat.dst.addr", "nat.src.addr"}},
		{"in.role = lan or if = 1", []string{"out.if", "in.role"}},
		{"src.as = 0 and dst.country = none", []string{"dst.as", "src.country"}},
	} {
		for _, ignored := range []bool{false, true} {
			name := fmt.Sprintf("%s by %v, ignored %v", c.filter, c.groupBy, ignored)
			t.Run(name, func(t *testing.T) {
				reqs := []explore.Request{short, long}
				var got []*explore.Result
				for _, req := range reqs {
					req.GroupBy, req.IncludeIgnored, req.Limit = c.groupBy, ignored, 3
					if c.filter != "" {
						req.Filter = filter(t, c.filter)
					}
					got = append(got, run(t, svc, req))
				}
				raw, hourly := got[0], got[1]
				if raw.Resolution != explore.ResolutionRaw || hourly.Resolution != explore.ResolutionHourly {
					t.Fatalf("resolutions %s, %s", raw.Resolution, hourly.Resolution)
				}
				if a, b := rowsText(raw), rowsText(hourly); a != b {
					t.Fatalf("raw:\n%s\nhourly:\n%s", a, b)
				}
				if raw.Total.Bytes == 0 && c.filter == "" {
					t.Fatal("no traffic")
				}
				if s := sum(hourly.Total.Series); s != float64(hourly.Total.Bytes) {
					t.Fatalf("hourly series sums to %v, total %d", s, hourly.Total.Bytes)
				}
			})
		}
	}
}

func TestResolution(t *testing.T) {
	conn, base := setup(t, "", true)
	now := base.Add(2 * time.Hour)
	svc := newService(conn, base)
	long := explore.Request{From: base.Add(-72 * time.Hour), To: now, Metric: explore.MetricBytes}

	t.Run("long ranges read hourly totals in hourly buckets", func(t *testing.T) {
		res := run(t, svc, long)
		if res.Resolution != explore.ResolutionHourly || res.Step != 3600 || len(res.Times) != 74 ||
			res.Times[0] != long.From.UnixMilli() {
			t.Fatalf("resolution %s, step %d, %d times", res.Resolution, res.Step, len(res.Times))
		}
		if res.Total.Series[72] != totalCounted {
			t.Fatalf("hour of base = %v, want %d", res.Total.Series[72], totalCounted)
		}
	})

	t.Run("up to two days read raw records", func(t *testing.T) {
		req := long
		req.From = now.Add(-explore.RollupAfter)
		if res := run(t, svc, req); res.Resolution != explore.ResolutionRaw || res.Step >= 3600 {
			t.Fatalf("resolution %s, step %d", res.Resolution, res.Step)
		}
	})

	t.Run("hourly ranges cover whole hours", func(t *testing.T) {
		req := long
		req.From, req.To = long.From.Add(30*time.Minute), base.Add(30*time.Minute)
		res := run(t, svc, req)
		if res.Resolution != explore.ResolutionHourly || !res.From.Equal(long.From) || !res.To.Equal(base.Add(time.Hour)) {
			t.Fatalf("resolution %s, range %v - %v", res.Resolution, res.From, res.To)
		}
		// Everything up to base+1h, including the record a second before
		// base, but not the one at base+1h.
		if want := uint64(totalCounted + 99999); res.Total.Bytes != want {
			t.Fatalf("total %d, want %d", res.Total.Bytes, want)
		}
	})

	t.Run("fields the rollup lacks fall back to raw records", func(t *testing.T) {
		for _, req := range []explore.Request{
			{GroupBy: []string{"src.port"}},
			{Filter: filter(t, "dst.port = 443")},
			{Filter: filter(t, "direction = outbound and port = 443")},
			{Filter: filter(t, "tcp.flags contains syn")},
			{Filter: filter(t, "bytes > 100")},
			{Filter: filter(t, "src.mac = 00:11:22:33:44:55")},
		} {
			req.From, req.To, req.Metric = long.From, long.To, long.Metric
			res := run(t, svc, req)
			clamped := slices.ContainsFunc(res.Notices, func(n explore.Notice) bool { return n.Code == explore.NoticeRangeClamped })
			if res.Resolution != explore.ResolutionRaw || res.Step != 15*60 || clamped {
				t.Errorf("%v %v: resolution %s, step %d, notices %v", req.GroupBy, query.Render(req.Filter), res.Resolution, res.Step, res.Notices)
			}
		}
	})

	t.Run("raw export never reads hourly totals", func(t *testing.T) {
		recs, err := svc.Records(context.Background(), explore.RecordsRequest{
			From: long.From.Add(30 * time.Minute), To: now, Limit: 100, IncludeIgnored: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if from, _ := recs.Range(); !from.Equal(long.From.Add(30 * time.Minute)) {
			t.Fatalf("from %v", from)
		}
		n, _, err := recs.Each(context.Background(), func(*explore.Record) error { return nil })
		if err != nil || n != len(testRows) {
			t.Fatalf("%d records, %v", n, err)
		}
	})

	t.Run("recent ranges past raw retention read hourly totals", func(t *testing.T) {
		later := explore.New(explore.Options{
			Conn: conn, Engine: query.NewEngine(testSources), Sources: testSources,
			Now:           func() time.Time { return base.Add(30 * time.Hour) },
			RetentionDays: func(context.Context) (int, error) { return 1, nil },
		})
		req := explore.Request{From: base, To: base.Add(2 * time.Hour), Metric: explore.MetricBytes, GroupBy: []string{"direction"}}
		res := run(t, later, req)
		want := run(t, svc, req)
		if res.Resolution != explore.ResolutionHourly || want.Resolution != explore.ResolutionRaw {
			t.Fatalf("resolutions %s, %s", res.Resolution, want.Resolution)
		}
		if a, b := rowsText(want), rowsText(res); a != b {
			t.Fatalf("raw:\n%s\nhourly:\n%s", a, b)
		}

		req.GroupBy = []string{"src.port"}
		_, err := later.Run(context.Background(), req)
		var rerr *explore.RequestError
		if !errors.As(err, &rerr) || !strings.Contains(rerr.Message, "Source port") {
			t.Fatalf("err = %v, want a RequestError naming the field", err)
		}
	})

	t.Run("hourly retention bounds the range", func(t *testing.T) {
		short := explore.New(explore.Options{
			Conn: conn, Engine: query.NewEngine(testSources), Sources: testSources,
			Now:                 func() time.Time { return now.Add(-30 * time.Minute) },
			HourlyRetentionDays: func(context.Context) (int, error) { return 3, nil },
		})
		req := long
		req.From = base.Add(-10 * 24 * time.Hour)
		res := run(t, short, req)
		codes := []string{}
		for _, n := range res.Notices {
			codes = append(codes, n.Code)
		}
		// The oldest whole hour within the retention.
		if res.Resolution != explore.ResolutionHourly || !res.From.Equal(now.Add(-72*time.Hour)) ||
			!slices.Contains(codes, explore.NoticeRangeClamped) {
			t.Fatalf("resolution %s, from %v, notices %v", res.Resolution, res.From, res.Notices)
		}
		req.From, req.To = base.Add(-10*24*time.Hour), base.Add(-5*24*time.Hour)
		if _, err := short.Run(context.Background(), req); err == nil {
			t.Fatal("a range older than the hourly retention was accepted")
		}
	})
}

// The rollup table has exactly the columns the catalog's Rollup flags
// assume, plus its time column and counts.
func TestHourlyColumns(t *testing.T) {
	conn, _ := setup(t, "", false)
	rows, err := conn.Query(context.Background(),
		"SELECT name FROM system.columns WHERE database = currentDatabase() AND table = 'flows_hourly' ORDER BY position")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		got = append(got, n)
	}
	want := append(append([]string{"hour"}, query.HourlyColumns()...), "bytes", "packets", "flows")
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("flows_hourly columns %v, want %v", got, want)
	}
}
