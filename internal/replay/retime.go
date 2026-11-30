package replay

import (
	"encoding/binary"
	"net/netip"
	"time"
)

// Protocol identifies the format of a flow export packet.
type Protocol int

// Flow export formats recognized by Detect.
const (
	Unknown Protocol = iota
	NetFlowV5
	NetFlowV9
	IPFIX
	SFlowV5
)

func (p Protocol) String() string {
	switch p {
	case NetFlowV5:
		return "NetFlow v5"
	case NetFlowV9:
		return "NetFlow v9"
	case IPFIX:
		return "IPFIX"
	case SFlowV5:
		return "sFlow v5"
	default:
		return "unknown"
	}
}

// Detect reports the format of a flow export packet from its version field.
func Detect(payload []byte) Protocol {
	if len(payload) < 4 {
		return Unknown
	}
	switch binary.BigEndian.Uint16(payload) {
	case 5:
		return NetFlowV5
	case 9:
		return NetFlowV9
	case 10:
		return IPFIX
	case 0:
		// sFlow's version is a 32-bit field.
		if binary.BigEndian.Uint32(payload) == 5 {
			return SFlowV5
		}
	}
	return Unknown
}

// Header lengths and set IDs.
const (
	v5HeaderLen    = 24
	v9HeaderLen    = 20
	ipfixHeaderLen = 16
	setHeaderLen   = 4

	v9TemplateSet         = 0
	v9OptionsTemplateSet  = 1
	ipfixTemplateSet      = 2
	ipfixOptionsTemplate  = 3
	firstDataSetID        = 256
	ipfixVariableLength   = 65535
	ipfixEnterpriseBit    = 0x8000
	ipfixEnterpriseNumLen = 4
)

// timeKind is how an absolute timestamp field is encoded.
type timeKind uint8

const (
	_ timeKind = iota // not a timestamp
	// unixSeconds is a 32-bit count of seconds since the Unix epoch.
	unixSeconds
	// unixMillis is a 64-bit count of milliseconds since the Unix epoch.
	unixMillis
	// ntpTime is a 64-bit NTP timestamp: seconds since 1900, then a 32-bit
	// binary fraction of a second.
	ntpTime
)

// timeFields maps IANA information element IDs of absolute timestamps to
// their encoding. NetFlow v9 shares these numbers. Uptime-relative fields such
// as FIRST_SWITCHED (22) need no change, because the uptime they're relative
// to doesn't move.
var timeFields = map[uint16]timeKind{
	150: unixSeconds, // flowStartSeconds
	151: unixSeconds, // flowEndSeconds
	152: unixMillis,  // flowStartMilliseconds
	153: unixMillis,  // flowEndMilliseconds
	154: ntpTime,     // flowStartMicroseconds
	155: ntpTime,     // flowEndMicroseconds
	156: ntpTime,     // flowStartNanoseconds
	157: ntpTime,     // flowEndNanoseconds
	160: unixMillis,  // systemInitTimeMilliseconds
	258: unixMillis,  // collectionTimeMilliseconds
	322: unixSeconds, // observationTimeSeconds
	323: unixMillis,  // observationTimeMilliseconds
	324: ntpTime,     // observationTimeMicroseconds
	325: ntpTime,     // observationTimeNanoseconds
}

// field is one field of a template.
type field struct {
	length uint16
	kind   timeKind
}

type templateKey struct {
	exporter netip.Addr
	version  uint16
	domain   uint32
	id       uint16
}

// Retimer shifts the absolute timestamps in NetFlow v5, NetFlow v9, and IPFIX
// packets, so replayed flows look current. It learns v9 and IPFIX templates
// from the packets it sees, keyed by exporter and observation domain.
//
// sFlow packets carry no absolute timestamps and are left unchanged.
type Retimer struct {
	templates map[templateKey][]field
}

// NewRetimer returns a Retimer with no templates.
func NewRetimer() *Retimer {
	return &Retimer{templates: make(map[templateKey][]field)}
}

// Learn records the templates in a packet without changing it. Calling Learn
// on a whole capture before replaying it lets the Retimer shift records that
// arrive before their template.
func (r *Retimer) Learn(exporter netip.Addr, payload []byte) {
	switch Detect(payload) {
	case NetFlowV9:
		r.walk(exporter, payload, v9HeaderLen, 0, false)
	case IPFIX:
		r.walk(exporter, payload, ipfixHeaderLen, 0, false)
	}
}

// Shift moves every absolute timestamp in payload by d, rounded to the
// second, editing payload in place. It also learns any templates in the
// packet. Records whose template is unknown are left unchanged. It reports
// whether the packet was a format it understands.
func (r *Retimer) Shift(exporter netip.Addr, payload []byte, d time.Duration) bool {
	d = d.Round(time.Second)
	switch Detect(payload) {
	case NetFlowV5:
		if len(payload) < v5HeaderLen {
			return false
		}
		// unix_secs; the nanoseconds don't change, since d is whole seconds.
		shiftSeconds(payload[8:12], d)
		return true
	case NetFlowV9:
		if len(payload) < v9HeaderLen {
			return false
		}
		shiftSeconds(payload[8:12], d)
		r.walk(exporter, payload, v9HeaderLen, d, true)
		return true
	case IPFIX:
		if len(payload) < ipfixHeaderLen {
			return false
		}
		shiftSeconds(payload[4:8], d)
		r.walk(exporter, payload, ipfixHeaderLen, d, true)
		return true
	case SFlowV5:
		return true
	default:
		return false
	}
}

// walk parses the sets of a v9 or IPFIX packet, learning templates and, if
// shift is set, shifting timestamps in data records.
func (r *Retimer) walk(exporter netip.Addr, b []byte, headerLen int, d time.Duration, shift bool) {
	if len(b) < headerLen {
		return
	}
	version := binary.BigEndian.Uint16(b)
	ipfix := version == 10
	var domain uint32
	if ipfix {
		domain = binary.BigEndian.Uint32(b[12:])
		// IPFIX states the message length; ignore anything after it.
		if n := int(binary.BigEndian.Uint16(b[2:])); n >= headerLen && n < len(b) {
			b = b[:n]
		}
	} else {
		domain = binary.BigEndian.Uint32(b[16:])
	}

	rest := b[headerLen:]
	for len(rest) >= setHeaderLen {
		id := binary.BigEndian.Uint16(rest)
		length := int(binary.BigEndian.Uint16(rest[2:]))
		if length < setHeaderLen || length > len(rest) {
			return
		}
		body := rest[setHeaderLen:length]
		rest = rest[length:]

		key := templateKey{exporter: exporter, version: version, domain: domain}
		switch {
		case !ipfix && id == v9TemplateSet:
			r.learnV9Templates(key, body)
		case !ipfix && id == v9OptionsTemplateSet:
			r.learnV9OptionsTemplates(key, body)
		case ipfix && (id == ipfixTemplateSet || id == ipfixOptionsTemplate):
			r.learnIPFIXTemplates(key, body, id == ipfixOptionsTemplate)
		case id >= firstDataSetID && shift:
			key.id = id
			if fields, ok := r.templates[key]; ok {
				shiftRecords(body, fields, d)
			}
		}
	}
}

func (r *Retimer) learnV9Templates(key templateKey, b []byte) {
	for len(b) >= 4 {
		key.id = binary.BigEndian.Uint16(b)
		count := int(binary.BigEndian.Uint16(b[2:]))
		b = b[4:]
		if len(b) < count*4 {
			return
		}
		fields := make([]field, count)
		for i := range fields {
			fields[i] = newField(binary.BigEndian.Uint16(b[i*4:]), binary.BigEndian.Uint16(b[i*4+2:]), false)
		}
		b = b[count*4:]
		if key.id >= firstDataSetID {
			r.templates[key] = fields
		}
	}
}

func (r *Retimer) learnV9OptionsTemplates(key templateKey, b []byte) {
	// An options template set holds one or more options templates, each
	// followed by padding to a 4-byte boundary.
	for len(b) >= 6 {
		key.id = binary.BigEndian.Uint16(b)
		scopeLen := int(binary.BigEndian.Uint16(b[2:]))
		optionLen := int(binary.BigEndian.Uint16(b[4:]))
		b = b[6:]
		n := scopeLen + optionLen
		if n%4 != 0 || len(b) < n {
			return
		}
		fields := make([]field, n/4)
		for i := range fields {
			// Scope fields use their own type numbering, so they're never
			// treated as timestamps.
			scope := i*4 < scopeLen
			fields[i] = newField(binary.BigEndian.Uint16(b[i*4:]), binary.BigEndian.Uint16(b[i*4+2:]), scope)
		}
		b = b[n:]
		if pad := (6 + n) % 4; pad != 0 {
			if len(b) < 4-pad {
				return
			}
			b = b[4-pad:]
		}
		if key.id >= firstDataSetID {
			r.templates[key] = fields
		}
	}
}

func (r *Retimer) learnIPFIXTemplates(key templateKey, b []byte, options bool) {
	headerLen := 4
	if options {
		headerLen = 6
	}
	for len(b) >= headerLen {
		key.id = binary.BigEndian.Uint16(b)
		count := int(binary.BigEndian.Uint16(b[2:]))
		if key.id < firstDataSetID {
			// Padding, or a malformed set.
			return
		}
		b = b[headerLen:]
		if count == 0 {
			// A template withdrawal.
			delete(r.templates, key)
			continue
		}
		fields := make([]field, 0, count)
		for range count {
			if len(b) < 4 {
				return
			}
			ie := binary.BigEndian.Uint16(b)
			length := binary.BigEndian.Uint16(b[2:])
			b = b[4:]
			enterprise := ie&ipfixEnterpriseBit != 0
			if enterprise {
				if len(b) < ipfixEnterpriseNumLen {
					return
				}
				b = b[ipfixEnterpriseNumLen:]
			}
			fields = append(fields, newField(ie&^ipfixEnterpriseBit, length, enterprise))
		}
		r.templates[key] = fields
	}
}

// newField describes a template field. Fields from an enterprise (or v9
// scope) number space are never treated as timestamps.
func newField(id, length uint16, private bool) field {
	f := field{length: length}
	if private {
		return f
	}
	kind := timeFields[id]
	switch {
	case kind == unixSeconds && length == 4,
		(kind == unixMillis || kind == ntpTime) && length == 8:
		f.kind = kind
	}
	return f
}

// shiftRecords shifts the timestamps in each data record of a data set.
func shiftRecords(b []byte, fields []field, d time.Duration) {
	minLen := 0
	for _, f := range fields {
		if f.length == ipfixVariableLength {
			minLen++
		} else {
			minLen += int(f.length)
		}
	}
	if minLen == 0 {
		return
	}
	// Whatever is shorter than a record at the end of the set is padding.
	for len(b) >= minLen {
		for _, f := range fields {
			n := int(f.length)
			if f.length == ipfixVariableLength {
				if len(b) < 1 {
					return
				}
				n, b = int(b[0]), b[1:]
				if n == 255 {
					if len(b) < 2 {
						return
					}
					n, b = int(binary.BigEndian.Uint16(b)), b[2:]
				}
			}
			if len(b) < n {
				return
			}
			switch f.kind {
			case unixSeconds:
				shiftSeconds(b[:n], d)
			case unixMillis:
				shiftMillis(b[:n], d)
			case ntpTime:
				shiftNTP(b[:n], d)
			}
			b = b[n:]
		}
	}
}

func shiftSeconds(b []byte, d time.Duration) {
	old := binary.BigEndian.Uint32(b)
	if old == 0 {
		// Zero means "not set"; leave it that way.
		return
	}
	if v := int64(old) + int64(d/time.Second); v > 0 && v <= 1<<32-1 {
		binary.BigEndian.PutUint32(b, uint32(v))
	}
}

func shiftMillis(b []byte, d time.Duration) {
	old := binary.BigEndian.Uint64(b)
	if old == 0 {
		return
	}
	binary.BigEndian.PutUint64(b, uint64(int64(old)+d.Milliseconds())) //nolint:gosec // Timestamps are far from overflow.
}

// shiftNTP shifts an NTP timestamp. Only the seconds change, since d is a
// whole number of seconds.
func shiftNTP(b []byte, d time.Duration) {
	if binary.BigEndian.Uint64(b) == 0 {
		return
	}
	shiftSeconds(b[:4], d)
}
