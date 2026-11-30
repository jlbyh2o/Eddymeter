// Package export writes Explore results and flow records as CSV.
//
// Files follow RFC 4180 (comma-separated, double-quoted where needed, CRLF
// line ends) and are UTF-8 without a byte order mark. Text that comes from
// users or external data, such as device, interface, and AS names, is
// guarded against formula injection: a cell that starts with a character a
// spreadsheet would read as the start of a formula gets a leading
// apostrophe (see Cell).
//
// A summary (WriteSummary) has the rows of an Explore top-N table: for each
// group-by dimension a raw value column and a name column, then the
// metric, its share of the total, and the byte, packet, and flow counts,
// followed by the Other and Total rows. Raw records (RecordWriter) have
// one row per flow record.
package export

import (
	"encoding/csv"
	"io"
	"math"
	"mime"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/explore"
	"github.com/jlbyh2o/Flowalyzer/internal/query"
)

// ContentType is the media type of the files.
const ContentType = "text/csv; charset=utf-8"

// formulaStarts are the characters that make a spreadsheet read a cell as a
// formula (or, for tab and carriage return, that some spreadsheets strip
// before doing so), including the full-width forms some locales accept.
const formulaStarts = "=+-@\t\r＝＋－＠"

// Cell returns text for a CSV cell, with a leading apostrophe if it starts
// with a character that would make a spreadsheet read it as a formula. Use
// it for any text that isn't a number this package formatted.
func Cell(s string) string {
	if s == "" {
		return s
	}
	for _, r := range formulaStarts {
		if strings.HasPrefix(s, string(r)) {
			return "'" + s
		}
	}
	return s
}

func newWriter(w io.Writer) *csv.Writer {
	cw := csv.NewWriter(w)
	cw.UseCRLF = true
	return cw
}

func uint64Text(v uint64) string { return strconv.FormatUint(v, 10) }

// decimal formats a non-negative number with at most digits decimals.
func decimal(v float64, digits int) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return ""
	}
	p := math.Pow10(digits)
	return strconv.FormatFloat(math.Round(v*p)/p, 'f', -1, 64)
}

// metricColumn is the header of the metric column.
func metricColumn(m explore.Metric) string {
	if m == explore.MetricBPS {
		return "avg_bps"
	}
	return string(m)
}

// SummaryHeader returns the header row of a summary.
func SummaryHeader(res *explore.Result) []string {
	h := []string{"rank"}
	for _, d := range res.GroupBy {
		h = append(h, d.Field, d.Field+"_name")
	}
	h = append(h, metricColumn(res.Metric), "percent")
	for _, c := range []string{"bytes", "packets", "flows"} {
		if c != string(res.Metric) {
			h = append(h, c)
		}
	}
	return h
}

// WriteSummary writes a report's top-N table as CSV: a header, a row per
// group in the report's order, and, when the report has group-by
// dimensions, an Other row (if the report has one) and a Total row. The
// rank column is the group's position (1 for the largest), or "Other" or
// "Total". Without group-by dimensions the only row is the total.
func WriteSummary(w io.Writer, res *explore.Result) error {
	cw := newWriter(w)
	if err := cw.Write(SummaryHeader(res)); err != nil {
		return err
	}
	fields := make([]query.Field, len(res.GroupBy))
	for i, d := range res.GroupBy {
		fields[i], _ = query.LookupField(d.Field)
	}
	row := func(rank string, r *explore.Row, values bool) []string {
		out := []string{rank}
		for i := range res.GroupBy {
			if !values || i >= len(r.Values) {
				out = append(out, "", "")
				continue
			}
			v := r.Values[i]
			out = append(out, Cell(v.Value), Cell(Name(fields[i], v)))
		}
		counts := map[string]uint64{"bytes": r.Bytes, "packets": r.Packets, "flows": r.Flows}
		// The counts are exact; only the rate is a float.
		metric := decimal(r.Value, 3)
		if res.Metric != explore.MetricBPS {
			metric = uint64Text(counts[string(res.Metric)])
		}
		out = append(out, metric, decimal(r.Percent, 4))
		for _, c := range []string{"bytes", "packets", "flows"} {
			if c != string(res.Metric) {
				out = append(out, uint64Text(counts[c]))
			}
		}
		return out
	}
	if len(res.GroupBy) == 0 {
		if err := cw.Write(row("Total", &res.Total, false)); err != nil {
			return err
		}
	} else {
		for i := range res.Rows {
			if err := cw.Write(row(strconv.Itoa(i+1), &res.Rows[i], true)); err != nil {
				return err
			}
		}
		if res.Other != nil {
			if err := cw.Write(row("Other", res.Other, false)); err != nil {
				return err
			}
		}
		if err := cw.Write(row("Total", &res.Total, false)); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// Name returns the friendly name column of a group value: the name of an
// address's subnet, a port's service, an AS, a country, a protocol, a
// device, or a subnet label; the table's label of an interface (which
// names the device when there are several) or a direction or role; and
// the table's placeholder, such as "(none)" or "Unknown AS", for "no
// value". It is "" when the value has no name.
func Name(f query.Field, v explore.GroupValue) string {
	if v.Value == "" {
		return v.Label
	}
	switch f.Type {
	case query.TypeAddr, query.TypePort, query.TypeASN, query.TypeCountry, query.TypeProto,
		query.TypeDevice, query.TypeLabel:
		return v.Name
	}
	if v.Label != v.Value {
		return v.Label
	}
	return ""
}

// stamp is the time format of file names, such as 2026-11-30T1200Z.
const stamp = "2006-01-02T1504Z"

// SummaryFilename returns the file name of a summary, such as
// flowalyzer-top-remote.as-2026-11-30T1100Z-2026-11-30T1200Z.csv.
func SummaryFilename(res *explore.Result) string {
	what := "total"
	if len(res.GroupBy) > 0 {
		fields := make([]string, len(res.GroupBy))
		for i, d := range res.GroupBy {
			fields[i] = d.Field
		}
		what = "top-" + strings.Join(fields, "_")
	}
	return "flowalyzer-" + what + "-" + res.From.UTC().Format(stamp) + "-" + res.To.UTC().Format(stamp) + ".csv"
}

// RecordsFilename returns the file name of a raw export, such as
// flowalyzer-flows-2026-11-30T1100Z-2026-11-30T1200Z.csv.
func RecordsFilename(from, to time.Time) string {
	return "flowalyzer-flows-" + from.UTC().Format(stamp) + "-" + to.UTC().Format(stamp) + ".csv"
}

// ContentDisposition returns a Content-Disposition header value that
// downloads a file with the given name.
func ContentDisposition(filename string) string {
	return mime.FormatMediaType("attachment", map[string]string{"filename": filename})
}

// RecordHeader is the header row of a raw export.
var RecordHeader = []string{
	"time_received", "time_received_local", "flow_start", "flow_end",
	"device_id", "device_name", "in_if", "in_if_name", "out_if", "out_if_name", "direction",
	"src_addr", "src_port", "dst_addr", "dst_port",
	"nat_src_addr", "nat_src_port", "nat_dst_addr", "nat_dst_port",
	"protocol", "protocol_name", "service_port", "service_name", "tcp_flags",
	"src_as", "src_as_name", "dst_as", "dst_as_name",
	"src_country", "src_country_name", "dst_country", "dst_country_name",
	"bytes", "packets", "sampling_rate",
}

// RecordWriter writes flow records as CSV.
type RecordWriter struct {
	cw  *csv.Writer
	loc *time.Location
	row []string
}

// NewRecordWriter returns a RecordWriter that writes times in UTC and, in
// the time_received_local column, in loc (nil means UTC). Call WriteHeader
// first and Flush last.
func NewRecordWriter(w io.Writer, loc *time.Location) *RecordWriter {
	if loc == nil {
		loc = time.UTC
	}
	return &RecordWriter{cw: newWriter(w), loc: loc, row: make([]string, len(RecordHeader))}
}

// WriteHeader writes the header row.
func (w *RecordWriter) WriteHeader() error { return w.cw.Write(RecordHeader) }

// Write writes one record.
func (w *RecordWriter) Write(r *explore.Record) error {
	u := func(v uint64) string { return strconv.FormatUint(v, 10) }
	addr := func(a netip.Addr) string {
		if !a.IsValid() {
			return ""
		}
		return a.String()
	}
	optPort := func(p uint16) string {
		if p == 0 {
			return ""
		}
		return u(uint64(p))
	}
	msTime := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format("2006-01-02T15:04:05.000Z07:00")
	}
	x := w.row
	x[0] = r.TimeReceived.UTC().Format(time.RFC3339)
	x[1] = r.TimeReceived.In(w.loc).Format(time.RFC3339)
	x[2] = msTime(r.FlowStart)
	x[3] = msTime(r.FlowEnd)
	x[4] = u(uint64(r.DeviceID))
	x[5] = Cell(r.DeviceName)
	x[6] = u(uint64(r.InIf))
	x[7] = Cell(r.InIfName)
	x[8] = u(uint64(r.OutIf))
	x[9] = Cell(r.OutIfName)
	x[10] = Cell(r.Direction)
	x[11] = addr(r.SrcAddr)
	x[12] = u(uint64(r.SrcPort))
	x[13] = addr(r.DstAddr)
	x[14] = u(uint64(r.DstPort))
	x[15] = addr(r.NATSrcAddr)
	x[16] = optPort(r.NATSrcPort)
	x[17] = addr(r.NATDstAddr)
	x[18] = optPort(r.NATDstPort)
	x[19] = u(uint64(r.Protocol))
	x[20] = Cell(r.ProtocolName)
	x[21] = optPort(r.ServicePort)
	x[22] = Cell(r.ServiceName)
	x[23] = u(uint64(r.TCPFlags))
	x[24] = u(uint64(r.SrcAS))
	x[25] = Cell(r.SrcASName)
	x[26] = u(uint64(r.DstAS))
	x[27] = Cell(r.DstASName)
	x[28] = Cell(r.SrcCountry)
	x[29] = Cell(r.SrcCountryName)
	x[30] = Cell(r.DstCountry)
	x[31] = Cell(r.DstCountryName)
	x[32] = u(r.Bytes)
	x[33] = u(r.Packets)
	x[34] = u(uint64(r.SamplingRate))
	return w.cw.Write(x)
}

// Flush writes buffered data to the underlying writer and returns any
// error from an earlier Write or from the flush.
func (w *RecordWriter) Flush() error {
	w.cw.Flush()
	return w.cw.Error()
}
