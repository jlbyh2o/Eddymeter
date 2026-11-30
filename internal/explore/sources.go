package explore

import (
	"context"
	"iter"
	"slices"
	"strings"

	"github.com/jlbyh2o/Flowalyzer/internal/devices"
	"github.com/jlbyh2o/Flowalyzer/internal/interfaces"
	"github.com/jlbyh2o/Flowalyzer/internal/labels"
	"github.com/jlbyh2o/Flowalyzer/internal/query"
	"github.com/jlbyh2o/Flowalyzer/internal/refdata/iana"
)

// DeviceLister lists devices. *devices.Service implements it.
type DeviceLister interface {
	List(ctx context.Context) ([]devices.View, error)
}

// LabelLister lists subnet labels. *labels.Service implements it.
type LabelLister interface {
	List() []labels.Label
}

// RoleLister returns interface names and roles. *interfaces.Service
// implements it.
type RoleLister interface {
	Roles() *interfaces.RoleSnapshot
}

// SourcesConfig holds what NewSources adapts. Any field may be nil.
type SourcesConfig struct {
	Devices    DeviceLister
	Interfaces RoleLister
	Labels     LabelLister
	// ASNames is usually the *refdata.Manager.
	ASNames query.ASNames
	// IANA returns the current IANA registry, usually
	// (*refdata.Manager).IANA.
	IANA func() *iana.Registry
}

// NewSources returns the filter engine's name sources: approved devices,
// named interfaces, subnet labels, AS names, IANA services and protocols,
// and the built-in country table.
func NewSources(cfg SourcesConfig) query.Sources {
	var src query.Sources
	if cfg.Devices != nil {
		src.Devices = deviceSource{cfg.Devices}
	}
	if cfg.Interfaces != nil {
		src.Interfaces = interfaceSource{cfg.Interfaces}
	}
	if cfg.Labels != nil {
		src.Labels = labelSource{cfg.Labels}
	}
	if cfg.ASNames != nil {
		src.ASNames = cfg.ASNames
	}
	if cfg.IANA != nil {
		src.Services = serviceSource{cfg.IANA}
		src.Protocols = protocolSource{cfg.IANA}
	}
	src.Countries = query.EmbeddedCountries()
	return src
}

// deviceSource lists approved devices.
type deviceSource struct{ l DeviceLister }

func (s deviceSource) ListDevices(ctx context.Context) ([]query.Device, error) {
	views, err := s.l.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]query.Device, 0, len(views))
	for _, v := range views {
		if v.Status != devices.StatusApproved {
			continue
		}
		out = append(out, query.Device{ID: v.ID, Name: v.Name, Addr: v.Addr})
	}
	return out, nil
}

// interfaceSource lists interfaces that have a name. Interfaces without one
// can still be filtered by ifIndex.
type interfaceSource struct{ l RoleLister }

func (s interfaceSource) ListInterfaces(context.Context) ([]query.Interface, error) {
	snap := s.l.Roles()
	if snap == nil {
		return nil, nil
	}
	entries := snap.Entries()
	out := make([]query.Interface, 0, len(entries))
	for _, e := range entries {
		if e.Name == "" {
			continue
		}
		out = append(out, query.Interface{Device: e.DeviceID, IfIndex: e.IfIndex, Name: e.Name, Description: e.Description})
	}
	return out, nil
}

type labelSource struct{ l LabelLister }

func (s labelSource) ListSubnetLabels(context.Context) ([]query.SubnetLabel, error) {
	ls := s.l.List()
	out := make([]query.SubnetLabel, len(ls))
	for i, l := range ls {
		out[i] = query.SubnetLabel{ID: l.ID, Name: l.Name, Prefixes: slices.Clone(l.CIDRs)}
	}
	return out, nil
}

// serviceSource looks up IANA service names.
type serviceSource struct{ reg func() *iana.Registry }

func (s serviceSource) LookupServicePorts(name string) []uint16 {
	var out []uint16
	for _, k := range s.reg().LookupService(name) {
		out = append(out, k.Port)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (s serviceSource) ServiceNames() iter.Seq[string] {
	return func(yield func(string) bool) {
		seen := map[string]bool{}
		for svc := range s.reg().Services() {
			n := strings.ToLower(svc.Name)
			if n == "" || seen[n] {
				continue
			}
			seen[n] = true
			if !yield(n) {
				return
			}
		}
	}
}

// protocolSource looks up IANA protocol keywords.
type protocolSource struct{ reg func() *iana.Registry }

func (s protocolSource) LookupProtocol(name string) (uint8, bool) {
	return s.reg().LookupProtocol(name)
}

func (s protocolSource) ProtocolNames() iter.Seq[string] {
	return func(yield func(string) bool) {
		for p := range s.reg().Protocols() {
			if p.Keyword == "" {
				continue
			}
			if !yield(strings.ToLower(p.Keyword)) {
				return
			}
		}
	}
}
