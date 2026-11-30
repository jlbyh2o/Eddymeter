package replay

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"testing"
	"time"
)

var exporter = netip.MustParseAddr("192.0.2.1")

// Timestamps used in the test packets.
const (
	exportSecs = 1796070295             // the packet header's export time
	bootMillis = 1794000000972          // systemInitTimeMilliseconds
	startMilli = 1796070290500          // flowStartMilliseconds
	startSecs  = 1796070290             // flowStartSeconds
	ntpSecs    = startSecs + 2208988800 // flowStartNanoseconds, seconds part
	ntpFrac    = 0x80000000             // half a second
	uptimeMs   = 2120937510             // FIRST_SWITCHED, relative to boot
)

// shift is deliberately not whole seconds; the Retimer rounds it.
const (
	shift     = 100*time.Second + 400*time.Millisecond
	wantShift = 100
)

// msg builds a flow export message from big-endian fields.
type msg struct{ b []byte }

func (m *msg) u8(v uint8) *msg   { m.b = append(m.b, v); return m }
func (m *msg) u16(v uint16) *msg { m.b = binary.BigEndian.AppendUint16(m.b, v); return m }
func (m *msg) u32(v uint32) *msg { m.b = binary.BigEndian.AppendUint32(m.b, v); return m }
func (m *msg) u64(v uint64) *msg { m.b = binary.BigEndian.AppendUint64(m.b, v); return m }
func (m *msg) raw(v ...byte) *msg {
	m.b = append(m.b, v...)
	return m
}

// set appends a set header and body, patching in the length.
func (m *msg) set(id uint16, body func(*msg)) *msg {
	start := len(m.b)
	m.u16(id).u16(0)
	body(m)
	binary.BigEndian.PutUint16(m.b[start+2:], uint16(len(m.b)-start))
	return m
}

func ipfixHeader(domain uint32) *msg {
	return new(msg).u16(10).u16(0).u32(exportSecs).u32(1).u32(domain)
}

// finish patches the IPFIX message length.
func (m *msg) finish() []byte {
	if binary.BigEndian.Uint16(m.b) == 10 {
		binary.BigEndian.PutUint16(m.b[2:], uint16(len(m.b)))
	}
	return m.b
}

// ipfixTemplate is template 256: a mix of timestamp, ordinary, enterprise,
// and variable-length fields.
func ipfixTemplate(m *msg) {
	m.u16(256).u16(7)
	m.u16(8).u16(4)                   // sourceIPv4Address
	m.u16(160).u16(8)                 // systemInitTimeMilliseconds
	m.u16(22).u16(4)                  // FIRST_SWITCHED (uptime-relative)
	m.u16(0x8000 | 152).u16(8).u32(9) // enterprise field numbered like flowStartMilliseconds
	m.u16(82).u16(65535)              // interfaceName, variable length
	m.u16(152).u16(8)                 // flowStartMilliseconds
	m.u16(156).u16(8)                 // flowStartNanoseconds
}

func ipfixRecord(m *msg, name string) {
	m.raw(192, 0, 2, 10)
	m.u64(bootMillis)
	m.u32(uptimeMs)
	m.u64(startMilli)
	m.u8(uint8(len(name))).raw([]byte(name)...)
	m.u64(startMilli)
	m.u32(ntpSecs).u32(ntpFrac)
}

func ipfixData(m *msg) {
	ipfixRecord(m, "ether1")
	ipfixRecord(m, "")
	m.raw(0, 0, 0) // padding
}

// checkIPFIXRecords checks the fields of the records written by ipfixData,
// starting at the data set body b.
func checkIPFIXRecords(t *testing.T, b []byte, shifted bool) {
	t.Helper()
	var d uint64
	if shifted {
		d = wantShift
	}
	for i, name := range []string{"ether1", ""} {
		if got := binary.BigEndian.Uint64(b[4:]); got != bootMillis+d*1000 {
			t.Errorf("record %d: systemInitTimeMilliseconds = %d, want %d", i, got, bootMillis+d*1000)
		}
		if got := binary.BigEndian.Uint32(b[12:]); got != uptimeMs {
			t.Errorf("record %d: FIRST_SWITCHED changed to %d", i, got)
		}
		if got := binary.BigEndian.Uint64(b[16:]); got != startMilli {
			t.Errorf("record %d: enterprise field changed to %d", i, got)
		}
		n := int(b[24])
		if string(b[25:25+n]) != name {
			t.Fatalf("record %d: interfaceName = %q, want %q", i, b[25:25+n], name)
		}
		b = b[25+n:]
		if got := binary.BigEndian.Uint64(b); got != startMilli+d*1000 {
			t.Errorf("record %d: flowStartMilliseconds = %d, want %d", i, got, startMilli+d*1000)
		}
		if got := binary.BigEndian.Uint32(b[8:]); uint64(got) != ntpSecs+d {
			t.Errorf("record %d: flowStartNanoseconds seconds = %d, want %d", i, got, ntpSecs+d)
		}
		if got := binary.BigEndian.Uint32(b[12:]); got != ntpFrac {
			t.Errorf("record %d: flowStartNanoseconds fraction changed to %#x", i, got)
		}
		b = b[16:]
	}
}

func TestShiftIPFIX(t *testing.T) {
	payload := ipfixHeader(0).set(2, ipfixTemplate).set(256, ipfixData).finish()
	dataStart := len(ipfixHeader(0).set(2, ipfixTemplate).b) + setHeaderLen

	r := NewRetimer()
	if !r.Shift(exporter, payload, shift) {
		t.Fatal("Shift didn't recognize IPFIX")
	}
	if got := binary.BigEndian.Uint32(payload[4:]); got != exportSecs+wantShift {
		t.Errorf("export time = %d, want %d", got, exportSecs+wantShift)
	}
	checkIPFIXRecords(t, payload[dataStart:], true)
}

func TestShiftIPFIXTemplateScope(t *testing.T) {
	template := ipfixHeader(0).set(2, ipfixTemplate).finish()
	data := func(domain uint32) []byte {
		return ipfixHeader(domain).set(256, ipfixData).finish()
	}
	dataStart := ipfixHeaderLen + setHeaderLen

	// Data that arrives before its template is left alone...
	r := NewRetimer()
	early := data(0)
	r.Shift(exporter, early, shift)
	checkIPFIXRecords(t, early[dataStart:], false)

	// ...unless the template was learned first, as Play does.
	r.Learn(exporter, template)
	early = data(0)
	r.Shift(exporter, early, shift)
	checkIPFIXRecords(t, early[dataStart:], true)

	// Templates belong to one exporter and observation domain.
	other := data(1)
	r.Shift(exporter, other, shift)
	checkIPFIXRecords(t, other[dataStart:], false)
	other = data(0)
	r.Shift(netip.MustParseAddr("192.0.2.99"), other, shift)
	checkIPFIXRecords(t, other[dataStart:], false)

	// A withdrawal forgets the template.
	withdraw := ipfixHeader(0).set(2, func(m *msg) { m.u16(256).u16(0) }).finish()
	r.Learn(exporter, withdraw)
	after := data(0)
	r.Shift(exporter, after, shift)
	checkIPFIXRecords(t, after[dataStart:], false)
}

func TestShiftIPFIXOptionsTemplate(t *testing.T) {
	payload := ipfixHeader(0).
		set(3, func(m *msg) {
			m.u16(300).u16(2).u16(1) // two fields, one of them scope
			m.u16(149).u16(4)        // observationDomainId (scope)
			m.u16(160).u16(8)        // systemInitTimeMilliseconds
		}).
		set(300, func(m *msg) { m.u32(0).u64(bootMillis) }).
		finish()

	NewRetimer().Shift(exporter, payload, shift)
	if got := binary.BigEndian.Uint64(payload[len(payload)-8:]); got != bootMillis+wantShift*1000 {
		t.Errorf("systemInitTimeMilliseconds = %d, want %d", got, bootMillis+wantShift*1000)
	}
}

func TestShiftNetFlowV9(t *testing.T) {
	m := new(msg).u16(9).u16(3).u32(uptimeMs).u32(exportSecs).u32(1).u32(0)
	m.set(0, func(m *msg) {
		m.u16(256).u16(3)
		m.u16(22).u16(4)  // FIRST_SWITCHED
		m.u16(152).u16(8) // flowStartMilliseconds
		m.u16(150).u16(4) // flowStartSeconds
	})
	m.set(1, func(m *msg) {
		m.u16(257).u16(4).u16(4) // one scope field, one option field
		m.u16(1).u16(4)          // scope: system
		m.u16(160).u16(8)        // systemInitTimeMilliseconds
		m.u16(0)                 // padding
	})
	m.set(256, func(m *msg) { m.u32(uptimeMs).u64(startMilli).u32(startSecs) })
	m.set(257, func(m *msg) { m.u32(0).u64(bootMillis) })
	payload := m.finish()

	if !NewRetimer().Shift(exporter, payload, shift) {
		t.Fatal("Shift didn't recognize NetFlow v9")
	}
	if got := binary.BigEndian.Uint32(payload[4:]); got != uptimeMs {
		t.Errorf("sysUptime changed to %d", got)
	}
	if got := binary.BigEndian.Uint32(payload[8:]); got != exportSecs+wantShift {
		t.Errorf("unix_secs = %d, want %d", got, exportSecs+wantShift)
	}
	data := payload[len(payload)-(4+16)-(4+12):]
	if got := binary.BigEndian.Uint32(data[4:]); got != uptimeMs {
		t.Errorf("FIRST_SWITCHED changed to %d", got)
	}
	if got := binary.BigEndian.Uint64(data[8:]); got != startMilli+wantShift*1000 {
		t.Errorf("flowStartMilliseconds = %d, want %d", got, startMilli+wantShift*1000)
	}
	if got := binary.BigEndian.Uint32(data[16:]); got != startSecs+wantShift {
		t.Errorf("flowStartSeconds = %d, want %d", got, startSecs+wantShift)
	}
	if got := binary.BigEndian.Uint64(payload[len(payload)-8:]); got != bootMillis+wantShift*1000 {
		t.Errorf("options systemInitTimeMilliseconds = %d, want %d", got, bootMillis+wantShift*1000)
	}
}

func TestShiftNetFlowV5(t *testing.T) {
	payload := new(msg).u16(5).u16(0).u32(uptimeMs).u32(exportSecs).u32(123).u32(0).u32(0).finish()
	if !NewRetimer().Shift(exporter, payload, shift) {
		t.Fatal("Shift didn't recognize NetFlow v5")
	}
	if got := binary.BigEndian.Uint32(payload[8:]); got != exportSecs+wantShift {
		t.Errorf("unix_secs = %d, want %d", got, exportSecs+wantShift)
	}
	if got := binary.BigEndian.Uint32(payload[12:]); got != 123 {
		t.Errorf("unix_nsecs changed to %d", got)
	}
}

func TestShiftLeavesZeroAndOtherFormats(t *testing.T) {
	r := NewRetimer()

	sflow := new(msg).u32(5).u32(1).raw(make([]byte, 20)...).finish()
	before := bytes.Clone(sflow)
	if !r.Shift(exporter, sflow, shift) || !bytes.Equal(sflow, before) {
		t.Error("sFlow packet not recognized, or changed")
	}

	junk := []byte("not a flow packet")
	if r.Shift(exporter, junk, shift) {
		t.Error("Shift recognized junk")
	}

	zero := ipfixHeader(0).finish()
	binary.BigEndian.PutUint32(zero[4:], 0)
	r.Shift(exporter, zero, shift)
	if got := binary.BigEndian.Uint32(zero[4:]); got != 0 {
		t.Errorf("unset export time changed to %d", got)
	}
}

func TestDetect(t *testing.T) {
	tests := map[Protocol][]byte{
		NetFlowV5: {0, 5, 0, 1},
		NetFlowV9: {0, 9, 0, 1},
		IPFIX:     {0, 10, 0, 16},
		SFlowV5:   {0, 0, 0, 5},
		Unknown:   {0, 10},
	}
	for want, b := range tests {
		if got := Detect(b); got != want {
			t.Errorf("Detect(%v) = %v, want %v", b, got, want)
		}
	}
}

func FuzzShift(f *testing.F) {
	f.Add(ipfixHeader(0).set(2, ipfixTemplate).set(256, ipfixData).finish())
	f.Add(ipfixHeader(0).set(3, func(m *msg) { m.u16(300).u16(1).u16(1).u16(149).u16(4) }).finish())
	f.Add(new(msg).u16(9).u16(1).u32(0).u32(1).u32(0).u32(0).set(1, func(m *msg) { m.u16(257).u16(4).u16(4) }).finish())
	f.Add(new(msg).u16(5).u16(0).u32(0).u32(1).finish())

	f.Fuzz(func(_ *testing.T, data []byte) {
		r := NewRetimer()
		r.Learn(exporter, data)
		r.Shift(exporter, bytes.Clone(data), shift)
	})
}
