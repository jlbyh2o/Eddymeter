package query

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// Engine checks, renders, and compiles filters, resolving names through its
// Sources. It is safe for concurrent use.
type Engine struct {
	src Sources
}

// NewEngine returns an Engine that resolves names through src.
func NewEngine(src Sources) *Engine {
	if src.Countries == nil {
		src.Countries = EmbeddedCountries()
	}
	return &Engine{src: src}
}

// Result is the outcome of checking a filter.
type Result struct {
	// Filter is the checked AST, with typed values and entity IDs. It is nil
	// if the text has a syntax error. It is set even when Problems has
	// errors, but then can't be compiled.
	Filter *Filter
	// Canonical is the canonical text of Filter ("" if Filter is nil or
	// matches everything).
	Canonical string
	// Problems lists errors and notices, with positions in the checked
	// text (UTF-16 offsets).
	Problems []Problem
	// FieldsUsed lists the fields the filter uses, in order of first use.
	FieldsUsed []string
	// NeedsRaw is true if a field isn't available in the hourly rollup, so
	// the filter needs raw flow records.
	NeedsRaw bool
}

// OK reports whether the filter has no errors.
func (r *Result) OK() bool {
	return r.Filter != nil && !HasErrors(r.Problems)
}

// Analyze parses and checks filter text. A syntax error or an invalid name
// is reported in Result.Problems; the error is only for failures to load
// names from the sources.
func (e *Engine) Analyze(ctx context.Context, text string) (*Result, error) {
	f, p := parse(text)
	if p != nil {
		return &Result{Problems: toUTF16(text, []Problem{*p})}, nil
	}
	s := e.session(ctx)
	checked, problems := s.checkFilter(f)
	if s.err != nil {
		return nil, s.err
	}
	return newResult(checked, toUTF16(text, problems)), nil
}

// Check checks a filter AST, such as one decoded from JSON: it types
// unchecked values, verifies that entities still exist, and refreshes their
// names. Problems carry no positions.
func (e *Engine) Check(ctx context.Context, f *Filter) (*Result, error) {
	s := e.session(ctx)
	checked, problems := s.checkFilter(f)
	if s.err != nil {
		return nil, s.err
	}
	for i := range problems {
		problems[i].Start, problems[i].End, problems[i].Fixes = 0, 0, nil
	}
	return newResult(checked, problems), nil
}

func newResult(f *Filter, problems []Problem) *Result {
	r := &Result{Filter: f, Canonical: Render(f), Problems: problems}
	seen := map[string]bool{}
	if f != nil {
		walk(f.Expr, func(c *Cmp) {
			fd, ok := fieldsByName[c.Field]
			if !ok || seen[c.Field] {
				return
			}
			seen[c.Field] = true
			r.FieldsUsed = append(r.FieldsUsed, c.Field)
			if !fd.Rollup {
				r.NeedsRaw = true
			}
		})
	}
	return r
}

// session holds the names loaded for one Engine call.
type session struct {
	ctx context.Context
	src Sources
	err error // first error loading names

	devices    []Device
	devLoaded  bool
	ifaces     []Interface
	ifLoaded   bool
	labels     []SubnetLabel
	labLoaded  bool
	devByID    map[uint32]*Device
	labelByID  map[uint32]*SubnetLabel
	ifaceByRef map[IfaceRef]*Interface
}

func (e *Engine) session(ctx context.Context) *session {
	return &session{ctx: ctx, src: e.src}
}

func (s *session) loadDevices() []Device {
	if !s.devLoaded {
		s.devLoaded = true
		s.devByID = map[uint32]*Device{}
		if s.src.Devices != nil {
			d, err := s.src.Devices.ListDevices(s.ctx)
			if err != nil {
				s.setErr(fmt.Errorf("list devices: %w", err))
			}
			s.devices = d
			for i := range s.devices {
				s.devByID[s.devices[i].ID] = &s.devices[i]
			}
		}
	}
	return s.devices
}

func (s *session) loadInterfaces() []Interface {
	if !s.ifLoaded {
		s.ifLoaded = true
		s.ifaceByRef = map[IfaceRef]*Interface{}
		if s.src.Interfaces != nil {
			l, err := s.src.Interfaces.ListInterfaces(s.ctx)
			if err != nil {
				s.setErr(fmt.Errorf("list interfaces: %w", err))
			}
			s.ifaces = l
			for i := range s.ifaces {
				f := &s.ifaces[i]
				s.ifaceByRef[IfaceRef{f.Device, f.IfIndex}] = f
			}
		}
	}
	return s.ifaces
}

func (s *session) loadLabels() []SubnetLabel {
	if !s.labLoaded {
		s.labLoaded = true
		s.labelByID = map[uint32]*SubnetLabel{}
		if s.src.Labels != nil {
			l, err := s.src.Labels.ListSubnetLabels(s.ctx)
			if err != nil {
				s.setErr(fmt.Errorf("list subnet labels: %w", err))
			}
			s.labels = l
			for i := range s.labels {
				s.labelByID[s.labels[i].ID] = &s.labels[i]
			}
		}
	}
	return s.labels
}

func (s *session) setErr(err error) {
	if s.err == nil {
		s.err = err
	}
}

func (s *session) device(id uint32) (*Device, bool) {
	s.loadDevices()
	d, ok := s.devByID[id]
	return d, ok
}

func (s *session) label(id uint32) (*SubnetLabel, bool) {
	s.loadLabels()
	l, ok := s.labelByID[id]
	return l, ok
}

func (s *session) iface(ref IfaceRef) (*Interface, bool) {
	s.loadInterfaces()
	f, ok := s.ifaceByRef[ref]
	return f, ok
}

func (s *session) labelByName(name string) (*SubnetLabel, bool) {
	k := matchKey(name)
	for i, l := range s.loadLabels() {
		if matchKey(l.Name) == k {
			return &s.labels[i], true
		}
	}
	return nil, false
}

func (s *session) deviceByName(name string) (*Device, bool) {
	k := matchKey(name)
	for i, d := range s.loadDevices() {
		if matchKey(d.Name) == k {
			return &s.devices[i], true
		}
	}
	return nil, false
}

func (s *session) deviceByAddr(a netip.Addr) (*Device, bool) {
	a = a.Unmap()
	for i, d := range s.loadDevices() {
		if d.Addr.Unmap() == a {
			return &s.devices[i], true
		}
	}
	return nil, false
}

// ifaceKeys returns the names an interface can be referred to by: its name,
// its description, and its display form "name - description".
func ifaceKeys(f *Interface) []string {
	keys := []string{matchKey(f.Name)}
	if f.Description != "" {
		keys = append(keys, matchKey(f.Description), matchKey(f.Name+" - "+f.Description))
	}
	return keys
}

// ifacesByName returns the interfaces with a name (or description), on any
// device.
func (s *session) ifacesByName(name string) []*Interface {
	k := matchKey(name)
	var out []*Interface
	for i := range s.loadInterfaces() {
		f := &s.ifaces[i]
		if slices.Contains(ifaceKeys(f), k) {
			out = append(out, f)
		}
	}
	return out
}

// resolveIface resolves an interface name: first the whole string on every
// device, then "Device/interface", trying each "/" in turn because
// interface names can contain "/" too (Gi0/1). In the qualified form, an
// exact interface name wins over a description.
func (s *session) resolveIface(name string) []*Interface {
	if m := s.ifacesByName(name); len(m) > 0 {
		return m
	}
	for i := range len(name) {
		if name[i] != '/' || i == 0 {
			continue
		}
		dev, ok := s.deviceByName(name[:i])
		if !ok {
			continue
		}
		var byName, byAny []*Interface
		for _, f := range s.ifacesByName(name[i+1:]) {
			if f.Device != dev.ID {
				continue
			}
			byAny = append(byAny, f)
			if matchKey(f.Name) == matchKey(name[i+1:]) {
				byName = append(byName, f)
			}
		}
		if len(byName) > 0 {
			return byName
		}
		if len(byAny) > 0 {
			return byAny
		}
	}
	return nil
}

// ifaceDisplay returns the text that refers to exactly one interface: its
// name if no other interface has it, else "Device/name".
func (s *session) ifaceDisplay(f *Interface) string {
	if m := s.ifacesByName(f.Name); len(m) == 1 && m[0] == f {
		return f.Name
	}
	if d, ok := s.device(f.Device); ok {
		return d.Name + "/" + f.Name
	}
	return f.Name
}

// asNames looks up an AS name and returns the numbers and the canonical
// spelling.
func (s *session) asNames(name string) ([]uint32, string) {
	if s.src.ASNames == nil {
		return nil, ""
	}
	nums := s.src.ASNames.LookupASName(strings.TrimSpace(name))
	if len(nums) == 0 {
		return nil, ""
	}
	return nums, s.src.ASNames.ASName(nums[0])
}

// servicePorts looks up a service name.
func (s *session) servicePorts(name string) []uint16 {
	if p, ok := serviceAliases[matchKey(name)]; ok {
		return p
	}
	if s.src.Services == nil {
		return nil
	}
	return s.src.Services.LookupServicePorts(strings.TrimSpace(name))
}

// protocol looks up a protocol name.
func (s *session) protocol(name string) (uint8, bool) {
	if n, ok := protocolAliases[matchKey(name)]; ok {
		return n, true
	}
	if s.src.Protocols == nil {
		return 0, false
	}
	return s.src.Protocols.LookupProtocol(strings.TrimSpace(name))
}
