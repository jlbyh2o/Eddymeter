// Package health judges whether a device's flow data can be trusted: is the
// device sending, are its packets decoding, and is any of its traffic
// likely counted twice or in the wrong direction.
//
// A device's health has three parts:
//
//   - Collection: the collector's live counters (packet and flow rates, last
//     packet, template and decode errors, and the latest error message),
//     and the device's flow rate over the last 24 hours, read from the flows
//     table so it survives restarts.
//   - Hints: checks over the device's recent traffic in ClickHouse that
//     point at miscounting. Interfaces carrying traffic without a role (its
//     direction is unknown); a device with no WAN interface (boundary
//     counting can't work), both skipped for devices that derive direction
//     from addresses; conversations another approved device also
//     reports, or that one device reports twice (counted twice);
//     sampling rates that changed or differ between records; and, for
//     devices that derive direction from addresses, public prefixes that
//     look like LAN prefixes but aren't internal, so their traffic counts
//     as transit (see lanPrefixHints).
//   - Status: OK, Warning, or Not receiving, with the reasons, for the
//     devices list.
//
// The ClickHouse checks cover every approved device at once, run at most
// once a minute in the background, and are cached, so the devices list can
// show every device's status without waiting on ClickHouse.
// Interface roles are applied when a report is built, so setting a role
// clears its hint right away.
package health

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/interfaces"
	"github.com/jlbyh2o/Eddymeter/internal/labels"
)

// Status is a device's overall health.
type Status string

// Statuses.
const (
	StatusOK      Status = "ok"
	StatusWarning Status = "warning"
	// StatusNotReceiving means no packets have arrived from the device for
	// NotReceivingAfter.
	StatusNotReceiving Status = "not_receiving"
)

// Severity is how much a hint matters. Warnings make a device's status
// Warning; notes don't.
type Severity string

// Severities.
const (
	SeverityWarning Severity = "warning"
	SeverityNote    Severity = "note"
)

// HintKind identifies a check.
type HintKind string

// Hint kinds.
const (
	// HintUnassignedInterfaces: interfaces carry traffic but have no role,
	// so that traffic's direction is unknown.
	HintUnassignedInterfaces HintKind = "unassigned_interfaces"
	// HintNoWAN: the device carries traffic between interfaces but none is
	// WAN, so nothing counts as outbound or inbound.
	HintNoWAN HintKind = "no_wan"
	// HintOverlappingDevices: another approved device reports many of the
	// same conversations.
	HintOverlappingDevices HintKind = "overlapping_devices"
	// HintDuplicateRecords: the device reports the same conversation
	// twice, on two interface pairs or as two identical records.
	HintDuplicateRecords HintKind = "duplicate_records"
	// HintSamplingChanged: the device's sampling rate changed in the last
	// day.
	HintSamplingChanged HintKind = "sampling_changed"
	// HintSamplingMixed: the device's recent records use different
	// sampling rates.
	HintSamplingMixed HintKind = "sampling_mixed"
	// HintPublicLANPrefixes: much of an address-mode device's traffic is
	// transit, and public prefixes behind it look like LAN prefixes that
	// no internal subnet label covers. The hint's Prefixes are the
	// suggestions.
	HintPublicLANPrefixes HintKind = "public_lan_prefixes"
)

// Hint is the result of a check that found something.
type Hint struct {
	Kind     HintKind
	Severity Severity
	// Title is one sentence; Detail explains it and what to do. Both are
	// meant for users.
	Title  string
	Detail string
	// Interfaces are the ifIndex numbers the hint is about, if any.
	Interfaces []uint32
	// OtherDeviceID is the other device of HintOverlappingDevices.
	OtherDeviceID uint32
	// Prefixes are the suggestions of HintPublicLANPrefixes, busiest
	// first.
	Prefixes []PrefixSuggestion
}

// PrefixSuggestion is a prefix HintPublicLANPrefixes suggests adding as an
// internal network.
type PrefixSuggestion struct {
	Prefix netip.Prefix
	// Bytes is the transit traffic to and from the prefix in HintWindow,
	// and Share that traffic's share of the device's traffic.
	Bytes uint64
	Share float64
	// LabelName is a default name for a subnet label for the prefix.
	LabelName string
}

// Thresholds and windows of the checks.
const (
	// NotReceivingAfter is how long a device can be silent before its
	// status is Not receiving.
	NotReceivingAfter = 10 * time.Minute
	// HintWindow is how far back the traffic checks look.
	HintWindow = time.Hour
	// SamplingWindow is how far back the sampling-rate check looks.
	SamplingWindow = 24 * time.Hour
	// ErrorWindow is how long a collection problem makes a device's
	// status Warning.
	ErrorWindow = time.Hour

	// sampleModulus: the duplicate checks look at one conversation in
	// sampleModulus, chosen by a hash of the conversation, so every device
	// samples the same conversations.
	sampleModulus = 16
	// minSharedSamples and minSharedShare: a duplicate check warns when at
	// least this many sampled conversations, and this share of the
	// device's sampled conversations, are counted twice.
	minSharedSamples = 20
	minSharedShare   = 0.05
	// minUnknownShare is the share of a device's bytes that must be of
	// unknown direction before HintUnassignedInterfaces warns; below it,
	// the hint is a note.
	minUnknownShare = 0.01

	// A prefix looks like a LAN prefix when its hosts talked to at least
	// minRemoteNetworks different remote /48s in transit records: LAN
	// hosts talk to many networks, while a remote service, however busy,
	// talks to the few prefixes of the LAN. HintPublicLANPrefixes needs at
	// least minTransitShare of the device's traffic to be transit, and
	// suggests at most maxPrefixSuggestions prefixes that each carry at
	// least minPrefixShare of it. The query returns up to
	// maxPrefixCandidates per device, so dismissed and newly labeled ones
	// leave others to suggest.
	minRemoteNetworks    = 10
	minTransitShare      = 0.05
	minPrefixShare       = 0.01
	maxPrefixSuggestions = 3
	maxPrefixCandidates  = 20
)

// Summary is a device's status and the reasons for it.
type Summary struct {
	Status Status
	// Reasons explain a status other than OK, one sentence each.
	Reasons []string
}

// RatePoint is a device's flow rate in one 5-minute bucket.
type RatePoint struct {
	Time time.Time
	// FlowsPerSecond is the number of flow records stored for the bucket,
	// per second.
	FlowsPerSecond float64
}

// SamplingRate is a sampling rate seen in a device's records.
type SamplingRate struct {
	Rate uint32
	// Records is the number of records in SamplingWindow with this rate.
	Records   uint64
	FirstSeen time.Time
	LastSeen  time.Time
}

// Report is a device's health.
type Report struct {
	Summary
	Device devices.View
	// FlowRate is the device's stored flow records per second over the last
	// 24 hours, in 5-minute buckets, oldest first. It is nil if ClickHouse
	// couldn't be read.
	FlowRate []RatePoint
	// SamplingRates seen in the last day, most recent first.
	SamplingRates []SamplingRate
	// Hints are the checks that found something, warnings first.
	Hints []Hint
	// CheckedAt is when the traffic checks last read ClickHouse, and
	// Since the start of the traffic they read. Both are zero if they
	// haven't run.
	CheckedAt time.Time
	Since     time.Time
	// ChecksFailed is set when the traffic checks couldn't run, so Hints
	// may be missing some.
	ChecksFailed bool
	// DismissedPrefixes are the prefixes an admin dismissed from
	// HintPublicLANPrefixes, for a device that derives direction from
	// addresses.
	DismissedPrefixes []netip.Prefix
}

// pairTraffic is a device's recent traffic between two interfaces.
type pairTraffic struct {
	inIf, outIf uint32
	bytes       uint64
}

// duplicateStats count a device's sampled conversations and how many of
// them are counted twice.
type duplicateStats struct {
	// sampled is the number of sampled conversations.
	sampled uint64
	// shared counts the sampled conversations also reported by each other
	// device.
	shared map[uint32]uint64
	// twice counts the sampled conversations the device itself reported
	// twice: on two interface pairs, or as two identical records.
	twice uint64
}

// lanPrefixes is an address-mode device's traffic in HintWindow, and the
// public IPv6 /64s behind its transit traffic that look like LAN prefixes.
type lanPrefixes struct {
	// total is the device's traffic, except ignored traffic, and transit
	// the part of it that is transit.
	total, transit uint64
	// candidates are busiest first.
	candidates []prefixTraffic
}

type prefixTraffic struct {
	prefix netip.Prefix
	bytes  uint64
}

// deviceData is what the ClickHouse checks found for one device.
type deviceData struct {
	traffic    []pairTraffic
	duplicates duplicateStats
	sampling   []SamplingRate
	// lan is set for devices that derive direction from addresses, if
	// its query ran.
	lan *lanPrefixes
}

// evalEnv is what evaluate needs besides the device and its check data.
type evalEnv struct {
	// names are the names of every device by ID.
	names map[uint32]string
	// labels are the current subnet labels; nil if unknown.
	labels *labels.Snapshot
	// dismissed are the device's dismissed prefixes.
	dismissed []netip.Prefix
	now       time.Time
}

// evaluate builds a device's status and hints. v is the device, ifaces its
// interfaces, data what the checks found (nil if they didn't run or
// failed), and checksFailed whether they failed.
func evaluate(v devices.View, ifaces []interfaces.Interface, data *deviceData, checksFailed bool, env evalEnv) (Summary, []Hint) {
	now := env.now
	var hints []Hint
	if data != nil {
		// A device that derives direction from addresses doesn't need
		// interface roles, except ignore.
		if v.DirectionFrom != devices.DirectionFromAddresses {
			hints = append(hints, roleHints(ifaces, data.traffic)...)
		} else if data.lan != nil {
			hints = append(hints, lanPrefixHints(*data.lan, env.labels, env.dismissed)...)
		}
		hints = append(hints, duplicateHints(data.duplicates, env.names)...)
		hints = append(hints, samplingHints(data.sampling, now)...)
	}
	slices.SortStableFunc(hints, func(a, b Hint) int {
		return cmp.Compare(severityOrder(a.Severity), severityOrder(b.Severity))
	})

	var sum Summary
	switch {
	case v.LastSeen.IsZero():
		sum.Status = StatusNotReceiving
		sum.Reasons = append(sum.Reasons, "No packets have been received from this device.")
	case now.Sub(v.LastSeen) > NotReceivingAfter:
		sum.Status = StatusNotReceiving
		sum.Reasons = append(sum.Reasons, fmt.Sprintf("No packets received for %s.", formatDuration(now.Sub(v.LastSeen))))
	}
	if l := v.Live; l != nil && l.LastError != "" && now.Sub(l.LastErrorAt) <= ErrorWindow {
		sum.Reasons = append(sum.Reasons, "Collection problem: "+sentence(l.LastError))
	}
	if checksFailed {
		// Without the checks, OK would claim more than is known.
		sum.Reasons = append(sum.Reasons, "The counting checks couldn't run; the server log has the details.")
	}
	for _, h := range hints {
		if h.Severity == SeverityWarning {
			sum.Reasons = append(sum.Reasons, h.Title)
		}
	}
	if sum.Status == "" {
		sum.Status = StatusOK
		if len(sum.Reasons) > 0 {
			sum.Status = StatusWarning
		}
	}
	return sum, hints
}

func severityOrder(s Severity) int {
	if s == SeverityWarning {
		return 0
	}
	return 1
}

// roleHints checks interface roles against the device's traffic.
func roleHints(ifaces []interfaces.Interface, traffic []pairTraffic) []Hint {
	roles := make(map[uint32]interfaces.Role, len(ifaces))
	names := make(map[uint32]string, len(ifaces))
	hasWAN := false
	for _, in := range ifaces {
		roles[in.IfIndex] = in.Role
		names[in.IfIndex] = in.DisplayName()
		hasWAN = hasWAN || in.Role == interfaces.RoleWAN
	}

	// Traffic through the device, between two interfaces, excluding traffic
	// an admin chose to ignore; unknown is the part whose direction is
	// unknown because an interface has no role.
	var through, unknown uint64
	unassigned := map[uint32]uint64{}
	for _, p := range traffic {
		if p.inIf == 0 || p.outIf == 0 {
			continue // to or from the device itself
		}
		in, out := roles[p.inIf], roles[p.outIf]
		if in == interfaces.RoleIgnore || out == interfaces.RoleIgnore {
			continue
		}
		through += p.bytes
		if in != interfaces.RoleUnassigned && out != interfaces.RoleUnassigned {
			continue
		}
		unknown += p.bytes
		if in == interfaces.RoleUnassigned {
			unassigned[p.inIf] += p.bytes
		}
		if out == interfaces.RoleUnassigned && p.outIf != p.inIf {
			unassigned[p.outIf] += p.bytes
		}
	}

	var hints []Hint
	if len(unassigned) > 0 {
		idx := slices.Collect(func(yield func(uint32) bool) {
			for i := range unassigned {
				if !yield(i) {
					return
				}
			}
		})
		slices.SortFunc(idx, func(a, b uint32) int {
			return cmp.Or(cmp.Compare(unassigned[b], unassigned[a]), cmp.Compare(a, b))
		})
		labels := make([]string, len(idx))
		for i, ix := range idx {
			labels[i] = interfaceLabel(ix, names[ix])
		}
		share := 0.0
		if through > 0 {
			share = float64(unknown) / float64(through)
		}
		severity := SeverityWarning
		if share < minUnknownShare {
			severity = SeverityNote
		}
		title := fmt.Sprintf("%s carries traffic but has no role.", labels[0])
		if len(idx) > 1 {
			title = fmt.Sprintf("%d interfaces carry traffic but have no role.", len(idx))
		}
		hints = append(hints, Hint{
			Kind:     HintUnassignedInterfaces,
			Severity: severity,
			Title:    title,
			Detail: fmt.Sprintf("%s of the traffic through this device in the last hour went through %s, which %s no role, "+
				"so its direction is unknown: reports can't tell whether it is outbound, inbound, or internal, "+
				"and leave it out of internet usage. Give %s a role.",
				formatShare(share), joinLabels(labels), plural(len(idx), "has", "have"), plural(len(idx), "the interface", "each interface")),
			Interfaces: idx,
		})
	}
	if !hasWAN && through > unknown && len(unassigned) == 0 {
		// With unassigned interfaces carrying traffic, one of them may be
		// the WAN; their hint comes first.
		hints = append(hints, Hint{
			Kind:     HintNoWAN,
			Severity: SeverityWarning,
			Title:    "No interface is marked WAN.",
			Detail: "This device carries traffic between its interfaces, but none of them is marked WAN. " +
				"Eddymeter counts each conversation once where it crosses from a LAN to a WAN interface, " +
				"so without a WAN interface nothing counts as outbound or inbound, and internet usage reports stay empty. " +
				"Mark the interfaces that face the internet as WAN.",
		})
	}
	return hints
}

// lanPrefixHints suggests public prefixes to add as internal networks for
// a device that derives direction from addresses. Such a device counts an
// address as internal only if it is private, link-local, loopback,
// multicast, or broadcast, or in a subnet label marked internal, so LAN
// hosts with public addresses, most often from the IPv6 prefix the
// provider delegates to the router, count as external and their traffic as
// transit.
//
// Candidates come from the query (see lanPrefixQuery): /64s whose hosts
// talked to many remote networks in transit records. Those an admin
// dismissed are skipped, and so are those a subnet label already covers:
// one with the same network, or an internal one around it.
func lanPrefixHints(lp lanPrefixes, snap *labels.Snapshot, dismissed []netip.Prefix) []Hint {
	if lp.total == 0 || float64(lp.transit) < minTransitShare*float64(lp.total) {
		return nil
	}
	var sugg []PrefixSuggestion
	for _, c := range lp.candidates {
		share := float64(c.bytes) / float64(lp.total)
		if share < minPrefixShare {
			break
		}
		if slices.Contains(dismissed, c.prefix) || coveredByLabel(snap, c.prefix) {
			continue
		}
		sugg = append(sugg, PrefixSuggestion{Prefix: c.prefix, Bytes: c.bytes, Share: share, LabelName: lanLabelName(c.prefix)})
		if len(sugg) == maxPrefixSuggestions {
			break
		}
	}
	if len(sugg) == 0 {
		return nil
	}
	names := make([]string, len(sugg))
	for i, s := range sugg {
		names[i] = fmt.Sprintf("%s (%s)", s.Prefix, formatShare(s.Share))
	}
	title := fmt.Sprintf("Traffic of %s counts as transit.", sugg[0].Prefix)
	if len(sugg) > 1 {
		title = fmt.Sprintf("Traffic of %d prefixes that look like LAN prefixes counts as transit.", len(sugg))
	}
	return []Hint{{
		Kind:     HintPublicLANPrefixes,
		Severity: SeverityWarning,
		Title:    title,
		Detail: fmt.Sprintf("In the last hour, %s of this device's traffic was transit: neither its source nor its "+
			"destination is internal, so reports leave it out of internet usage. Much of it is to or from %s, "+
			"whose hosts talk to many different networks, as LAN hosts do. Public LAN addresses, such as IPv6 "+
			"addresses from the prefix your provider delegates, count as external until a subnet label marked "+
			"Internal network covers them. If %s on your LAN, add %s as an internal network; if not, dismiss %s.",
			formatShare(float64(lp.transit)/float64(lp.total)), joinLabels(names),
			plural(len(sugg), "it is", "they are"), plural(len(sugg), "it", "them"), plural(len(sugg), "the suggestion", "each suggestion")),
		Prefixes: sugg,
	}}
}

// coveredByLabel reports whether a subnet label already covers p: one with
// the same network, or an internal one whose network contains p and is the
// most specific such network.
func coveredByLabel(snap *labels.Snapshot, p netip.Prefix) bool {
	if snap == nil {
		return false
	}
	for _, m := range snap.Matches(p.Addr()) {
		if m.CIDR.Bits() > p.Bits() {
			continue // inside p, so it covers only part of it
		}
		if m.CIDR == p {
			return true
		}
		l, ok := snap.Get(m.LabelID)
		return ok && l.Internal
	}
	return false
}

// lanLabelName is the default name of a subnet label for a suggested
// prefix.
func lanLabelName(p netip.Prefix) string {
	if p.Addr().Is4() {
		return "LAN IPv4 " + p.String()
	}
	return "LAN IPv6 " + p.String()
}

// duplicateHints reports conversations counted twice.
func duplicateHints(d duplicateStats, names map[uint32]string) []Hint {
	if d.sampled == 0 {
		return nil
	}
	var hints []Hint
	others := slices.Sorted(func(yield func(uint32) bool) {
		for id := range d.shared {
			if !yield(id) {
				return
			}
		}
	})
	slices.SortStableFunc(others, func(a, b uint32) int { return cmp.Compare(d.shared[b], d.shared[a]) })
	for _, other := range others {
		n := d.shared[other]
		share := float64(n) / float64(d.sampled)
		if n < minSharedSamples || share < minSharedShare {
			continue
		}
		name := names[other]
		if name == "" {
			name = fmt.Sprintf("device %d", other)
		}
		hints = append(hints, Hint{
			Kind:          HintOverlappingDevices,
			Severity:      SeverityWarning,
			Title:         fmt.Sprintf("About %s of conversations are also reported by %s.", formatShare(share), name),
			OtherDeviceID: other,
			Detail: fmt.Sprintf("In the last hour, about %s of this device's conversations were also reported by %s, "+
				"so reports over both devices count them twice. This happens when both devices see the same traffic, "+
				"such as a core switch and the edge router. Mark the interfaces that face the other device as Ignore "+
				"on one of them, filter reports by device, or stop exporting flows from one of them.",
				formatShare(share), name),
		})
	}
	share := float64(d.twice) / float64(d.sampled)
	if d.twice >= minSharedSamples && share >= minSharedShare {
		hints = append(hints, Hint{
			Kind:     HintDuplicateRecords,
			Severity: SeverityWarning,
			Title:    fmt.Sprintf("About %s of conversations are reported twice.", formatShare(share)),
			Detail: fmt.Sprintf("In the last hour, this device reported about %s of its conversations twice, "+
				"on two interface pairs or as two identical records, so they are counted twice. This happens when a "+
				"device exports flows both where traffic enters and where it leaves, on each interface. Export flows in one direction "+
				"only (ingress), or mark one side's interfaces as Ignore.", formatShare(share)),
		})
	}
	return hints
}

// samplingHints reports sampling-rate changes. rates are sorted by LastSeen,
// most recent first.
func samplingHints(rates []SamplingRate, now time.Time) []Hint {
	if len(rates) < 2 {
		return nil
	}
	label := func(r SamplingRate) string {
		if r.Rate <= 1 {
			return "1 in 1 (unsampled)"
		}
		return fmt.Sprintf("1 in %d", r.Rate)
	}
	// A rate still in use is recent. An earlier rate counts as replaced
	// only if it stopped before a recent rate started: a device that
	// samples each interface at its own rate uses several at once, and an
	// interface going quiet isn't a change.
	var recentRates []SamplingRate
	var recent, old []string
	for _, r := range rates {
		if now.Sub(r.LastSeen) <= HintWindow {
			recentRates = append(recentRates, r)
			recent = append(recent, label(r))
		}
	}
	for _, r := range rates {
		if now.Sub(r.LastSeen) <= HintWindow {
			continue
		}
		for _, n := range recentRates {
			if !r.LastSeen.After(n.FirstSeen) {
				old = append(old, label(r))
				break
			}
		}
	}
	var hints []Hint
	if len(old) > 0 && len(recent) > 0 {
		hints = append(hints, Hint{
			Kind:     HintSamplingChanged,
			Severity: SeverityWarning,
			Title:    "The sampling rate changed in the last day.",
			Detail: fmt.Sprintf("This device's records used to be sampled %s and are now sampled %s. "+
				"Eddymeter scales traffic by each record's rate, so totals stay comparable, but traffic counted "+
				"before and after the change has different accuracy. If you didn't change it, check the device's "+
				"flow export settings.", joinLabels(old), joinLabels(recent)),
		})
	}
	if len(recent) > 1 {
		hints = append(hints, Hint{
			Kind:     HintSamplingMixed,
			Severity: SeverityNote,
			Title:    "Recent records use different sampling rates.",
			Detail: fmt.Sprintf("In the last hour, this device's records were sampled %s. "+
				"Some devices sample each interface at its own rate, which is fine: Eddymeter scales "+
				"each record by its rate. Otherwise, check the device's flow export settings.", joinLabels(recent)),
		})
	}
	return hints
}

func interfaceLabel(ifIndex uint32, name string) string {
	if name != "" {
		return fmt.Sprintf("%s (ifIndex %d)", name, ifIndex)
	}
	return fmt.Sprintf("ifIndex %d", ifIndex)
}

// joinLabels joins labels as "a", "a and b", or "a, b, and c", listing at
// most five.
func joinLabels(labels []string) string {
	const most = 5
	if len(labels) > most {
		rest := len(labels) - most + 1
		labels = append(slices.Clone(labels[:most-1]), fmt.Sprintf("%d more", rest))
	}
	switch len(labels) {
	case 0:
		return ""
	case 1:
		return labels[0]
	case 2:
		return labels[0] + " and " + labels[1]
	}
	return strings.Join(labels[:len(labels)-1], ", ") + ", and " + labels[len(labels)-1]
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// formatShare formats a share from 0 to 1 as a percentage, such as "12%" or
// "less than 1%".
func formatShare(share float64) string {
	switch {
	case share >= 0.995:
		return "100%"
	case share < 0.01:
		return "less than 1%"
	case share < 0.095:
		return fmt.Sprintf("%.1f%%", share*100)
	}
	return fmt.Sprintf("%.0f%%", share*100)
}

// formatDuration formats a long duration roughly, such as "12 minutes",
// "3 hours", or "2 days".
func formatDuration(d time.Duration) string {
	unit := func(n int, name string) string {
		if n == 1 {
			return "1 " + name
		}
		return fmt.Sprintf("%d %ss", n, name)
	}
	switch {
	case d >= 48*time.Hour:
		return unit(int(d/(24*time.Hour)), "day")
	case d >= 2*time.Hour:
		return unit(int(d/time.Hour), "hour")
	}
	return unit(max(1, int(d/time.Minute)), "minute")
}

// sentence capitalizes s and ends it with a period.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}
