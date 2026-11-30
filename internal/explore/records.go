package explore

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"

	"github.com/jlbyh2o/Flowalyzer/internal/query"
	"github.com/jlbyh2o/Flowalyzer/internal/refdata/iana"
)

// DefaultExportLimits are the limits of a raw record query when
// Options.ExportLimits is zero. Exports read far more rows than reports, so
// they get more time; sorting spills to disk past half the memory limit.
var DefaultExportLimits = Limits{
	MaxExecutionTime: 10 * time.Minute,
	MaxMemoryUsage:   DefaultLimits.MaxMemoryUsage,
}

// RecordsRequest selects flow records: a time range and a filter, as in a
// report.
type RecordsRequest struct {
	// From and To are the time range, To exclusive.
	From, To time.Time
	// Filter selects flow records; nil matches all.
	Filter *query.Filter
	// IncludeIgnored includes records on interfaces whose role is
	// "ignore".
	IncludeIgnored bool
	// Limit is the most records to return; it must be at least 1.
	Limit int
}

// Record is one flow record with its names resolved.
type Record struct {
	TimeReceived time.Time
	// FlowStart and FlowEnd are as the exporter reported them; zero if it
	// didn't.
	FlowStart, FlowEnd time.Time

	DeviceID   uint32
	DeviceName string // "" if the device isn't approved
	InIf       uint32 // ifIndex; 0 is the device itself
	InIfName   string
	OutIf      uint32
	OutIfName  string
	// Direction is the derived direction: outbound, inbound, internal,
	// router, transit, ignored, or unknown.
	Direction string

	// Addresses are IPv4 for IPv4 records. NAT addresses are invalid
	// (the zero netip.Addr) when the exporter didn't send them.
	SrcAddr, DstAddr       netip.Addr
	SrcPort, DstPort       uint16
	NATSrcAddr, NATDstAddr netip.Addr
	NATSrcPort, NATDstPort uint16

	Protocol     uint8
	ProtocolName string
	// ServicePort is the service side of the conversation (0 for none).
	ServicePort uint16
	ServiceName string
	TCPFlags    uint8

	SrcAS, DstAS           uint32
	SrcASName, DstASName   string
	SrcCountry, DstCountry string // ISO 3166-1 alpha-2, "" if unknown
	SrcCountryName         string
	DstCountryName         string
	Bytes, Packets         uint64
	SamplingRate           uint32
}

// Records is a validated raw record query, ready to stream with Each.
type Records struct {
	s     *Service
	p     *plan
	limit int
}

// Range returns the time range after clamping to the retention and to now.
func (r *Records) Range() (from, to time.Time) { return r.p.from, r.p.to }

// Notices returns notices about the query, as in Result.Notices.
func (r *Records) Notices() []Notice { return append([]Notice{}, r.p.notices...) }

// Records validates a raw record query. Errors are as for Run: a
// *RequestError, a *query.ProblemsError, or an error from ClickHouse.
func (s *Service) Records(ctx context.Context, req RecordsRequest) (*Records, error) {
	if req.Limit < 1 {
		return nil, badRequest("The row limit must be at least 1.")
	}
	p, err := s.plan(ctx, Request{From: req.From, To: req.To, Filter: req.Filter, IncludeIgnored: req.IncludeIgnored}, true)
	if err != nil {
		return nil, err
	}
	l := s.opts.ExportLimits
	p.settings = clickhouse.Settings{
		"max_execution_time":             int(math.Ceil(l.MaxExecutionTime.Seconds())),
		"max_memory_usage":               l.MaxMemoryUsage,
		"max_bytes_before_external_sort": l.MaxMemoryUsage / 2,
		"readonly":                       2,
	}
	return &Records{s: s, p: p, limit: req.Limit}, nil
}

// Each streams the records in time order to fn, at most the limit of the
// request. It reports how many records fn got, and capped is true if more
// records match than the limit. It stops at the first error from fn or the
// query, or when ctx is canceled, which cancels the query in ClickHouse.
func (r *Records) Each(ctx context.Context, fn func(*Record) error) (n int, capped bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p := r.p
	// One more row than the limit tells whether the limit was hit.
	q := "SELECT time_received, flow_start, flow_end, device_id, in_if, out_if, " + p.directOut + "," +
		" src_addr, dst_addr, src_port, dst_port, nat_src_addr, nat_dst_addr, nat_src_port, nat_dst_port," +
		" protocol, service_port, tcp_flags, src_as, dst_as, toString(src_country), toString(dst_country)," +
		" bytes, packets, sampling_rate" +
		" FROM " + r.s.opts.Table + " WHERE " + p.where +
		// Ties are broken so the same query gives the same file.
		fmt.Sprintf(" ORDER BY time_received, device_id, src_addr, dst_addr, src_port, dst_port LIMIT %d", r.limit+1)
	qctx := clickhouse.Context(ctx, clickhouse.WithParameters(p.params), clickhouse.WithSettings(p.settings))
	rows, err := r.s.opts.Conn.Query(qctx, q)
	if err != nil {
		return 0, false, r.err(ctx, err)
	}
	defer func() {
		// Canceling first keeps Close from reading the rest of the result
		// when Each stops early.
		cancel()
		_ = rows.Close()
	}()

	names := newNamer(ctx, r.s.opts.Sources, r.s.opts.IANA)
	reg := names.registry()
	countries := r.s.opts.Sources.Countries
	if countries == nil {
		countries = query.EmbeddedCountries()
	}
	asName := func(as uint32) string {
		if as == 0 || r.s.opts.Sources.ASNames == nil {
			return ""
		}
		return r.s.opts.Sources.ASNames.ASName(as)
	}
	var rec Record
	for rows.Next() {
		if n == r.limit {
			return n, true, nil
		}
		// Rows already received keep coming after a cancel.
		if err := ctx.Err(); err != nil {
			return n, false, err
		}
		rec = Record{}
		var src, dst, natSrc, natDst netip.Addr
		if err := rows.Scan(&rec.TimeReceived, &rec.FlowStart, &rec.FlowEnd, &rec.DeviceID, &rec.InIf, &rec.OutIf,
			&rec.Direction, &src, &dst, &rec.SrcPort, &rec.DstPort, &natSrc, &natDst, &rec.NATSrcPort, &rec.NATDstPort,
			&rec.Protocol, &rec.ServicePort, &rec.TCPFlags, &rec.SrcAS, &rec.DstAS, &rec.SrcCountry, &rec.DstCountry,
			&rec.Bytes, &rec.Packets, &rec.SamplingRate); err != nil {
			return n, false, err
		}
		rec.TimeReceived = rec.TimeReceived.UTC()
		rec.FlowStart, rec.FlowEnd = unixZero(rec.FlowStart), unixZero(rec.FlowEnd)
		rec.SrcAddr, rec.DstAddr = src.Unmap(), dst.Unmap()
		rec.NATSrcAddr, rec.NATDstAddr = present(natSrc), present(natDst)
		if d, ok := names.device(rec.DeviceID); ok {
			rec.DeviceName = d.Name
		}
		rec.InIfName = names.ifaceName(rec.DeviceID, rec.InIf)
		rec.OutIfName = names.ifaceName(rec.DeviceID, rec.OutIf)
		rec.ProtocolName = reg.ProtocolName(rec.Protocol)
		rec.ServiceName = serviceName(reg, rec.Protocol, rec.ServicePort)
		rec.SrcASName, rec.DstASName = asName(rec.SrcAS), asName(rec.DstAS)
		if rec.SrcCountry != "" {
			rec.SrcCountryName = countries.CountryName(rec.SrcCountry)
		}
		if rec.DstCountry != "" {
			rec.DstCountryName = countries.CountryName(rec.DstCountry)
		}
		if err := fn(&rec); err != nil {
			return n, false, err
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return n, false, r.err(ctx, err)
	}
	return n, false, nil
}

// err maps a query error, keeping cancellation by the caller as is.
func (r *Records) err(ctx context.Context, err error) error {
	if ctx.Err() != nil && errors.Is(err, context.Canceled) {
		return err
	}
	return queryError(err)
}

// unixZero turns the Unix epoch, which ClickHouse stores for a missing
// time, into the zero time, and other times into UTC.
func unixZero(t time.Time) time.Time {
	if t.Unix() == 0 && t.Nanosecond() == 0 {
		return time.Time{}
	}
	return t.UTC()
}

// present returns a NAT address as IPv4 or IPv6, or the zero Addr for "not
// present" (the unspecified address).
func present(a netip.Addr) netip.Addr {
	if !a.IsValid() || a.IsUnspecified() {
		return netip.Addr{}
	}
	return a.Unmap()
}

// serviceName names a service port: the registry's name for the record's
// protocol, else for TCP or UDP, as the report tables do.
func serviceName(reg *iana.Registry, protocol uint8, port uint16) string {
	if port == 0 {
		return ""
	}
	if name := reg.ServiceName(protocol, port); name != "" {
		return name
	}
	if name := reg.ServiceName(iana.ProtocolTCP, port); name != "" {
		return name
	}
	return reg.ServiceName(iana.ProtocolUDP, port)
}

// ifaceName returns an interface's name, "router" for ifIndex 0 (the device
// itself), or "" if it has none.
func (n *namer) ifaceName(device, ifIndex uint32) string {
	if ifIndex == 0 {
		return "router"
	}
	if f, ok := n.iface(query.IfaceRef{Device: device, IfIndex: ifIndex}); ok {
		return f.Name
	}
	return ""
}
