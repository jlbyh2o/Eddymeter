// Package flow defines the flow record that moves from the decoder through
// ingest to storage.
package flow

import (
	"net/netip"
	"time"
)

// Record is one decoded flow record.
//
// Addresses keep their natural family (IPv4 stays IPv4); storage maps IPv4
// to IPv4-mapped IPv6. An invalid (zero) netip.Addr means "not present".
type Record struct {
	// TimeReceived is when the collector received the export packet (UTC).
	TimeReceived time.Time
	// FlowStart and FlowEnd are the absolute flow start/end times (UTC),
	// already converted from exporter uptime-relative values when needed.
	FlowStart time.Time
	FlowEnd   time.Time

	// ExporterAddr is the source IP of the export packet; it identifies the device.
	ExporterAddr netip.Addr
	// ObservationDomain is the IPFIX observation domain, NetFlow v9 source ID,
	// or sFlow sub-agent ID.
	ObservationDomain uint32
	// DeviceID is set by the device gate (0 until the device is approved).
	DeviceID uint32

	InIf  uint32 // ingress ifIndex (0 = the router itself)
	OutIf uint32 // egress ifIndex (0 = the router itself)

	SrcAddr  netip.Addr
	DstAddr  netip.Addr
	SrcPort  uint16
	DstPort  uint16
	Protocol uint8
	TCPFlags uint8

	// Post-NAT addresses and ports (IPFIX IEs 225-228), when the exporter sends them.
	NATSrcAddr netip.Addr
	NATDstAddr netip.Addr
	NATSrcPort uint16
	NATDstPort uint16

	SrcVLAN uint16
	DstVLAN uint16
	SrcMAC  [6]byte // all zero when absent
	DstMAC  [6]byte

	// Enrichment filled at ingest (AS number 0 and empty country = unknown).
	SrcAS      uint32
	DstAS      uint32
	SrcCountry string // ISO 3166-1 alpha-2
	DstCountry string

	// Bytes and Packets as reported by the exporter. The decoder does NOT
	// scale them; ingest multiplies by SamplingRate before storage.
	Bytes   uint64
	Packets uint64
	// SamplingRate is 1-in-N packet sampling; 0 or 1 means unsampled.
	SamplingRate uint32

	// ServicePort is the service side of the conversation, set at ingest
	// by ServicePort: the known service port of the two, else the lower
	// one; 0 for protocols without ports. Reports group by it, and the
	// hourly rollup keeps it instead of both ports.
	ServicePort uint16
}
