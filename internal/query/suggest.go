package query

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Suggestion is a value suggestion for autocomplete.
type Suggestion struct {
	// Insert is the text to insert into a filter, quoted if needed.
	Insert string `json:"insert"`
	// Label is what to show in the list, such as "AS13335 Cloudflare".
	Label string `json:"label"`
	// Detail is a short secondary text, such as "subnet label" or "443".
	Detail string `json:"detail,omitempty"`
}

// Suggestion limits.
const (
	DefaultSuggestions = 20
	MaxSuggestions     = 100
)

// candidate is a suggestion with the texts it can be matched by.
type candidate struct {
	s    Suggestion
	keys []string // matched against the prefix, lowercase
}

// Values returns value suggestions for a field: names (AS, country,
// service, protocol, device, interface, subnet label), enum values, and
// none, that start with or contain prefix (ignoring letter case and a
// leading quote). Matches at the start of a name come first. op narrows the
// values to the ones the operator takes (subnet labels for within); it may
// be empty. The error is only for failures to load names from the sources.
func (e *Engine) Values(ctx context.Context, field string, op Op, prefix string, limit int) ([]Suggestion, error) {
	f, ok := fieldsByName[strings.ToLower(strings.TrimSpace(field))]
	if !ok {
		return nil, fmt.Errorf("unknown field %q", field)
	}
	if limit <= 0 {
		limit = DefaultSuggestions
	}
	limit = min(limit, MaxSuggestions)
	s := e.session(ctx)
	cands := s.valueCandidates(f, op)
	if s.err != nil {
		return nil, s.err
	}
	return rankCandidates(cands, prefix, limit), nil
}

// rankCandidates returns up to limit candidates matching prefix: those with
// a key starting with it, then those with a word starting with it, then
// those containing it, each in the order of cands.
func rankCandidates(cands []candidate, prefix string, limit int) []Suggestion {
	p := matchKey(strings.TrimLeft(prefix, `"'`))
	type scored struct {
		s    Suggestion
		rank int
	}
	var found []scored
	seen := map[string]bool{}
	for _, c := range cands {
		rank := -1
		for _, k := range c.keys {
			r := -1
			switch {
			case strings.HasPrefix(k, p):
				r = 0
			case strings.Contains(k, " "+p) || strings.Contains(k, "-"+p):
				r = 1
			case strings.Contains(k, p):
				r = 2
			}
			if r >= 0 && (rank < 0 || r < rank) {
				rank = r
			}
		}
		if rank < 0 || seen[c.s.Insert] {
			continue
		}
		seen[c.s.Insert] = true
		found = append(found, scored{c.s, rank})
	}
	slices.SortStableFunc(found, func(a, b scored) int { return cmp.Compare(a.rank, b.rank) })
	out := make([]Suggestion, 0, min(limit, len(found)))
	for _, f := range found[:min(limit, len(found))] {
		out = append(out, f.s)
	}
	return out
}

func keysOf(texts ...string) []string {
	out := make([]string, 0, len(texts))
	for _, t := range texts {
		if t != "" {
			out = append(out, matchKey(t))
		}
	}
	return out
}

// valueCandidates lists every value suggestion for a field: enum values in
// their order, names alphabetically, then none.
func (s *session) valueCandidates(f *Field, op Op) (out []candidate) {
	defer func() {
		if f.Type != TypeEnum && f.Type != TypeFlags {
			slices.SortStableFunc(out, func(a, b candidate) int {
				return cmp.Or(cmp.Compare(strings.ToLower(a.s.Label), strings.ToLower(b.s.Label)), strings.Compare(a.s.Label, b.s.Label))
			})
		}
		if f.AcceptsNone && op != OpContains && op != OpNotContains {
			out = append(out, candidate{Suggestion{Insert: kwNone, Label: kwNone, Detail: "no value"}, keysOf(kwNone)})
		}
	}()
	add := func(insert, label, detail string, keys ...string) {
		out = append(out, candidate{Suggestion{Insert: insert, Label: label, Detail: detail}, keysOf(keys...)})
	}
	switch f.Type {
	case TypeEnum:
		for _, v := range f.Values {
			add(v, v, "", v)
		}
	case TypeCountry:
		seen := map[string]bool{}
		for name := range s.countries().CountryNames() {
			code, _, ok := s.countries().LookupCountry(name)
			if !ok || seen[code] {
				continue
			}
			seen[code] = true
			full := s.countries().CountryName(code)
			add(quoteIfNeeded(full), full, code, full, code)
		}
	case TypeASN:
		if s.src.ASNames != nil {
			byName := map[string][]uint32{}
			for n, name := range s.src.ASNames.ASNames() {
				if name != "" {
					byName[name] = append(byName[name], n)
				}
			}
			for name, nums := range byName {
				slices.Sort(nums)
				detail := "AS" + strconv.FormatUint(uint64(nums[0]), 10)
				if len(nums) > 1 {
					detail = fmt.Sprintf("%d ASes", len(nums))
				}
				keys := []string{name}
				for _, n := range nums[:min(len(nums), 3)] {
					keys = append(keys, "as"+strconv.FormatUint(uint64(n), 10), strconv.FormatUint(uint64(n), 10))
				}
				add(quoteIfNeeded(name), name, detail, keys...)
			}
		}
	case TypePort:
		names := map[string]bool{}
		for n := range serviceAliases {
			names[n] = true
		}
		if s.src.Services != nil {
			for n := range s.src.Services.ServiceNames() {
				names[strings.ToLower(n)] = true
			}
		}
		for n := range names {
			ports := s.servicePorts(n)
			if len(ports) == 0 || !canBeBare(n) {
				continue
			}
			ps := make([]string, 0, min(len(ports), 4))
			for _, p := range ports[:min(len(ports), 4)] {
				ps = append(ps, strconv.Itoa(int(p)))
			}
			detail := strings.Join(ps, ", ")
			if len(ports) > 4 {
				detail += ", …"
			}
			add(n, n, detail, n, ps[0])
		}
	case TypeProto:
		names := map[string]bool{}
		for n := range protocolAliases {
			names[n] = true
		}
		if s.src.Protocols != nil {
			for n := range s.src.Protocols.ProtocolNames() {
				names[strings.ToLower(n)] = true
			}
		}
		for n := range names {
			num, ok := s.protocol(n)
			if !ok {
				continue
			}
			add(quoteIfNeeded(n), n, strconv.Itoa(int(num)), n)
		}
	case TypeDevice:
		for _, d := range s.loadDevices() {
			add(quoteIfNeeded(d.Name), d.Name, d.Addr.Unmap().String(), d.Name, d.Addr.Unmap().String())
		}
	case TypeIface:
		for i := range s.loadInterfaces() {
			f := &s.ifaces[i]
			disp := s.ifaceDisplay(f)
			var parts []string
			if d, ok := s.device(f.Device); ok {
				parts = append(parts, d.Name)
			}
			if f.Description != "" {
				parts = append(parts, f.Description)
			}
			detail := strings.Join(parts, " · ")
			add(quoteIfNeeded(disp), disp, detail, disp, f.Name, f.Description)
		}
		add("router", "router", "the device itself (ifIndex 0)", "router")
	case TypeLabel:
		for _, l := range s.loadLabels() {
			add(quoteIfNeeded(l.Name), l.Name, "subnet label", l.Name)
		}
	case TypeAddr:
		if op == "" || op == OpWithin || op == OpNotWithin {
			for _, l := range s.loadLabels() {
				add(quoteIfNeeded(l.Name), l.Name, "subnet label", l.Name)
			}
		}
	case TypeFlags:
		for _, fl := range tcpFlags {
			add(fl.name, fl.name, "TCP flag", fl.name)
		}
	}
	return out
}

func (s *session) countries() Countries {
	if s.src.Countries == nil {
		return EmbeddedCountries()
	}
	return s.src.Countries
}
