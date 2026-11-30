package explore

import (
	"context"
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"github.com/jlbyh2o/Flowalyzer/internal/query"
	"github.com/jlbyh2o/Flowalyzer/internal/refdata/iana"
)

// GroupValue is one dimension's value of a result row.
type GroupValue struct {
	// Value is the raw value as text: an address, a number, a code, or an
	// enum value. It is "" for "no value" (none).
	Value string `json:"value"`
	// Name is the friendly name of the value, if known (an AS name, a
	// service, a subnet label, a device or interface name).
	Name string `json:"name,omitempty"`
	// Label is the value for display, combining Value and Name, such as
	// "AS13335 Cloudflare" or "10.0.20.15 (Accounting)".
	Label string `json:"label"`
	// Filter is filter text that matches this value, such as
	// `internal.host = 10.0.20.15`, for adding a filter chip. Exclude is
	// its negation. Both are "" if the value can't be written as a filter
	// (a deleted subnet label, for example).
	Filter  string `json:"filter,omitempty"`
	Exclude string `json:"exclude,omitempty"`
}

// namer resolves raw group values to names for one query. It loads each
// kind of name at most once.
type namer struct {
	ctx  context.Context
	src  query.Sources
	iana func() *iana.Registry

	devices  map[uint32]query.Device
	ifaces   map[query.IfaceRef]query.Interface
	ifNames  map[string]int // interface name -> number of devices that have it
	labels   []query.SubnetLabel
	labelIDs map[uint32]string
}

func newNamer(ctx context.Context, src query.Sources, reg func() *iana.Registry) *namer {
	return &namer{ctx: ctx, src: src, iana: reg}
}

func (n *namer) device(id uint32) (query.Device, bool) {
	if n.devices == nil {
		n.devices = map[uint32]query.Device{}
		if n.src.Devices != nil {
			if l, err := n.src.Devices.ListDevices(n.ctx); err == nil {
				for _, d := range l {
					n.devices[d.ID] = d
				}
			}
		}
	}
	d, ok := n.devices[id]
	return d, ok
}

func (n *namer) iface(ref query.IfaceRef) (query.Interface, bool) {
	if n.ifaces == nil {
		n.ifaces = map[query.IfaceRef]query.Interface{}
		n.ifNames = map[string]int{}
		if n.src.Interfaces != nil {
			if l, err := n.src.Interfaces.ListInterfaces(n.ctx); err == nil {
				for _, f := range l {
					n.ifaces[query.IfaceRef{Device: f.Device, IfIndex: f.IfIndex}] = f
					n.ifNames[strings.ToLower(f.Name)]++
				}
			}
		}
	}
	f, ok := n.ifaces[ref]
	return f, ok
}

func (n *namer) loadLabels() {
	if n.labelIDs != nil {
		return
	}
	n.labelIDs = map[uint32]string{}
	if n.src.Labels != nil {
		if l, err := n.src.Labels.ListSubnetLabels(n.ctx); err == nil {
			n.labels = l
			for _, x := range l {
				n.labelIDs[x.ID] = x.Name
			}
		}
	}
}

func (n *namer) label(id uint32) (string, bool) {
	n.loadLabels()
	name, ok := n.labelIDs[id]
	return name, ok
}

// subnetOf returns the most specific subnet label covering addr.
func (n *namer) subnetOf(addr netip.Addr) string {
	n.loadLabels()
	best, bits := "", -1
	for _, l := range n.labels {
		for _, p := range l.Prefixes {
			if p.Contains(addr) && p.Bits() > bits {
				best, bits = l.Name, p.Bits()
			}
		}
	}
	return best
}

func (n *namer) registry() *iana.Registry {
	if n.iana == nil {
		return iana.Embedded()
	}
	return n.iana()
}

// filterFor returns filter text matching one value of a field, and its
// negation.
func filterFor(field string, v query.Value) (string, string) {
	include := query.Render(&query.Filter{Expr: &query.Cmp{Field: field, Op: query.OpEq, Values: []query.Value{v}}})
	exclude := query.Render(&query.Filter{Expr: &query.Cmp{Field: field, Op: query.OpNe, Values: []query.Value{v}}})
	return include, exclude
}

// enumLabels are the display names of directions and interface roles.
var enumLabels = map[string]string{
	"outbound":   "Outbound",
	"inbound":    "Inbound",
	"internal":   "Internal",
	"router":     "Router",
	"transit":    "Transit",
	"ignored":    "Ignored",
	"unknown":    "Unknown",
	"lan":        "LAN",
	"wan":        "WAN",
	"ignore":     "Ignore",
	"unassigned": "Unassigned",
}

const noneLabel = "(none)"

// value resolves the raw text of a group value, as returned by toString()
// of the field's group expression.
func (n *namer) value(f query.Field, raw string) GroupValue {
	gv := GroupValue{Value: raw, Label: raw}
	setFilter := func(v query.Value) { gv.Filter, gv.Exclude = filterFor(f.Name, v) }
	none := func(label string) {
		gv.Value, gv.Label = "", label
		if f.AcceptsNone {
			setFilter(query.Value{Kind: query.KindNone})
		}
	}
	// num parses the raw value as an unsigned integer of the field's
	// size, so conversions to that size are safe.
	num := func(bits int) (uint64, bool) {
		u, err := strconv.ParseUint(raw, 10, bits)
		return u, err == nil
	}

	switch f.Type {
	case query.TypeAddr:
		a, err := netip.ParseAddr(raw)
		if err != nil {
			return gv
		}
		a = a.Unmap()
		if a.IsUnspecified() && f.AcceptsNone {
			none(noneLabel)
			return gv
		}
		gv.Value, gv.Label = a.String(), a.String()
		if s := n.subnetOf(a); s != "" {
			gv.Name = s
			gv.Label = a.String() + " (" + s + ")"
		}
		setFilter(query.Value{Kind: query.KindIP, Addr: a})
	case query.TypePort:
		p, ok := num(16)
		if !ok {
			return gv
		}
		reg := n.registry()
		port := uint16(p) //nolint:gosec // Parsed as 16 bits.
		name := reg.ServiceName(iana.ProtocolTCP, port)
		if name == "" {
			name = reg.ServiceName(iana.ProtocolUDP, port)
		}
		if name != "" {
			gv.Name, gv.Label = name, raw+" ("+name+")"
		}
		setFilter(query.Value{Kind: query.KindNum, Num: p})
	case query.TypeASN:
		as, ok := num(32)
		if !ok {
			return gv
		}
		gv.Label = "AS" + raw
		if as == 0 {
			gv.Label = "Unknown AS"
		} else if n.src.ASNames != nil {
			asn := uint32(as) //nolint:gosec // Parsed as 32 bits.
			if name := n.src.ASNames.ASName(asn); name != "" {
				gv.Name, gv.Label = name, gv.Label+" "+name
			}
		}
		setFilter(query.Value{Kind: query.KindNum, Num: as})
	case query.TypeCountry:
		if raw == "" {
			none("Unknown country")
			return gv
		}
		if n.src.Countries != nil {
			if name := n.src.Countries.CountryName(raw); name != "" {
				gv.Name, gv.Label = name, name+" ("+raw+")"
			}
		}
		setFilter(query.Value{Kind: query.KindName, Str: raw})
	case query.TypeLabel:
		id, ok := num(32)
		if !ok {
			return gv
		}
		if id == 0 {
			none("(no label)")
			return gv
		}
		labelID := uint32(id) //nolint:gosec // Parsed as 32 bits.
		name, ok := n.label(labelID)
		if !ok {
			gv.Label = "Deleted label #" + raw
			return gv
		}
		gv.Name, gv.Label = name, name
		setFilter(query.Value{Kind: query.KindLabel, ID: labelID, Str: name})
	case query.TypeDevice:
		id, ok := num(32)
		if !ok {
			return gv
		}
		d, ok := n.device(uint32(id)) //nolint:gosec // Parsed as 32 bits.
		if !ok {
			gv.Label = "Device #" + raw
			return gv
		}
		gv.Name, gv.Label = d.Name, d.Name
		setFilter(query.Value{Kind: query.KindDevice, ID: d.ID, Str: d.Name})
	case query.TypeIface:
		n.ifaceValue(f, raw, &gv)
	case query.TypeEnum:
		gv.Label = raw
		if l, ok := enumLabels[raw]; ok {
			gv.Label = l
		} else if f.Name == "ip.version" {
			gv.Label = "IPv" + raw
		}
		setFilter(query.Value{Kind: query.KindEnum, Str: raw})
	case query.TypeProto:
		p, ok := num(8)
		if !ok {
			return gv
		}
		proto := uint8(p) //nolint:gosec // Parsed as 8 bits.
		if name := n.registry().ProtocolName(proto); name != "" {
			gv.Name, gv.Label = name, name
		}
		setFilter(query.Value{Kind: query.KindNum, Num: p})
	case query.TypeUint:
		v, ok := num(64)
		if !ok {
			return gv
		}
		if v == 0 && f.AcceptsNone {
			none(noneLabel)
			return gv
		}
		setFilter(query.Value{Kind: query.KindNum, Num: v})
	case query.TypeFlags:
		v, ok := num(64)
		if !ok {
			return gv
		}
		val := query.Value{Kind: query.KindNum, Num: v}
		gv.Label = query.ValueText(f.Name, val)
		setFilter(val)
	case query.TypeMAC:
		v, ok := num(64)
		if !ok {
			return gv
		}
		val := query.Value{Kind: query.KindMAC, Num: v}
		gv.Value = query.ValueText(f.Name, val)
		gv.Label = gv.Value
		setFilter(val)
	}
	return gv
}

// ifaceValue resolves an interface group value: "(device_id,ifIndex)".
func (n *namer) ifaceValue(f query.Field, raw string, gv *GroupValue) {
	dev, idx, ok := parsePair(raw)
	if !ok {
		return
	}
	// An interface of a device that isn't approved (or was deleted) can't
	// be narrowed to that device in a filter, so it gets no filter.
	devName := ""
	if d, ok := n.device(dev); ok {
		devName = d.Name
	}
	known := devName != ""
	devFilter := ""
	if devName != "" {
		devFilter, _ = filterFor("device", query.Value{Kind: query.KindDevice, ID: dev, Str: devName})
	}
	qualify := func(s string) string {
		if !known {
			return fmt.Sprintf("Device #%d/%s", dev, s)
		}
		if len(n.devices) <= 1 {
			return s
		}
		return devName + "/" + s
	}
	combine := func(ifFilter, ifExclude string) {
		if !known {
			return
		}
		if len(n.devices) <= 1 {
			gv.Filter, gv.Exclude = ifFilter, ifExclude
		} else {
			gv.Filter = devFilter + " and " + ifFilter
			gv.Exclude = "not (" + gv.Filter + ")"
		}
	}
	gv.Value = strconv.FormatUint(uint64(idx), 10)
	if idx == 0 {
		gv.Name, gv.Label = "router", qualify("router (the device itself)")
		combine(filterFor(f.Name, query.Value{Kind: query.KindNum, Num: 0}))
		return
	}
	if itf, ok := n.iface(query.IfaceRef{Device: dev, IfIndex: idx}); ok {
		disp := itf.Name
		if n.ifNames[strings.ToLower(itf.Name)] > 1 && devName != "" {
			disp = devName + "/" + itf.Name
		}
		gv.Name = itf.Name
		gv.Label = qualify(itf.Name)
		if itf.Description != "" {
			gv.Label += " – " + itf.Description
		}
		if known || n.ifNames[strings.ToLower(itf.Name)] == 1 {
			gv.Filter, gv.Exclude = filterFor(f.Name, query.Value{Kind: query.KindIface,
				Iface: query.IfaceRef{Device: dev, IfIndex: idx}, Str: disp})
		}
		return
	}
	gv.Label = qualify(fmt.Sprintf("ifIndex %d", idx))
	combine(filterFor(f.Name, query.Value{Kind: query.KindNum, Num: uint64(idx)}))
}

// parsePair parses ClickHouse's text form of a (UInt32, UInt32) tuple.
func parsePair(s string) (uint32, uint32, bool) {
	s = strings.TrimSuffix(strings.TrimPrefix(s, "("), ")")
	a, b, ok := strings.Cut(s, ",")
	if !ok {
		return 0, 0, false
	}
	x, err1 := strconv.ParseUint(strings.TrimSpace(a), 10, 32)
	y, err2 := strconv.ParseUint(strings.TrimSpace(b), 10, 32)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return uint32(x), uint32(y), true
}
