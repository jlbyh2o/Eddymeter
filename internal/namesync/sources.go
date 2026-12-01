package namesync

import (
	"iter"
	"net/netip"
	"slices"

	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/interfaces"
	"github.com/jlbyh2o/Eddymeter/internal/labels"
	"github.com/jlbyh2o/Eddymeter/internal/query"
)

// DeviceNames is the device service's view of named devices.
type DeviceNames interface {
	Names() *devices.NameSnapshot
}

// InterfaceRoles is the interface service's view of names and roles.
type InterfaceRoles interface {
	Roles() *interfaces.RoleSnapshot
}

// LabelSnapshots is the subnet label service's view of its labels.
type LabelSnapshots interface {
	Snapshot() *labels.Snapshot
}

// ASNameSource is the reference data manager's view of AS names.
type ASNameSource interface {
	ASNames() iter.Seq2[uint32, string]
	ASNamesChanged() <-chan struct{}
}

// ServiceSources returns the sources for Eddymeter's services. Any of them
// may be nil.
func ServiceSources(d DeviceNames, i InterfaceRoles, l LabelSnapshots, as ASNameSource) Sources {
	var src Sources
	if d != nil {
		src.Devices = DevicesFrom(d)
	}
	if i != nil {
		src.Interfaces = InterfacesFrom(i)
	}
	if l != nil {
		src.Subnets = SubnetsFrom(l)
		src.Labels = LabelsFrom(l)
	}
	if as != nil {
		src.ASNames = ASNamesFrom(as)
	}
	return src
}

// DevicesFrom watches the named devices' names, addresses, and direction
// settings.
func DevicesFrom(d DeviceNames) Watch[Device] {
	return func() ([]Device, <-chan struct{}) {
		snap := d.Names()
		entries := snap.Entries()
		out := make([]Device, len(entries))
		for i, e := range entries {
			out[i] = Device{ID: e.ID, Name: e.Name, Addr: e.Addr, DirectionFrom: string(e.DirectionFrom)}
		}
		return out, snap.Replaced()
	}
}

// InterfacesFrom watches interface names and roles. Suggested roles count:
// until an admin confirms or changes them, they are the roles in effect.
func InterfacesFrom(i InterfaceRoles) Watch[Interface] {
	return func() ([]Interface, <-chan struct{}) {
		snap := i.Roles()
		entries := snap.Entries()
		out := make([]Interface, len(entries))
		for n, e := range entries {
			out[n] = Interface{
				DeviceID:    e.DeviceID,
				IfIndex:     e.IfIndex,
				Name:        e.Name,
				Description: e.Description,
				Role:        string(e.Role),
			}
		}
		return out, snap.Replaced()
	}
}

// SubnetsFrom watches the subnet label networks.
func SubnetsFrom(l LabelSnapshots) Watch[Subnet] {
	return func() ([]Subnet, <-chan struct{}) {
		snap := l.Snapshot()
		entries := snap.Entries()
		out := make([]Subnet, len(entries))
		for i, e := range entries {
			out[i] = Subnet{Prefix: e.CIDR, LabelID: e.LabelID, Internal: e.Internal}
		}
		return out, snap.Replaced()
	}
}

// LabelsFrom watches the subnet label names.
func LabelsFrom(l LabelSnapshots) Watch[Label] {
	return func() ([]Label, <-chan struct{}) {
		snap := l.Snapshot()
		list := snap.List()
		out := make([]Label, len(list))
		for i, lb := range list {
			out[i] = Label{ID: lb.ID, Name: lb.Name}
		}
		return out, snap.Replaced()
	}
}

// ASNamesFrom watches the AS names of the reference data.
func ASNamesFrom(as ASNameSource) Watch[AS] {
	return func() ([]AS, <-chan struct{}) {
		changed := as.ASNamesChanged()
		var out []AS
		for n, name := range as.ASNames() {
			out = append(out, AS{Number: n, Name: name})
		}
		return out, changed
	}
}

// withInternalNetworks adds query.InternalNetworks to the subnet label
// networks of w, which may be nil, as internal networks without a label,
// except where a label has the same network.
func withInternalNetworks(w Watch[Subnet]) Watch[Subnet] {
	return func() ([]Subnet, <-chan struct{}) {
		var (
			rows    []Subnet
			changed <-chan struct{}
		)
		if w != nil {
			rows, changed = w()
		}
		labeled := make(map[string]bool, len(rows))
		for _, r := range rows {
			labeled[prefixKey(r.Prefix)] = true
		}
		out := slices.Clone(rows)
		for _, p := range query.InternalNetworks() {
			if !labeled[prefixKey(p)] {
				out = append(out, Subnet{Prefix: p, Internal: true})
			}
		}
		return out, changed
	}
}

// ipv6 returns an address as the IPv6 ClickHouse stores: IPv4 as
// IPv4-mapped, and an invalid address as "::".
func ipv6(a netip.Addr) netip.Addr {
	if !a.IsValid() {
		return netip.IPv6Unspecified()
	}
	return netip.AddrFrom16(a.As16())
}

// prefixKey returns a prefix as an IP_TRIE key: IPv4 networks as IPv4 (an
// IPv4-mapped IPv6 network is unmapped), IPv6 networks as IPv6. ClickHouse
// matches IPv4 keys against IPv4-mapped IPv6 addresses, which is how the
// flows table stores IPv4.
func prefixKey(p netip.Prefix) string {
	p = p.Masked()
	if a := p.Addr(); a.Is4In6() && p.Bits() >= 96 {
		p = netip.PrefixFrom(a.Unmap(), p.Bits()-96)
	}
	return p.String()
}
