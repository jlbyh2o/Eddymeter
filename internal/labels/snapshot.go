package labels

import (
	"cmp"
	"net/netip"
	"slices"
	"strings"
)

// Snapshot is an immutable view of every label at one point in time. Its
// methods are safe for concurrent use and return copies, so callers may
// modify what they get.
type Snapshot struct {
	version  uint64
	labels   []Label // sorted by name, ignoring case
	byID     map[uint32]int
	byName   map[string]int
	owner    map[netip.Prefix]uint32
	lens4    []int // distinct IPv4 prefix lengths, longest first
	lens6    []int // distinct IPv6 prefix lengths, longest first
	replaced chan struct{}
}

// Match is a label network that contains an address.
type Match struct {
	LabelID uint32       `json:"label_id"`
	Name    string       `json:"name"`
	CIDR    netip.Prefix `json:"cidr"`
}

// Entry pairs a network with the label that owns it.
type Entry struct {
	CIDR    netip.Prefix
	LabelID uint32
	// Internal is the label's Internal flag.
	Internal bool
}

// newSnapshot indexes labels. The labels' networks must already be
// normalized.
func newSnapshot(version uint64, labels []Label) *Snapshot {
	s := &Snapshot{
		version:  version,
		labels:   make([]Label, len(labels)),
		byID:     make(map[uint32]int, len(labels)),
		byName:   make(map[string]int, len(labels)),
		owner:    make(map[netip.Prefix]uint32),
		replaced: make(chan struct{}),
	}
	for i, l := range labels {
		s.labels[i] = l.clone()
		sortPrefixes(s.labels[i].CIDRs)
	}
	slices.SortFunc(s.labels, func(a, b Label) int {
		return cmp.Or(cmp.Compare(NameKey(a.Name), NameKey(b.Name)), cmp.Compare(a.ID, b.ID))
	})

	seen4, seen6 := map[int]bool{}, map[int]bool{}
	for i, l := range s.labels {
		s.byID[l.ID] = i
		s.byName[NameKey(l.Name)] = i
		for _, p := range l.CIDRs {
			s.owner[p] = l.ID
			if p.Addr().Is4() {
				seen4[p.Bits()] = true
			} else {
				seen6[p.Bits()] = true
			}
		}
	}
	s.lens4 = longestFirst(seen4)
	s.lens6 = longestFirst(seen6)
	return s
}

func longestFirst(set map[int]bool) []int {
	out := make([]int, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	slices.Sort(out)
	slices.Reverse(out)
	return out
}

func sortPrefixes(ps []netip.Prefix) {
	slices.SortFunc(ps, comparePrefixes)
}

// Version increases each time the labels change. Version 0 is the empty
// snapshot a Service starts with before Load.
func (s *Snapshot) Version() uint64 { return s.version }

// Replaced returns a channel that is closed when a newer snapshot replaces
// this one. A process that copies labels elsewhere, such as into a
// ClickHouse dictionary, can copy a snapshot and then wait on it.
func (s *Snapshot) Replaced() <-chan struct{} { return s.replaced }

// List returns every label, sorted by name ignoring letter case.
func (s *Snapshot) List() []Label {
	out := make([]Label, len(s.labels))
	for i, l := range s.labels {
		out[i] = l.clone()
	}
	return out
}

// Len returns the number of labels.
func (s *Snapshot) Len() int { return len(s.labels) }

// Get returns the label with an ID.
func (s *Snapshot) Get(id uint32) (Label, bool) {
	i, ok := s.byID[id]
	if !ok {
		return Label{}, false
	}
	return s.labels[i].clone(), true
}

// LookupByName returns the label with a name, ignoring letter case and
// surrounding spaces.
func (s *Snapshot) LookupByName(name string) (Label, bool) {
	i, ok := s.byName[NameKey(strings.TrimSpace(name))]
	if !ok {
		return Label{}, false
	}
	return s.labels[i].clone(), true
}

// Name returns the name of the label with an ID, or "" if there is none.
func (s *Snapshot) Name(id uint32) string {
	if i, ok := s.byID[id]; ok {
		return s.labels[i].Name
	}
	return ""
}

// CIDRs returns the networks of the label with an ID, or nil if there is
// no such label.
func (s *Snapshot) CIDRs(id uint32) []netip.Prefix {
	if i, ok := s.byID[id]; ok {
		return slices.Clone(s.labels[i].CIDRs)
	}
	return nil
}

// Owner returns the ID of the label that owns a network. The network must
// be normalized.
func (s *Snapshot) Owner(p netip.Prefix) (uint32, bool) {
	id, ok := s.owner[p]
	return id, ok
}

// Match returns the label of an address: the label of the most specific
// network that contains it. IPv4-mapped IPv6 addresses match IPv4
// networks.
func (s *Snapshot) Match(addr netip.Addr) (Match, bool) {
	var found Match
	ok := false
	s.walk(addr, func(m Match) bool {
		found, ok = m, true
		return false
	})
	return found, ok
}

// Matches returns every label network that contains an address, most
// specific first. The first is the address's label; the rest are the
// networks it is also within.
func (s *Snapshot) Matches(addr netip.Addr) []Match {
	var out []Match
	s.walk(addr, func(m Match) bool {
		out = append(out, m)
		return true
	})
	return out
}

// walk calls yield for each network that contains addr, most specific
// first, until yield returns false.
func (s *Snapshot) walk(addr netip.Addr, yield func(Match) bool) {
	if !addr.IsValid() {
		return
	}
	addr = normalizeAddr(addr)
	lens := s.lens6
	if addr.Is4() {
		lens = s.lens4
	}
	for _, n := range lens {
		p, err := addr.Prefix(n)
		if err != nil {
			continue
		}
		if id, ok := s.owner[p]; ok {
			if !yield(Match{LabelID: id, Name: s.Name(id), CIDR: p}) {
				return
			}
		}
	}
}

// Entries returns every network with the label that owns it, sorted by
// network with IPv4 first. Together with List, it is what a copy of the
// labels elsewhere, such as an IP_TRIE dictionary, needs.
func (s *Snapshot) Entries() []Entry {
	out := make([]Entry, 0, len(s.owner))
	for p, id := range s.owner {
		out = append(out, Entry{CIDR: p, LabelID: id, Internal: s.labels[s.byID[id]].Internal})
	}
	slices.SortFunc(out, func(a, b Entry) int { return comparePrefixes(a.CIDR, b.CIDR) })
	return out
}
