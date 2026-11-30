package export

import (
	"bytes"
	"encoding/csv"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/explore"
	"github.com/jlbyh2o/Flowalyzer/internal/query"
)

func TestCell(t *testing.T) {
	for in, want := range map[string]string{
		"":                  "",
		"Main Router":       "Main Router",
		"=HYPERLINK(\"x\")": "'=HYPERLINK(\"x\")",
		"+1":                "'+1",
		"-2+3":              "'-2+3",
		"@SUM(A1)":          "'@SUM(A1)",
		"\t=1":              "'\t=1",
		"\r=1":              "'\r=1",
		"＝1":                "'＝1",
		"a=b":               "a=b",
		" =1":               " =1",
		"Ünïcode – name":    "Ünïcode – name",
		"2001:db8::1":       "2001:db8::1",
		"'already quoted":   "'already quoted",
	} {
		if got := Cell(in); got != want {
			t.Errorf("Cell(%q) = %q, want %q", in, got, want)
		}
	}
}

func parse(t *testing.T, b []byte) [][]string {
	t.Helper()
	if !bytes.HasSuffix(b, []byte("\r\n")) {
		t.Errorf("not CRLF-terminated: %q", b)
	}
	if bytes.HasPrefix(b, []byte("\xef\xbb\xbf")) {
		t.Error("has a byte order mark")
	}
	rows, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v\n%s", err, b)
	}
	return rows
}

func gv(value, name, label string) explore.GroupValue {
	return explore.GroupValue{Value: value, Name: name, Label: label}
}

func testResult() *explore.Result {
	from := time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC)
	return &explore.Result{
		From: from, To: from.Add(time.Hour), Metric: explore.MetricBPS,
		GroupBy: []explore.Dimension{{Field: "remote.as", Label: "Remote AS"}, {Field: "in.if", Label: "Input interface"}},
		Rows: []explore.Row{
			{Values: []explore.GroupValue{gv("13335", "Cloudflare, Inc.", "AS13335 Cloudflare, Inc."), gv("2", "ether2", "ether2 – LAN")},
				Bytes: 4500, Packets: 3, Flows: 2, Value: 10, Percent: 66.66666666},
			{Values: []explore.GroupValue{gv("64500", "=cmd|' /C calc'!A0", "AS64500 =cmd"), gv("0", "router", "router (the device itself)")},
				Bytes: 1000, Packets: 1, Flows: 1, Value: 2.2222222, Percent: 14.8148148},
			{Values: []explore.GroupValue{gv("", "", "Unknown AS"), gv("7", "", "ifIndex 7")},
				Bytes: 500, Packets: 1, Flows: 1, Value: 1.1111111, Percent: 7.4074074},
		},
		Other: &explore.Row{Other: true, Bytes: 750, Packets: 2, Flows: 2, Value: 1.6666667, Percent: 11.1111111},
		Total: explore.Row{Bytes: 6750, Packets: 7, Flows: 6, Value: 15, Percent: 100},
	}
}

func TestWriteSummary(t *testing.T) {
	var buf bytes.Buffer
	res := testResult()
	if err := WriteSummary(&buf, res); err != nil {
		t.Fatal(err)
	}
	got := parse(t, buf.Bytes())
	want := [][]string{
		{"rank", "remote.as", "remote.as_name", "in.if", "in.if_name", "avg_bps", "percent", "bytes", "packets", "flows"},
		{"1", "13335", "Cloudflare, Inc.", "2", "ether2 – LAN", "10", "66.6667", "4500", "3", "2"},
		{"2", "64500", "'=cmd|' /C calc'!A0", "0", "router (the device itself)", "2.222", "14.8148", "1000", "1", "1"},
		{"3", "", "Unknown AS", "7", "ifIndex 7", "1.111", "7.4074", "500", "1", "1"},
		{"Other", "", "", "", "", "1.667", "11.1111", "750", "2", "2"},
		{"Total", "", "", "", "", "15", "100", "6750", "7", "6"},
	}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("summary:\n got %q\nwant %q", got, want)
	}
	// Commas are quoted per RFC 4180.
	if !strings.Contains(buf.String(), `,"Cloudflare, Inc.",`) {
		t.Errorf("escaping: %s", buf.String())
	}

	// A count metric is exact and isn't repeated; no Other row.
	res.Metric = explore.MetricBytes
	res.Other = nil
	res.Total.Bytes = 1<<63 + 1 // Not exact as a float64.
	buf.Reset()
	if err := WriteSummary(&buf, res); err != nil {
		t.Fatal(err)
	}
	got = parse(t, buf.Bytes())
	if h := got[0]; !slices.Equal(h, []string{"rank", "remote.as", "remote.as_name", "in.if", "in.if_name", "bytes", "percent", "packets", "flows"}) {
		t.Errorf("header %q", h)
	}
	if last := got[len(got)-1]; last[0] != "Total" || last[5] != "9223372036854775809" || len(got) != 5 {
		t.Errorf("rows %q", got)
	}
	if f := SummaryFilename(res); f != "flowalyzer-top-remote.as_in.if-2026-11-30T1100Z-2026-11-30T1200Z.csv" {
		t.Errorf("filename %q", f)
	}

	// Without group-by: one Total row.
	res.GroupBy, res.Rows = nil, []explore.Row{{Bytes: 6750}}
	buf.Reset()
	if err := WriteSummary(&buf, res); err != nil {
		t.Fatal(err)
	}
	if got := parse(t, buf.Bytes()); len(got) != 2 || got[1][0] != "Total" || len(got[1]) != 5 {
		t.Errorf("total only: %q", got)
	}
	if f := SummaryFilename(res); f != "flowalyzer-total-2026-11-30T1100Z-2026-11-30T1200Z.csv" {
		t.Errorf("filename %q", f)
	}
}

func TestName(t *testing.T) {
	field := func(name string) query.Field {
		f, ok := query.LookupField(name)
		if !ok {
			t.Fatalf("no field %q", name)
		}
		return f
	}
	for _, c := range []struct {
		field string
		v     explore.GroupValue
		want  string
	}{
		{"internal.host", gv("10.0.20.15", "Accounting", "10.0.20.15 (Accounting)"), "Accounting"},
		{"internal.host", gv("10.0.20.99", "", "10.0.20.99"), ""},
		{"internal.host", gv("", "", "(none)"), "(none)"},
		{"service", gv("443", "https", "443 (https)"), "https"},
		{"remote.as", gv("64501", "", "AS64501"), ""},
		{"remote.country", gv("US", "United States", "United States (US)"), "United States"},
		{"direction", gv("outbound", "", "Outbound"), "Outbound"},
		{"device", gv("7", "", "Device #7"), ""},
		{"in.if", gv("1", "ether1", "Main Router/ether1 – ISP Uplink"), "Main Router/ether1 – ISP Uplink"},
		{"tcp.flags", gv("18", "", "SYN,ACK"), "SYN,ACK"},
		{"src.port", gv("52000", "", "52000"), ""},
	} {
		if got := Name(field(c.field), c.v); got != c.want {
			t.Errorf("Name(%s, %+v) = %q, want %q", c.field, c.v, got, c.want)
		}
	}
}

func TestRecordWriter(t *testing.T) {
	var buf bytes.Buffer
	denver, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Fatal(err)
	}
	w := NewRecordWriter(&buf, denver)
	if err := w.WriteHeader(); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 30, 12, 0, 5, 0, time.UTC)
	recs := []explore.Record{
		{
			TimeReceived: at, FlowStart: at.Add(-1500 * time.Millisecond), FlowEnd: at.Add(-time.Millisecond),
			DeviceID: 1, DeviceName: "Main Router", InIf: 1, InIfName: "ether1", OutIf: 2, OutIfName: "ether2",
			Direction: "inbound", SrcAddr: netip.MustParseAddr("203.0.113.5"), SrcPort: 443,
			DstAddr: netip.MustParseAddr("198.51.100.7"), DstPort: 40000,
			NATDstAddr: netip.MustParseAddr("10.0.20.15"), NATDstPort: 40001,
			Protocol: 6, ProtocolName: "TCP", ServicePort: 443, ServiceName: "https", TCPFlags: 0x18,
			SrcAS: 13335, SrcASName: "Cloudflare, Inc.", SrcCountry: "US", SrcCountryName: "United States",
			Bytes: 3000, Packets: 2, SamplingRate: 1,
		},
		{
			TimeReceived: at.Add(time.Second), DeviceID: 9, InIf: 0, InIfName: "router", OutIf: 3,
			Direction: "unknown", SrcAddr: netip.MustParseAddr("2001:db8::1"), DstAddr: netip.MustParseAddr("2001:db8::2"),
			Protocol: 58, ProtocolName: "IPv6-ICMP", DstAS: 64500, DstASName: "@evil", Bytes: 1, Packets: 1,
		},
	}
	for i := range recs {
		if err := w.Write(&recs[i]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	got := parse(t, buf.Bytes())
	if !slices.Equal(got[0], RecordHeader) || len(got) != 3 {
		t.Fatalf("got %q", got)
	}
	row := func(r []string) map[string]string {
		m := map[string]string{}
		for i, h := range RecordHeader {
			m[h] = r[i]
		}
		return m
	}
	r1, r2 := row(got[1]), row(got[2])
	for k, want := range map[string]string{
		"time_received": "2026-11-30T12:00:05Z", "time_received_local": "2026-11-30T05:00:05-07:00",
		"flow_start": "2026-11-30T12:00:03.500Z", "flow_end": "2026-11-30T12:00:04.999Z",
		"device_id": "1", "device_name": "Main Router", "in_if": "1", "in_if_name": "ether1", "direction": "inbound",
		"src_addr": "203.0.113.5", "dst_addr": "198.51.100.7", "nat_src_addr": "", "nat_src_port": "",
		"nat_dst_addr": "10.0.20.15", "nat_dst_port": "40001", "protocol": "6", "protocol_name": "TCP",
		"service_port": "443", "service_name": "https", "tcp_flags": "24", "src_as": "13335",
		"src_as_name": "Cloudflare, Inc.", "src_country": "US", "src_country_name": "United States",
		"dst_as": "0", "dst_as_name": "", "dst_country": "", "bytes": "3000", "packets": "2", "sampling_rate": "1",
	} {
		if r1[k] != want {
			t.Errorf("row 1 %s = %q, want %q", k, r1[k], want)
		}
	}
	for k, want := range map[string]string{
		"flow_start": "", "flow_end": "", "device_name": "", "in_if": "0", "in_if_name": "router", "out_if_name": "",
		"src_addr": "2001:db8::1", "src_port": "0", "service_port": "", "dst_as_name": "'@evil",
	} {
		if r2[k] != want {
			t.Errorf("row 2 %s = %q, want %q", k, r2[k], want)
		}
	}
	if f := RecordsFilename(at, at.Add(time.Hour)); f != "flowalyzer-flows-2026-11-30T1200Z-2026-11-30T1300Z.csv" {
		t.Errorf("filename %q", f)
	}
	if cd := ContentDisposition("flowalyzer-flows-2026-11-30T1200Z-2026-11-30T1300Z.csv"); cd != `attachment; filename=flowalyzer-flows-2026-11-30T1200Z-2026-11-30T1300Z.csv` {
		t.Errorf("Content-Disposition %q", cd)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestWriteErrors(t *testing.T) {
	if err := WriteSummary(failWriter{}, testResult()); err == nil {
		t.Error("WriteSummary: no error")
	}
	w := NewRecordWriter(failWriter{}, nil)
	_ = w.WriteHeader()
	if err := w.Flush(); err == nil {
		t.Error("Flush: no error")
	}
}
