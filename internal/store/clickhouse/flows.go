package clickhouse

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// OpenConn opens a native-protocol connection to ClickHouse and verifies it.
// Bulk inserts use it instead of the database/sql handle from Open because
// the native API sends whole columns without converting every value.
func OpenConn(ctx context.Context, url string) (driver.Conn, error) {
	opts, err := clickhouse.ParseDSN(url)
	if err != nil {
		return nil, fmt.Errorf("parse ClickHouse URL: %w", err)
	}
	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("connect to ClickHouse: %w", err)
	}
	if err := conn.Ping(ctx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("connect to ClickHouse: %w", err)
	}
	return conn, nil
}

// FlowInserter writes flow records to the flows table.
type FlowInserter struct {
	conn driver.Conn
}

// NewFlowInserter returns a FlowInserter that inserts through conn.
func NewFlowInserter(conn driver.Conn) *FlowInserter {
	return &FlowInserter{conn: conn}
}

// InsertFlows inserts records as one batch.
//
// If token is not empty, it is sent as the insert deduplication token:
// retrying a failed insert with the same token never stores the records
// twice, even if the failed attempt reached the table. With an empty token,
// every insert is stored.
//
// Records are stored as given; in particular, bytes and packets are not
// scaled by the sampling rate. A missing or out-of-range TimeReceived is
// replaced with the current time, and a missing or out-of-range FlowStart or
// FlowEnd with TimeReceived.
func (i *FlowInserter) InsertFlows(ctx context.Context, token string, records []flow.Record) error {
	if len(records) == 0 {
		return nil
	}
	if token == "" {
		// Without a token, the table deduplicates by content and would
		// silently skip a batch identical to a recent one.
		token = uniqueToken()
	}
	ctx = clickhouse.Context(ctx, clickhouse.WithSettings(clickhouse.Settings{
		"insert_deduplication_token": token,
	}))

	batch, err := i.conn.PrepareBatch(ctx, insertFlowsQuery)
	if err != nil {
		return fmt.Errorf("prepare flow insert: %w", err)
	}
	defer func() { _ = batch.Close() }()

	now := time.Now().UTC()
	for idx, c := range flowColumns {
		if err := batch.Column(idx).Append(c.values(records, now)); err != nil {
			return fmt.Errorf("add flows column %s: %w", c.name, err)
		}
	}
	if err := batch.Send(); err != nil {
		return fmt.Errorf("insert flows: %w", err)
	}
	return nil
}

// uniqueToken returns a random deduplication token.
func uniqueToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// flowColumn maps a flows table column to the record field it stores.
type flowColumn struct {
	name string
	// values returns the column's values for records as a typed slice. now
	// replaces a missing receive time.
	values func(records []flow.Record, now time.Time) any
}

// flowColumns lists the columns InsertFlows writes, in insert order.
var flowColumns = []flowColumn{
	{"time_received", func(rs []flow.Record, now time.Time) any {
		return column(rs, func(r *flow.Record) time.Time { return timeReceived(r, now) })
	}},
	{"flow_start", func(rs []flow.Record, now time.Time) any {
		return column(rs, func(r *flow.Record) time.Time { return orTime(r.FlowStart, timeReceived(r, now)) })
	}},
	{"flow_end", func(rs []flow.Record, now time.Time) any {
		return column(rs, func(r *flow.Record) time.Time { return orTime(r.FlowEnd, timeReceived(r, now)) })
	}},
	{"exporter_addr", addrs(func(r *flow.Record) netip.Addr { return r.ExporterAddr })},
	{"observation_domain", values(func(r *flow.Record) uint32 { return r.ObservationDomain })},
	{"device_id", values(func(r *flow.Record) uint32 { return r.DeviceID })},
	{"in_if", values(func(r *flow.Record) uint32 { return r.InIf })},
	{"out_if", values(func(r *flow.Record) uint32 { return r.OutIf })},
	{"src_addr", addrs(func(r *flow.Record) netip.Addr { return r.SrcAddr })},
	{"dst_addr", addrs(func(r *flow.Record) netip.Addr { return r.DstAddr })},
	{"src_port", values(func(r *flow.Record) uint16 { return r.SrcPort })},
	{"dst_port", values(func(r *flow.Record) uint16 { return r.DstPort })},
	{"protocol", values(func(r *flow.Record) uint8 { return r.Protocol })},
	{"tcp_flags", values(func(r *flow.Record) uint8 { return r.TCPFlags })},
	{"nat_src_addr", addrs(func(r *flow.Record) netip.Addr { return r.NATSrcAddr })},
	{"nat_dst_addr", addrs(func(r *flow.Record) netip.Addr { return r.NATDstAddr })},
	{"nat_src_port", values(func(r *flow.Record) uint16 { return r.NATSrcPort })},
	{"nat_dst_port", values(func(r *flow.Record) uint16 { return r.NATDstPort })},
	{"src_vlan", values(func(r *flow.Record) uint16 { return r.SrcVLAN })},
	{"dst_vlan", values(func(r *flow.Record) uint16 { return r.DstVLAN })},
	{"src_mac", values(func(r *flow.Record) uint64 { return macToUint64(r.SrcMAC) })},
	{"dst_mac", values(func(r *flow.Record) uint64 { return macToUint64(r.DstMAC) })},
	{"src_as", values(func(r *flow.Record) uint32 { return r.SrcAS })},
	{"dst_as", values(func(r *flow.Record) uint32 { return r.DstAS })},
	{"src_country", values(func(r *flow.Record) string { return r.SrcCountry })},
	{"dst_country", values(func(r *flow.Record) string { return r.DstCountry })},
	{"bytes", values(func(r *flow.Record) uint64 { return r.Bytes })},
	{"packets", values(func(r *flow.Record) uint64 { return r.Packets })},
	{"sampling_rate", values(func(r *flow.Record) uint32 { return r.SamplingRate })},
	{"service_port", values(func(r *flow.Record) uint16 { return r.ServicePort })},
}

var insertFlowsQuery = func() string {
	names := make([]string, len(flowColumns))
	for i, c := range flowColumns {
		names[i] = c.name
	}
	return "INSERT INTO flows (" + strings.Join(names, ", ") + ")"
}()

// column extracts one field from every record.
func column[T any](records []flow.Record, field func(*flow.Record) T) []T {
	out := make([]T, len(records))
	for i := range records {
		out[i] = field(&records[i])
	}
	return out
}

// values adapts a field accessor that doesn't need the current time.
func values[T any](field func(*flow.Record) T) func([]flow.Record, time.Time) any {
	return func(records []flow.Record, _ time.Time) any { return column(records, field) }
}

// addrs adapts an address field accessor. The IPv6 column stores IPv4
// addresses IPv4-mapped, and a missing (invalid) address as ::.
func addrs(field func(*flow.Record) netip.Addr) func([]flow.Record, time.Time) any {
	return values(func(r *flow.Record) netip.Addr { return toIPv6(field(r)) })
}

// toIPv6 converts an address to the form stored in IPv6 columns.
func toIPv6(a netip.Addr) netip.Addr {
	if !a.IsValid() {
		return netip.IPv6Unspecified()
	}
	return netip.AddrFrom16(a.As16())
}

func timeReceived(r *flow.Record, now time.Time) time.Time {
	return orTime(r.TimeReceived, now)
}

// The range of ClickHouse's DateTime type, which also bounds plausible flow
// times stored as DateTime64. The driver doesn't check it: values outside it
// would be stored wrapped around.
var (
	minTime = time.Unix(0, 0)
	maxTime = time.Date(2106, time.January, 1, 0, 0, 0, 0, time.UTC)
)

// orTime returns t, or fallback if t is missing or out of range.
func orTime(t, fallback time.Time) time.Time {
	if t.Before(minTime) || !t.Before(maxTime) {
		return fallback
	}
	return t
}

// macToUint64 packs a MAC address into the low 48 bits of an integer, the
// form ClickHouse's MACNumToString expects.
func macToUint64(mac [6]byte) uint64 {
	var v uint64
	for _, b := range mac {
		v = v<<8 | uint64(b)
	}
	return v
}
