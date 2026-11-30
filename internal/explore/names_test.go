package explore

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/devices"
	"github.com/jlbyh2o/Flowalyzer/internal/interfaces"
	"github.com/jlbyh2o/Flowalyzer/internal/interfaces/interfacestest"
	"github.com/jlbyh2o/Flowalyzer/internal/labels"
	"github.com/jlbyh2o/Flowalyzer/internal/query"
	"github.com/jlbyh2o/Flowalyzer/internal/query/querytest"
	"github.com/jlbyh2o/Flowalyzer/internal/refdata/iana"
)

func testNamer(devs querytest.Devices, ifaces querytest.Interfaces) *namer {
	return newNamer(context.Background(), query.Sources{
		ASNames:    querytest.ASNames{13335: "Cloudflare"},
		Countries:  query.EmbeddedCountries(),
		Devices:    devs,
		Interfaces: ifaces,
		Labels: querytest.Labels{
			{ID: 12, Name: "Accounting", Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.20.0/24")}},
			{ID: 13, Name: "Office", Prefixes: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}},
		},
	}, nil)
}

func TestGroupValues(t *testing.T) {
	one := querytest.Devices{{ID: 1, Name: "Main Router"}}
	two := querytest.Devices{{ID: 1, Name: "Main Router"}, {ID: 2, Name: "Branch"}}
	ifaces := querytest.Interfaces{
		{Device: 1, IfIndex: 1, Name: "ether1", Description: "ISP Uplink"},
		{Device: 2, IfIndex: 1, Name: "ether1"},
		{Device: 1, IfIndex: 2, Name: "ether2"},
	}
	for _, c := range []struct {
		field, raw string
		devs       querytest.Devices
		want       GroupValue
	}{
		{"internal.host", "::ffff:10.0.20.15", one,
			GroupValue{Value: "10.0.20.15", Name: "Accounting", Label: "10.0.20.15 (Accounting)",
				Filter: "internal.host = 10.0.20.15", Exclude: "internal.host != 10.0.20.15"}},
		{"internal.host", "::", one,
			GroupValue{Label: "(none)", Filter: "internal.host = none", Exclude: "internal.host != none"}},
		{"src.addr", "2001:db8::1", one,
			GroupValue{Value: "2001:db8::1", Label: "2001:db8::1", Filter: "src.addr = 2001:db8::1", Exclude: "src.addr != 2001:db8::1"}},
		{"service", "443", one,
			GroupValue{Value: "443", Name: "HTTPS", Label: "443 (HTTPS)", Filter: "service = 443", Exclude: "service != 443"}},
		{"dst.port", "61000", one,
			GroupValue{Value: "61000", Label: "61000", Filter: "dst.port = 61000", Exclude: "dst.port != 61000"}},
		{"remote.as", "13335", one,
			GroupValue{Value: "13335", Name: "Cloudflare", Label: "AS13335 Cloudflare", Filter: "remote.as = 13335", Exclude: "remote.as != 13335"}},
		{"remote.as", "0", one,
			GroupValue{Value: "0", Label: "Unknown AS", Filter: "remote.as = 0", Exclude: "remote.as != 0"}},
		{"remote.country", "DE", one,
			GroupValue{Value: "DE", Name: "Germany", Label: "Germany (DE)", Filter: "remote.country = DE", Exclude: "remote.country != DE"}},
		{"remote.country", "", one,
			GroupValue{Label: "Unknown country", Filter: "remote.country = none", Exclude: "remote.country != none"}},
		{"internal.subnet", "12", one,
			GroupValue{Value: "12", Name: "Accounting", Label: "Accounting", Filter: "internal.subnet = Accounting", Exclude: "internal.subnet != Accounting"}},
		{"internal.subnet", "0", one,
			GroupValue{Label: "(no label)", Filter: "internal.subnet = none", Exclude: "internal.subnet != none"}},
		{"internal.subnet", "99", one, GroupValue{Value: "99", Label: "Deleted label #99"}},
		{"device", "1", one,
			GroupValue{Value: "1", Name: "Main Router", Label: "Main Router", Filter: `device = "Main Router"`, Exclude: `device != "Main Router"`}},
		{"device", "7", one, GroupValue{Value: "7", Label: "Device #7"}},
		{"direction", "outbound", one,
			GroupValue{Value: "outbound", Label: "Outbound", Filter: "direction = outbound", Exclude: "direction != outbound"}},
		{"ip.version", "6", one,
			GroupValue{Value: "6", Label: "IPv6", Filter: "ip.version = 6", Exclude: "ip.version != 6"}},
		{"protocol", "17", one,
			GroupValue{Value: "17", Name: "UDP", Label: "UDP", Filter: "protocol = 17", Exclude: "protocol != 17"}},
		{"src.vlan", "0", one, GroupValue{Label: "(none)", Filter: "src.vlan = none", Exclude: "src.vlan != none"}},
		{"src.vlan", "20", one, GroupValue{Value: "20", Label: "20", Filter: "src.vlan = 20", Exclude: "src.vlan != 20"}},
		{"tcp.flags", "18", one, GroupValue{Value: "18", Label: "syn+ack", Filter: "tcp.flags = syn+ack", Exclude: "tcp.flags != syn+ack"}},
		{"src.mac", "73588229205", one,
			GroupValue{Value: "00:11:22:33:44:55", Label: "00:11:22:33:44:55", Filter: "src.mac = 00:11:22:33:44:55", Exclude: "src.mac != 00:11:22:33:44:55"}},
		// Interfaces: named, unnamed, the router, and with several devices.
		{"in.if", "(1,2)", one,
			GroupValue{Value: "2", Name: "ether2", Label: "ether2", Filter: "in.if = ether2", Exclude: "in.if != ether2"}},
		{"in.if", "(1,1)", one,
			GroupValue{Value: "1", Name: "ether1", Label: "ether1 – ISP Uplink", Filter: `in.if = "Main Router/ether1"`, Exclude: `in.if != "Main Router/ether1"`}},
		{"in.if", "(1,1)", two,
			GroupValue{Value: "1", Name: "ether1", Label: "Main Router/ether1 – ISP Uplink", Filter: `in.if = "Main Router/ether1"`, Exclude: `in.if != "Main Router/ether1"`}},
		{"out.if", "(1,9)", one,
			GroupValue{Value: "9", Label: "ifIndex 9", Filter: "out.if = 9", Exclude: "out.if != 9"}},
		{"out.if", "(2,9)", two,
			GroupValue{Value: "9", Label: "Branch/ifIndex 9", Filter: "device = Branch and out.if = 9", Exclude: "not (device = Branch and out.if = 9)"}},
		{"out.if", "(1,0)", one,
			GroupValue{Value: "0", Name: "router", Label: "router (the device itself)", Filter: "out.if = router", Exclude: "out.if != router"}},
		{"out.if", "(7,3)", two, GroupValue{Value: "3", Label: "Device #7/ifIndex 3"}},
		{"out.if", "bad", one, GroupValue{Value: "bad", Label: "bad"}},
		{"service", "x", one, GroupValue{Value: "x", Label: "x"}},
	} {
		f, ok := query.LookupField(c.field)
		if !ok {
			t.Fatal(c.field)
		}
		if got := testNamer(c.devs, ifaces).value(f, c.raw); got != c.want {
			t.Errorf("%s %q:\n got %+v\nwant %+v", c.field, c.raw, got, c.want)
		}
	}
}

// Group value filters parse back to the value they came from.
func TestGroupValueFiltersParse(t *testing.T) {
	src := query.Sources{
		Devices:    querytest.Devices{{ID: 1, Name: "Main Router"}, {ID: 2, Name: "Branch"}},
		Interfaces: querytest.Interfaces{{Device: 1, IfIndex: 1, Name: "ether1"}, {Device: 2, IfIndex: 1, Name: "ether1"}},
		Labels:     querytest.Labels{{ID: 12, Name: "Accounting"}},
	}
	n := newNamer(context.Background(), src, nil)
	eng := query.NewEngine(src)
	for _, c := range [][2]string{{"in.if", "(1,1)"}, {"out.if", "(2,4)"}, {"internal.subnet", "12"}, {"device", "2"}, {"remote.country", ""}} {
		f, _ := query.LookupField(c[0])
		gv := n.value(f, c[1])
		for _, text := range []string{gv.Filter, gv.Exclude} {
			res, err := eng.Analyze(context.Background(), text)
			if err != nil || !res.OK() || res.Canonical != text {
				t.Errorf("%s %q: %q -> %q %v %v", c[0], c[1], text, res.Canonical, err, res.Problems)
			}
		}
	}
}

type fakeDevices []devices.View

func (f fakeDevices) List(context.Context) ([]devices.View, error) { return f, nil }

type failingDevices struct{}

func (failingDevices) List(context.Context) ([]devices.View, error) { return nil, errors.New("down") }

type fakeLabels []labels.Label

func (f fakeLabels) List() []labels.Label { return f }

func TestSources(t *testing.T) {
	ctx := context.Background()
	src := NewSources(SourcesConfig{
		Devices: fakeDevices{
			{Device: devices.Device{ID: 1, Name: "Main Router", Addr: netip.MustParseAddr("192.0.2.1"), Status: devices.StatusApproved}},
			{Device: devices.Device{ID: 2, Addr: netip.MustParseAddr("192.0.2.2"), Status: devices.StatusPending}},
			{Device: devices.Device{ID: 3, Name: "Old", Addr: netip.MustParseAddr("192.0.2.3"), Status: devices.StatusIgnored}},
		},
		Labels: fakeLabels{{ID: 12, Name: "Accounting", CIDRs: []netip.Prefix{netip.MustParsePrefix("10.0.20.0/24")}}},
		IANA:   iana.Embedded,
	})
	devs, err := src.Devices.ListDevices(ctx)
	if err != nil || len(devs) != 1 || devs[0].Name != "Main Router" {
		t.Errorf("devices %v %v", devs, err)
	}
	labs, _ := src.Labels.ListSubnetLabels(ctx)
	if len(labs) != 1 || labs[0].Prefixes[0].String() != "10.0.20.0/24" {
		t.Errorf("labels %v", labs)
	}
	if p := src.Services.LookupServicePorts("HTTPS"); !slices.Equal(p, []uint16{443}) {
		t.Errorf("https ports %v", p)
	}
	if p := src.Services.LookupServicePorts("domain"); !slices.Equal(p, []uint16{53}) {
		t.Errorf("domain ports %v", p)
	}
	names := slices.Collect(src.Services.ServiceNames())
	if !slices.Contains(names, "https") || len(names) < 1000 {
		t.Errorf("%d service names", len(names))
	}
	if n, ok := src.Protocols.LookupProtocol("ICMPv6"); !ok || n != 58 {
		t.Errorf("icmpv6 = %d %v", n, ok)
	}
	if !slices.Contains(slices.Collect(src.Protocols.ProtocolNames()), "tcp") {
		t.Error("no tcp")
	}
	if src.ASNames != nil || src.Interfaces != nil || src.Countries == nil {
		t.Errorf("sources %+v", src)
	}

	// The engine resolves names through them.
	eng := query.NewEngine(src)
	res, err := eng.Analyze(ctx, `device = "main router" and service = https and protocol = icmpv6 and src.subnet = accounting`)
	if err != nil || !res.OK() {
		t.Fatalf("%v %v", err, res.Problems)
	}
	res, _ = eng.Analyze(ctx, `device = Old`)
	if res.OK() {
		t.Error("an ignored device resolved")
	}
	if _, err := query.NewEngine(NewSources(SourcesConfig{Devices: failingDevices{}})).Analyze(ctx, "device = x"); err == nil {
		t.Error("no error from a failing source")
	}
}

func TestInterfaceSource(t *testing.T) {
	ctx := context.Background()
	store := interfacestest.NewStore()
	store.AddDevice(1)
	now := time.Now()
	err := store.RecordActivity(ctx, []interfaces.Activity{
		{Key: interfaces.Key{DeviceID: 1, IfIndex: 1}, FirstSeen: now, LastSeen: now},
		{Key: interfaces.Key{DeviceID: 1, IfIndex: 2}, FirstSeen: now, LastSeen: now},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetName(ctx, interfaces.Key{DeviceID: 1, IfIndex: 1}, "ether1", now); err != nil {
		t.Fatal(err)
	}
	svc := interfaces.New(interfaces.Options{Store: store})
	if err := svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	src := NewSources(SourcesConfig{Interfaces: svc})
	got, err := src.Interfaces.ListInterfaces(ctx)
	if err != nil || len(got) != 1 || got[0] != (query.Interface{Device: 1, IfIndex: 1, Name: "ether1"}) {
		t.Fatalf("interfaces %+v %v", got, err)
	}
}
