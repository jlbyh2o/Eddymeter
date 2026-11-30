// Package decode turns NetFlow v5, NetFlow v9, IPFIX, and sFlow v5 export
// packets into flow records. It uses GoFlow2's NetFlow and IPFIX decoders and
// keeps the per-exporter state those protocols need: templates, sampling
// rates and system init times announced in options data, and data sets that
// arrived before their template. sFlow needs no state; see sflow.go.
package decode

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/netsampler/goflow2/v2/decoders/netflow"
	"github.com/netsampler/goflow2/v2/decoders/netflowlegacy"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
)

// Errors returned by Session.Decode. Decode errors other than ErrUnsupported
// wrap ErrMalformed.
var (
	// ErrUnsupported means the packet is from a protocol or version that
	// isn't decoded, such as sFlow v4.
	ErrUnsupported = errors.New("unsupported export protocol")
	// ErrMalformed means the packet couldn't be decoded.
	ErrMalformed = errors.New("malformed export packet")
)

// Limits bound the memory one exporter's decoding state can use.
type Limits struct {
	// MaxTemplates is the most templates kept per exporter, across all
	// observation domains. It also bounds the number of sampling rates and
	// system init times kept from options data.
	MaxTemplates int
	// MaxPendingSets and MaxPendingBytes bound the data sets kept while
	// waiting for their template. When either is reached, the oldest set is
	// dropped.
	MaxPendingSets  int
	MaxPendingBytes int
	// MaxPendingAge is how long a data set waits for its template before it
	// is dropped.
	MaxPendingAge time.Duration
}

// DefaultLimits suit exporters on a typical business network.
var DefaultLimits = Limits{
	MaxTemplates:    512,
	MaxPendingSets:  256,
	MaxPendingBytes: 1 << 20,
	MaxPendingAge:   2 * time.Minute,
}

// Result describes the outcome of decoding one packet.
type Result struct {
	// Version is the packet's export protocol.
	Version Version
	// Records is the number of records appended, including records from
	// earlier data sets whose template arrived in this packet.
	Records int
	// TemplateMisses is the number of data sets in this packet that arrived
	// before their template. They are kept and decoded when the template
	// arrives, within the session's Limits.
	TemplateMisses int
	// RejectedTemplates is the number of templates in this packet that were
	// ignored because the exporter has MaxTemplates templates already, or
	// because their template ID is invalid (below 256).
	RejectedTemplates int
	// DroppedSets is the number of waiting data sets dropped while handling
	// this packet: they waited too long, the limits were reached, or they
	// didn't decode with the template that arrived.
	DroppedSets int
}

// pendingSet is a data set waiting for its template.
type pendingSet struct {
	key  templateKey
	data []byte
	pc   packetContext
}

// Session holds the decoding state of one exporter. It isn't safe for
// concurrent use; decode each exporter's packets in order on one goroutine,
// so templates are seen before the data that uses them whenever possible.
type Session struct {
	exporter     netip.Addr
	limits       Limits
	templates    *templateStore
	sampling     map[samplerKey]uint32
	systemInit   map[uint32]time.Time
	pending      []pendingSet
	pendingBytes int

	// Reused between packets to avoid allocations.
	nfv9  netflow.NFv9Packet
	ipfix netflow.IPFIXPacket
	v5    netflowlegacy.PacketNetFlowV5
}

// NewSession returns the decoding state for the exporter at addr. Zero
// fields in limits take their value from DefaultLimits.
func NewSession(addr netip.Addr, limits Limits) *Session {
	if limits.MaxTemplates <= 0 {
		limits.MaxTemplates = DefaultLimits.MaxTemplates
	}
	if limits.MaxPendingSets <= 0 {
		limits.MaxPendingSets = DefaultLimits.MaxPendingSets
	}
	if limits.MaxPendingBytes <= 0 {
		limits.MaxPendingBytes = DefaultLimits.MaxPendingBytes
	}
	if limits.MaxPendingAge <= 0 {
		limits.MaxPendingAge = DefaultLimits.MaxPendingAge
	}
	return &Session{
		exporter:   addr,
		limits:     limits,
		templates:  newTemplateStore(limits.MaxTemplates),
		sampling:   make(map[samplerKey]uint32),
		systemInit: make(map[uint32]time.Time),
	}
}

// Exporter returns the address of the session's exporter.
func (s *Session) Exporter() netip.Addr { return s.exporter }

// Templates returns the number of templates the session holds.
func (s *Session) Templates() int { return len(s.templates.templates) }

// Pending returns the number of data sets waiting for their template.
func (s *Session) Pending() int { return len(s.pending) }

// Decode decodes one export packet received at the given time, appending
// its flow records to dst. It returns the extended slice and what happened.
//
// If the packet is malformed, Decode appends nothing from it and returns an
// error wrapping ErrMalformed; templates that were valid before the error
// are still kept. Packets from protocols that aren't decoded return an error
// wrapping ErrUnsupported. Decode keeps no reference to packet after it
// returns.
func (s *Session) Decode(dst []flow.Record, packet []byte, received time.Time) ([]flow.Record, Result, error) {
	received = received.UTC()
	res := Result{Version: DetectVersion(packet)}
	start := len(dst)
	res.DroppedSets = s.expirePending(received)

	var err error
	switch res.Version {
	case NetFlowV5:
		dst, err = s.decodeV5(dst, packet, received)
	case NetFlowV9, IPFIX:
		dst, err = s.decodeTemplated(dst, packet, received, &res)
	case SFlow:
		dst, err = s.decodeSFlow(dst, packet, received)
	default:
		err = fmt.Errorf("%w: unknown version", ErrUnsupported)
		if len(packet) >= 2 {
			err = fmt.Errorf("%w: unknown version %d", ErrUnsupported, be16(packet))
		}
	}
	if err != nil {
		dst = dst[:start]
	}
	if len(s.templates.added) > 0 {
		var dropped int
		dst, dropped = s.decodePending(dst)
		res.DroppedSets += dropped
		s.templates.added = s.templates.added[:0]
	}
	res.RejectedTemplates, s.templates.rejected = s.templates.rejected, 0
	res.Records = len(dst) - start
	return dst, res, err
}

// Expire drops data sets that have waited longer than the session's
// MaxPendingAge for their template, and returns how many it dropped. Call it
// periodically for exporters that may have stopped sending.
func (s *Session) Expire(now time.Time) int {
	return s.expirePending(now)
}

// decodeV5 decodes a NetFlow v5 packet.
func (s *Session) decodeV5(dst []flow.Record, packet []byte, received time.Time) ([]flow.Record, error) {
	const headerLen, recordLen = 24, 48
	if len(packet) < headerLen {
		return dst, fmt.Errorf("%w: NetFlow v5 packet of %d bytes is shorter than its header", ErrMalformed, len(packet))
	}
	if count := int(be16(packet[2:])); len(packet) < headerLen+count*recordLen {
		return dst, fmt.Errorf("%w: NetFlow v5 packet of %d bytes is too short for %d records", ErrMalformed, len(packet), count)
	}
	p := &s.v5
	p.Records = p.Records[:0]
	if err := netflowlegacy.DecodeMessageVersion(bytes.NewBuffer(packet), p); err != nil {
		return dst, fmt.Errorf("%w: %w", ErrMalformed, err)
	}

	pc := packetContext{
		exporter:     s.exporter,
		version:      NetFlowV5,
		received:     received,
		exportTime:   time.Unix(int64(p.UnixSecs), int64(p.UnixNSecs)).UTC(),
		sysUptime:    p.SysUptime,
		hasSysUptime: true,
	}
	// The top two bits are the sampling mode; the rest is the interval.
	rate := uint32(p.SamplingInterval & 0x3fff)
	for i := range p.Records {
		rec := &p.Records[i]
		start := pc.uptimeToTime(rec.First, time.Time{})
		end := pc.uptimeToTime(rec.Last, time.Time{})
		dst = append(dst, flow.Record{
			TimeReceived: received,
			FlowStart:    start.UTC(),
			FlowEnd:      end.UTC(),
			ExporterAddr: s.exporter,
			InIf:         uint32(rec.Input),
			OutIf:        uint32(rec.Output),
			SrcAddr:      v5Addr(rec.SrcAddr),
			DstAddr:      v5Addr(rec.DstAddr),
			SrcPort:      rec.SrcPort,
			DstPort:      rec.DstPort,
			Protocol:     rec.Proto,
			TCPFlags:     rec.TCPFlags,
			Bytes:        uint64(rec.DOctets),
			Packets:      uint64(rec.DPkts),
			SamplingRate: rate,
		})
	}
	return dst, nil
}

func v5Addr(a netflowlegacy.IPAddress) netip.Addr {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], uint32(a))
	return netip.AddrFrom4(b)
}

// decodeTemplated decodes a NetFlow v9 or IPFIX packet.
func (s *Session) decodeTemplated(dst []flow.Record, packet []byte, received time.Time, res *Result) ([]flow.Record, error) {
	packet, err := checkSets(res.Version, packet)
	if err != nil {
		return dst, err
	}

	if res.Version == IPFIX {
		packet = s.takeOptionsWithdrawals(packet)
	}

	pc := packetContext{exporter: s.exporter, version: res.Version, received: received}
	var flowSets []any
	if res.Version == NetFlowV9 {
		p := &s.nfv9
		*p = netflow.NFv9Packet{FlowSets: p.FlowSets[:0]}
		err = netflow.DecodeMessageVersion(bytes.NewBuffer(packet), s.templates, p, nil)
		pc.domain = p.SourceId
		pc.sysUptime, pc.hasSysUptime = p.SystemUptime, true
		if p.UnixSeconds != 0 {
			pc.exportTime = time.Unix(int64(p.UnixSeconds), 0).UTC()
		}
		flowSets = p.FlowSets
	} else {
		p := &s.ipfix
		*p = netflow.IPFIXPacket{FlowSets: p.FlowSets[:0]}
		err = netflow.DecodeMessageVersion(bytes.NewBuffer(packet), s.templates, nil, p)
		pc.domain = p.ObservationDomainId
		if p.ExportTime != 0 {
			pc.exportTime = time.Unix(int64(p.ExportTime), 0).UTC()
		}
		flowSets = p.FlowSets
	}
	// GoFlow2 keeps going after a data set with an unknown template and
	// reports it alongside the others; any other error stops decoding.
	if err != nil && !errors.Is(err, netflow.ErrorTemplateNotFound) {
		return dst, fmt.Errorf("%w: %w", ErrMalformed, err)
	}

	for _, fs := range flowSets {
		switch set := fs.(type) {
		case netflow.DataFlowSet:
			for i := range set.Records {
				dst = append(dst, s.mapRecord(&pc, set.Records[i].Values))
			}
		case netflow.OptionsDataFlowSet:
			for i := range set.Records {
				s.applyOptions(res.Version, pc.domain, set.Records[i])
			}
		case netflow.RawFlowSet:
			// A data set whose template hasn't arrived yet.
			res.TemplateMisses++
			res.DroppedSets += s.addPending(templateKey{uint16(res.Version), pc.domain, set.Id}, set.Records, pc)
		}
	}
	return dst, nil
}

// checkSets validates the packet's length and set lengths, which GoFlow2
// doesn't fully check, and returns the packet without trailing bytes beyond
// the IPFIX message length.
func checkSets(version Version, packet []byte) ([]byte, error) {
	headerLen := 20 // NetFlow v9
	if version == IPFIX {
		headerLen = 16
		if len(packet) < headerLen {
			return nil, fmt.Errorf("%w: IPFIX packet of %d bytes is shorter than its header", ErrMalformed, len(packet))
		}
		msgLen := int(be16(packet[2:]))
		if msgLen < headerLen || msgLen > len(packet) {
			return nil, fmt.Errorf("%w: IPFIX message length %d doesn't fit the %d-byte packet", ErrMalformed, msgLen, len(packet))
		}
		packet = packet[:msgLen]
	}
	if len(packet) < headerLen {
		return nil, fmt.Errorf("%w: %v packet of %d bytes is shorter than its header", ErrMalformed, version, len(packet))
	}
	for off := headerLen; len(packet)-off >= 4; {
		setLen := int(be16(packet[off+2:]))
		if setLen < 4 || off+setLen > len(packet) {
			return nil, fmt.Errorf("%w: %v set at offset %d has invalid length %d", ErrMalformed, version, off, setLen)
		}
		off += setLen
	}
	return packet, nil
}

// takeOptionsWithdrawals applies the IPFIX options template withdrawals in
// a packet that passed checkSets, and returns the packet without them.
// GoFlow2 can't parse these sets: a withdrawal record is 4 bytes, shorter
// than an options template record's header.
func (s *Session) takeOptionsWithdrawals(packet []byte) []byte {
	const headerLen = 16
	domain := binary.BigEndian.Uint32(packet[12:])
	var out []byte
	for off := headerLen; len(packet)-off >= 4; {
		setLen := int(be16(packet[off+2:]))
		body := packet[off+4 : off+setLen]
		if be16(packet[off:]) == 3 && len(body) >= 4 && be16(body[2:]) == 0 {
			for ; len(body) >= 4 && be16(body[2:]) == 0; body = body[4:] {
				s.templates.withdraw(uint16(IPFIX), domain, be16(body))
			}
			if out == nil {
				out = append([]byte(nil), packet[:off]...)
			}
		} else if out != nil {
			out = append(out, packet[off:off+setLen]...)
		}
		off += setLen
	}
	if out == nil {
		return packet
	}
	binary.BigEndian.PutUint16(out[2:], uint16(len(out))) //nolint:gosec // Shorter than the original 16-bit length.
	return out
}

// addPending keeps a copy of a data set until its template arrives, and
// returns the number of older sets dropped to make room.
func (s *Session) addPending(key templateKey, data []byte, pc packetContext) int {
	if len(data) == 0 {
		return 0
	}
	if len(data) > s.limits.MaxPendingBytes {
		return 1
	}
	dropped := 0
	for len(s.pending) > 0 && (len(s.pending) >= s.limits.MaxPendingSets || s.pendingBytes+len(data) > s.limits.MaxPendingBytes) {
		s.dropPending(1)
		dropped++
	}
	s.pending = append(s.pending, pendingSet{key: key, data: bytes.Clone(data), pc: pc})
	s.pendingBytes += len(data)
	return dropped
}

// dropPending removes the n oldest pending sets.
func (s *Session) dropPending(n int) {
	for i := range n {
		s.pendingBytes -= len(s.pending[i].data)
		s.pending[i] = pendingSet{}
	}
	s.pending = s.pending[n:]
	if len(s.pending) == 0 {
		s.pending = nil
	}
}

// expirePending drops pending sets older than MaxPendingAge.
func (s *Session) expirePending(now time.Time) int {
	n := 0
	for n < len(s.pending) && now.Sub(s.pending[n].pc.received) > s.limits.MaxPendingAge {
		n++
	}
	if n > 0 {
		s.dropPending(n)
	}
	return n
}

// decodePending decodes the pending sets whose template has just arrived. It
// returns the extended dst and the number of sets that failed to decode.
func (s *Session) decodePending(dst []flow.Record) ([]flow.Record, int) {
	if len(s.pending) == 0 {
		return dst, 0
	}
	failed := 0
	kept := s.pending[:0]
	for _, ps := range s.pending {
		tmpl, err := s.templates.GetTemplate(ps.key.version, ps.key.domain, ps.key.id)
		if err != nil {
			kept = append(kept, ps)
			continue
		}
		s.pendingBytes -= len(ps.data)
		var ok bool
		dst, ok = s.decodeSet(dst, &ps, tmpl)
		if !ok {
			failed++
		}
	}
	clear(s.pending[len(kept):])
	s.pending = kept
	return dst, failed
}

// decodeSet decodes a pending data set with its template, and reports
// whether it decoded cleanly. On failure nothing is appended.
func (s *Session) decodeSet(dst []flow.Record, ps *pendingSet, tmpl any) ([]flow.Record, bool) {
	buf := bytes.NewBuffer(ps.data)
	version := ps.key.version
	switch t := tmpl.(type) {
	case netflow.TemplateRecord:
		records, err := netflow.DecodeDataSet(version, buf, t.Fields)
		if err != nil {
			return dst, false
		}
		for i := range records {
			dst = append(dst, s.mapRecord(&ps.pc, records[i].Values))
		}
	case netflow.IPFIXOptionsTemplateRecord:
		return dst, s.decodePendingOptions(version, ps.key.domain, buf, t.Scopes, t.Options)
	case netflow.NFv9OptionsTemplateRecord:
		return dst, s.decodePendingOptions(version, ps.key.domain, buf, t.Scopes, t.Options)
	}
	return dst, true
}

func (s *Session) decodePendingOptions(version uint16, domain uint32, buf *bytes.Buffer, scopes, options []netflow.Field) bool {
	records, err := netflow.DecodeOptionsDataSet(version, buf, scopes, options)
	if err != nil {
		return false
	}
	for i := range records {
		s.applyOptions(Version(version), domain, records[i])
	}
	return true
}
