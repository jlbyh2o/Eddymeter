// Package querytest provides in-memory name sources for query.Engine, for
// tests and development.
package querytest

import (
	"context"
	"iter"
	"maps"
	"slices"
	"strings"

	"github.com/jlbyh2o/Flowalyzer/internal/query"
)

// ASNames maps AS numbers to names. It implements query.ASNames.
type ASNames map[uint32]string

// ASName implements query.ASNames.
func (m ASNames) ASName(number uint32) string { return m[number] }

// LookupASName implements query.ASNames.
func (m ASNames) LookupASName(name string) []uint32 {
	var out []uint32
	for n, s := range m {
		if strings.EqualFold(s, name) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// ASNames implements query.ASNames.
func (m ASNames) ASNames() iter.Seq2[uint32, string] { return maps.All(m) }

// Services maps service names (lowercase) to ports. It implements
// query.Services.
type Services map[string][]uint16

// LookupServicePorts implements query.Services.
func (m Services) LookupServicePorts(name string) []uint16 {
	return m[strings.ToLower(strings.TrimSpace(name))]
}

// ServiceNames implements query.Services.
func (m Services) ServiceNames() iter.Seq[string] { return maps.Keys(m) }

// Protocols maps protocol keywords (lowercase) to numbers. It implements
// query.Protocols.
type Protocols map[string]uint8

// LookupProtocol implements query.Protocols.
func (m Protocols) LookupProtocol(name string) (uint8, bool) {
	n, ok := m[strings.ToLower(strings.TrimSpace(name))]
	return n, ok
}

// ProtocolNames implements query.Protocols.
func (m Protocols) ProtocolNames() iter.Seq[string] { return maps.Keys(m) }

// Devices is a fixed device list. It implements query.Devices.
type Devices []query.Device

// ListDevices implements query.Devices.
func (d Devices) ListDevices(context.Context) ([]query.Device, error) { return slices.Clone(d), nil }

// Interfaces is a fixed interface list. It implements query.Interfaces.
type Interfaces []query.Interface

// ListInterfaces implements query.Interfaces.
func (l Interfaces) ListInterfaces(context.Context) ([]query.Interface, error) {
	return slices.Clone(l), nil
}

// Labels is a fixed subnet label list. It implements query.SubnetLabels.
type Labels []query.SubnetLabel

// ListSubnetLabels implements query.SubnetLabels.
func (l Labels) ListSubnetLabels(context.Context) ([]query.SubnetLabel, error) {
	return slices.Clone(l), nil
}

// Failing returns err from every list method. It implements query.Devices,
// query.Interfaces, and query.SubnetLabels.
type Failing struct{ Err error }

// ListDevices implements query.Devices.
func (f Failing) ListDevices(context.Context) ([]query.Device, error) { return nil, f.Err }

// ListInterfaces implements query.Interfaces.
func (f Failing) ListInterfaces(context.Context) ([]query.Interface, error) { return nil, f.Err }

// ListSubnetLabels implements query.SubnetLabels.
func (f Failing) ListSubnetLabels(context.Context) ([]query.SubnetLabel, error) { return nil, f.Err }
