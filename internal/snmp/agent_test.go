package snmp

import (
	"cmp"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gosnmp/gosnmp"
)

// fakeAgent is a minimal SNMP agent for tests. It answers GETBULK requests
// from a fixed table of variables, for SNMP v2c with a community, or SNMPv3
// with one user (including engine discovery). It doesn't check SNMPv3
// authentication codes: like a real agent, it ignores requests with a wrong
// community, and it reports unknown users and undecryptable requests.
type fakeAgent struct {
	t         *testing.T
	conn      *net.UDPConn
	community string
	user      *gosnmp.UsmSecurityParameters // SNMPv3 only
	level     gosnmp.SnmpV3MsgFlags
	engineID  string
	vars      []gosnmp.SnmpPDU // ordered by OID
	// silent makes the agent ignore every request.
	silent   atomic.Bool
	requests atomic.Int64
}

func newV2cAgent(t *testing.T, community string, vars []gosnmp.SnmpPDU) *fakeAgent {
	a := &fakeAgent{t: t, community: community}
	a.start(vars)
	return a
}

func newV3Agent(t *testing.T, user *gosnmp.UsmSecurityParameters, level gosnmp.SnmpV3MsgFlags, vars []gosnmp.SnmpPDU) *fakeAgent {
	a := &fakeAgent{t: t, user: user, level: level, engineID: "\x80\x00\x1f\x88\x04eddymeter-test"}
	user.AuthoritativeEngineID = a.engineID
	user.AuthoritativeEngineBoots = 3
	user.AuthoritativeEngineTime = 1000
	if err := user.InitSecurityKeys(); err != nil {
		t.Fatalf("InitSecurityKeys: %v", err)
	}
	a.start(vars)
	return a
}

func (a *fakeAgent) start(vars []gosnmp.SnmpPDU) {
	a.vars = slices.Clone(vars)
	slices.SortFunc(a.vars, func(x, y gosnmp.SnmpPDU) int { return compareOIDs(x.Name, y.Name) })
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		a.t.Fatalf("listen: %v", err)
	}
	a.conn = conn
	a.t.Cleanup(func() { _ = conn.Close() })
	go a.serve()
}

// target returns a Target that reaches the agent with creds.
func (a *fakeAgent) target(creds Credentials) Target {
	ap := a.conn.LocalAddr().(*net.UDPAddr).AddrPort()
	return Target{Addr: ap.Addr().Unmap(), Port: ap.Port(), Credentials: creds}
}

func (a *fakeAgent) serve() {
	buf := make([]byte, 65535)
	for {
		n, from, err := a.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		a.requests.Add(1)
		if a.silent.Load() {
			continue
		}
		if reply := a.handle(slices.Clone(buf[:n])); reply != nil {
			_, _ = a.conn.WriteToUDPAddrPort(reply, from)
		}
	}
}

func (a *fakeAgent) handle(raw []byte) []byte {
	if a.user == nil {
		return a.handleV2c(raw)
	}
	return a.handleV3(raw)
}

func (a *fakeAgent) handleV2c(raw []byte) []byte {
	dec := &gosnmp.GoSNMP{Version: gosnmp.Version2c}
	req, err := dec.SnmpDecodePacket(raw)
	if err != nil || req.Community != a.community {
		return nil
	}
	vars, ok := a.answer(req)
	if !ok {
		return nil
	}
	resp := &gosnmp.SnmpPacket{
		Version: gosnmp.Version2c, Community: a.community, PDUType: gosnmp.GetResponse,
		RequestID: req.RequestID, Variables: vars,
	}
	out, err := resp.MarshalMsg()
	if err != nil {
		a.t.Errorf("marshal response: %v", err)
	}
	return out
}

// usmStats OIDs of the reports the agent sends.
const (
	usmStatsUnknownUserNames = ".1.3.6.1.6.3.15.1.1.3.0"
	usmStatsUnknownEngineIDs = ".1.3.6.1.6.3.15.1.1.4.0"
	usmStatsDecryptionErrors = ".1.3.6.1.6.3.15.1.1.6.0"
)

func (a *fakeAgent) handleV3(raw []byte) []byte {
	dec := &gosnmp.GoSNMP{
		Version: gosnmp.Version3, SecurityModel: gosnmp.UserSecurityModel,
		MsgFlags: a.level, SecurityParameters: a.user.Copy(),
	}
	req, err := dec.SnmpDecodePacket(raw)
	if req == nil || req.MsgID == 0 && err != nil {
		return nil
	}
	usm, _ := req.SecurityParameters.(*gosnmp.UsmSecurityParameters)
	switch {
	case usm == nil:
		return nil
	case usm.AuthoritativeEngineID == "":
		// Engine discovery.
		return a.report(req, usmStatsUnknownEngineIDs)
	case usm.UserName != a.user.UserName:
		return a.report(req, usmStatsUnknownUserNames)
	case err != nil:
		return a.report(req, usmStatsDecryptionErrors)
	}
	vars, ok := a.answer(req)
	if !ok {
		return nil
	}
	sp, _ := a.user.Copy().(*gosnmp.UsmSecurityParameters)
	if a.level&gosnmp.AuthPriv == gosnmp.AuthPriv {
		sp.PrivacyParameters = []byte{0, 0, 0, 0, 0, 0, 0, byte(a.requests.Load())}
	}
	resp := &gosnmp.SnmpPacket{
		Version: gosnmp.Version3, MsgFlags: a.level, SecurityModel: gosnmp.UserSecurityModel,
		SecurityParameters: sp, PDUType: gosnmp.GetResponse, MsgID: req.MsgID,
		RequestID: req.RequestID, ContextEngineID: a.engineID, Variables: vars,
	}
	out, err := resp.MarshalMsg()
	if err != nil {
		a.t.Errorf("marshal response: %v", err)
	}
	return out
}

// report returns an unauthenticated Report PDU with one usmStats counter.
func (a *fakeAgent) report(req *gosnmp.SnmpPacket, oid string) []byte {
	resp := &gosnmp.SnmpPacket{
		Version: gosnmp.Version3, MsgFlags: gosnmp.NoAuthNoPriv, SecurityModel: gosnmp.UserSecurityModel,
		SecurityParameters: &gosnmp.UsmSecurityParameters{
			AuthoritativeEngineID:    a.engineID,
			AuthoritativeEngineBoots: a.user.AuthoritativeEngineBoots,
			AuthoritativeEngineTime:  a.user.AuthoritativeEngineTime,
		},
		PDUType: gosnmp.Report, MsgID: req.MsgID, RequestID: req.RequestID, ContextEngineID: a.engineID,
		Variables: []gosnmp.SnmpPDU{{Name: oid, Type: gosnmp.Counter32, Value: uint32(1)}},
	}
	out, err := resp.MarshalMsg()
	if err != nil {
		a.t.Errorf("marshal report: %v", err)
	}
	return out
}

// answer returns the variables that answer a GET or GETBULK request.
func (a *fakeAgent) answer(req *gosnmp.SnmpPacket) ([]gosnmp.SnmpPDU, bool) {
	switch req.PDUType {
	case gosnmp.GetBulkRequest:
		return a.bulk(req), true
	case gosnmp.GetRequest:
		out := make([]gosnmp.SnmpPDU, len(req.Variables))
		for i, v := range req.Variables {
			out[i] = gosnmp.SnmpPDU{Name: v.Name, Type: gosnmp.NoSuchObject}
			if j, found := slices.BinarySearchFunc(a.vars, v.Name, func(x gosnmp.SnmpPDU, oid string) int {
				return compareOIDs(x.Name, oid)
			}); found {
				out[i] = a.vars[j]
			}
		}
		return out, true
	}
	return nil, false
}

// bulk answers a GETBULK request for one OID: the next variables after it,
// up to max-repetitions, then endOfMibView.
func (a *fakeAgent) bulk(req *gosnmp.SnmpPacket) []gosnmp.SnmpPDU {
	if len(req.Variables) == 0 {
		return nil
	}
	after := req.Variables[0].Name
	n := int(cmp.Or(req.MaxRepetitions, 10))
	i, found := slices.BinarySearchFunc(a.vars, after, func(v gosnmp.SnmpPDU, oid string) int {
		return compareOIDs(v.Name, oid)
	})
	if found {
		i++
	}
	var out []gosnmp.SnmpPDU
	for ; i < len(a.vars) && len(out) < n; i++ {
		out = append(out, a.vars[i])
	}
	if len(out) < n {
		out = append(out, gosnmp.SnmpPDU{Name: after, Type: gosnmp.EndOfMibView})
	}
	return out
}

func compareOIDs(x, y string) int {
	xs := strings.Split(strings.TrimPrefix(x, "."), ".")
	ys := strings.Split(strings.TrimPrefix(y, "."), ".")
	for i := range min(len(xs), len(ys)) {
		a, _ := strconv.ParseUint(xs[i], 10, 64)
		b, _ := strconv.ParseUint(ys[i], 10, 64)
		if c := cmp.Compare(a, b); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(xs), len(ys))
}

// ifTable returns IF-MIB variables for interfaces, as a router reports them.
func ifTable(rows ...testRow) []gosnmp.SnmpPDU {
	var vars []gosnmp.SnmpPDU
	str := func(oid string, idx uint32, s string) gosnmp.SnmpPDU {
		return gosnmp.SnmpPDU{Name: oid + "." + strconv.FormatUint(uint64(idx), 10), Type: gosnmp.OctetString, Value: []byte(s)}
	}
	gauge := func(oid string, idx uint32, v uint) gosnmp.SnmpPDU {
		return gosnmp.SnmpPDU{Name: oid + "." + strconv.FormatUint(uint64(idx), 10), Type: gosnmp.Gauge32, Value: v}
	}
	for _, r := range rows {
		vars = append(vars, str(oidIfDescr, r.idx, r.descr), gauge(oidIfSpeed, r.idx, r.speed))
		if !r.noIfX {
			vars = append(vars, str(oidIfName, r.idx, r.name), str(oidIfAlias, r.idx, r.alias),
				gauge(oidIfHighSpeed, r.idx, r.highSpeed))
		}
	}
	// Something after the interface tables, as on a real device.
	vars = append(vars, gosnmp.SnmpPDU{Name: ".1.3.6.1.2.1.31.1.5.0", Type: gosnmp.TimeTicks, Value: uint32(0)})
	return vars
}

// systemGroup returns a device's sysDescr.0 and sysObjectID.0.
func systemGroup(objectID, descr string) []gosnmp.SnmpPDU {
	return []gosnmp.SnmpPDU{
		{Name: oidSysDescr, Type: gosnmp.OctetString, Value: []byte(descr)},
		{Name: oidSysObjectID, Type: gosnmp.ObjectIdentifier, Value: "." + objectID},
	}
}

type testRow struct {
	idx                uint32
	name, descr, alias string
	speed, highSpeed   uint
	// noIfX leaves the interface out of ifXTable (no ifName, ifAlias, or
	// ifHighSpeed), as on old devices.
	noIfX bool
}

// routerTable is a small router's interfaces.
var routerTable = ifTable(
	testRow{idx: 1, name: "ether1", descr: "ether1", alias: "ISP uplink", speed: 1_000_000_000, highSpeed: 1000},
	testRow{idx: 2, name: "ether2", descr: "ether2", speed: 1_000_000_000, highSpeed: 1000},
	testRow{idx: 7, name: "bridge", descr: "bridge", alias: "LAN", speed: 0, highSpeed: 0},
	testRow{idx: 12, name: "sfp-sfpplus1", descr: "sfp-sfpplus1", speed: 4_294_967_295, highSpeed: 10000},
)

var routerInterfaces = []Interface{
	{IfIndex: 1, Name: "ether1", Description: "ISP uplink", Speed: 1_000_000_000},
	{IfIndex: 2, Name: "ether2", Speed: 1_000_000_000},
	{IfIndex: 7, Name: "bridge", Description: "LAN"},
	{IfIndex: 12, Name: "sfp-sfpplus1", Speed: 10_000_000_000},
}

// unusedAddr returns a loopback address and port where nothing listens.
func unusedAddr(t *testing.T) netip.AddrPort {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	ap := conn.LocalAddr().(*net.UDPAddr).AddrPort()
	_ = conn.Close()
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}
