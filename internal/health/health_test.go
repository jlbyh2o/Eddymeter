package health

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/interfaces"
)

var testNow = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

func receiving() devices.View {
	return approved(1, "Router", testNow.Add(-time.Minute))
}

func TestEvaluateStatus(t *testing.T) {
	tests := []struct {
		name    string
		view    devices.View
		data    *deviceData
		want    Status
		reasons []string
	}{
		{name: "ok", view: receiving(), data: &deviceData{}, want: StatusOK},
		{name: "checks did not run", view: receiving(), want: StatusOK},
		{
			name: "never seen", view: approved(1, "R", time.Time{}),
			want: StatusNotReceiving, reasons: []string{"No packets have been received from this device."},
		},
		{
			name: "silent", view: approved(1, "R", testNow.Add(-3*time.Hour)),
			want: StatusNotReceiving, reasons: []string{"No packets received for 3 hours."},
		},
		{
			name: "silent for minutes", view: approved(1, "R", testNow.Add(-11*time.Minute)),
			want: StatusNotReceiving, reasons: []string{"No packets received for 11 minutes."},
		},
		{name: "recently silent", view: approved(1, "R", testNow.Add(-9*time.Minute)), want: StatusOK},
		{
			name: "recent decode error",
			view: func() devices.View {
				v := receiving()
				v.Live = &devices.Live{DecodeErrors: 3, LastError: "can't decode a packet: short set", LastErrorAt: testNow.Add(-time.Minute)}
				return v
			}(),
			want: StatusWarning, reasons: []string{"Collection problem: Can't decode a packet: short set."},
		},
		{
			name: "old decode error",
			view: func() devices.View {
				v := receiving()
				v.Live = &devices.Live{DecodeErrors: 3, LastError: "bad", LastErrorAt: testNow.Add(-2 * time.Hour)}
				return v
			}(),
			want: StatusOK,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sum, _ := evaluate(tt.view, nil, tt.data, false, evalEnv{now: testNow})
			if sum.Status != tt.want || strings.Join(sum.Reasons, "|") != strings.Join(tt.reasons, "|") {
				t.Errorf("evaluate = %+v, want %s %q", sum, tt.want, tt.reasons)
			}
		})
	}
}

func TestRoleHints(t *testing.T) {
	routerIfaces := []interfaces.Interface{
		iface(1, 1, "ether1", interfaces.RoleWAN),
		iface(1, 2, "bridge", interfaces.RoleLAN),
		iface(1, 3, "", ""),
		iface(1, 4, "mgmt", interfaces.RoleIgnore),
		iface(1, 5, "wlan", ""),
	}
	tests := []struct {
		name     string
		ifaces   []interfaces.Interface
		traffic  []pairTraffic
		want     []HintKind
		severity Severity
		detail   string
	}{
		{name: "no traffic", ifaces: routerIfaces},
		{
			name: "every interface has a role", ifaces: routerIfaces,
			traffic: []pairTraffic{{2, 1, 1000}, {1, 2, 5000}},
		},
		{
			name: "router traffic and ignored interfaces don't count", ifaces: routerIfaces,
			traffic: []pairTraffic{{2, 1, 1000}, {3, 0, 5000}, {0, 3, 5000}, {3, 4, 5000}},
		},
		{
			name: "unassigned", ifaces: routerIfaces,
			traffic:  []pairTraffic{{2, 1, 1000}, {3, 1, 500}, {5, 3, 100}},
			want:     []HintKind{HintUnassignedInterfaces},
			severity: SeverityWarning,
			detail:   "38% of the traffic through this device in the last hour went through ifIndex 3 and wlan (ifIndex 5), which have no role",
		},
		{
			name: "a little unassigned traffic is a note", ifaces: routerIfaces,
			traffic:  []pairTraffic{{2, 1, 100_000}, {3, 1, 50}},
			want:     []HintKind{HintUnassignedInterfaces},
			severity: SeverityNote,
			detail:   "less than 1% of the traffic",
		},
		{
			name: "unknown interface", ifaces: routerIfaces,
			traffic: []pairTraffic{{2, 9, 100}}, want: []HintKind{HintUnassignedInterfaces},
			severity: SeverityWarning, detail: "went through ifIndex 9, which has no role",
		},
		{
			name:    "no WAN",
			ifaces:  []interfaces.Interface{iface(1, 1, "a", interfaces.RoleLAN), iface(1, 2, "b", interfaces.RoleLAN)},
			traffic: []pairTraffic{{1, 2, 100}}, want: []HintKind{HintNoWAN}, severity: SeverityWarning,
		},
		{
			name:    "no WAN, but unassigned interfaces may be",
			ifaces:  []interfaces.Interface{iface(1, 1, "a", interfaces.RoleLAN), iface(1, 2, "b", "")},
			traffic: []pairTraffic{{1, 2, 100}}, want: []HintKind{HintUnassignedInterfaces}, severity: SeverityWarning,
		},
		{
			name:    "no WAN and only router traffic",
			ifaces:  []interfaces.Interface{iface(1, 1, "a", interfaces.RoleLAN)},
			traffic: []pairTraffic{{1, 0, 100}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hints := roleHints(tt.ifaces, tt.traffic)
			if got := kinds(hints); strings.Join(kindStrings(got), ",") != strings.Join(kindStrings(tt.want), ",") {
				t.Fatalf("hints %v, want %v", got, tt.want)
			}
			if len(hints) > 0 {
				if hints[0].Severity != tt.severity || !strings.Contains(hints[0].Detail, tt.detail) {
					t.Errorf("hint %+v, want severity %s and detail containing %q", hints[0], tt.severity, tt.detail)
				}
			}
		})
	}
}

func kindStrings(k []HintKind) []string {
	out := make([]string, len(k))
	for i, v := range k {
		out[i] = string(v)
	}
	return out
}

func TestDuplicateHints(t *testing.T) {
	names := map[uint32]string{2: "Core Switch"}
	tests := []struct {
		name string
		d    duplicateStats
		want []HintKind
	}{
		{name: "nothing sampled"},
		{name: "no overlap", d: duplicateStats{sampled: 1000}},
		{
			name: "overlap",
			d:    duplicateStats{sampled: 1000, shared: map[uint32]uint64{2: 400, 3: 30, 4: 10}},
			want: []HintKind{HintOverlappingDevices},
		},
		{
			name: "two overlaps, largest first",
			d:    duplicateStats{sampled: 1000, shared: map[uint32]uint64{3: 60, 2: 400}},
			want: []HintKind{HintOverlappingDevices, HintOverlappingDevices},
		},
		{name: "too few samples", d: duplicateStats{sampled: 30, shared: map[uint32]uint64{2: 19}}},
		{name: "too small a share", d: duplicateStats{sampled: 100_000, shared: map[uint32]uint64{2: 4000}, twice: 4000}},
		{name: "two pairs", d: duplicateStats{sampled: 1000, twice: 500}, want: []HintKind{HintDuplicateRecords}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hints := duplicateHints(tt.d, names)
			if got := kinds(hints); strings.Join(kindStrings(got), ",") != strings.Join(kindStrings(tt.want), ",") {
				t.Fatalf("hints %v, want %v", got, tt.want)
			}
		})
	}

	hints := duplicateHints(duplicateStats{sampled: 1000, shared: map[uint32]uint64{3: 60, 2: 400}}, names)
	if hints[0].OtherDeviceID != 2 || hints[0].Title != "About 40% of conversations are also reported by Core Switch." {
		t.Errorf("first hint %+v", hints[0])
	}
	if hints[1].OtherDeviceID != 3 || !strings.Contains(hints[1].Title, "device 3") {
		t.Errorf("second hint %+v", hints[1])
	}
}

func TestSamplingHints(t *testing.T) {
	// rate is used from first until last before testNow.
	rate := func(r uint32, last time.Duration, first ...time.Duration) SamplingRate {
		f := last + time.Minute
		if len(first) > 0 {
			f = first[0]
		}
		return SamplingRate{Rate: r, Records: 10, FirstSeen: testNow.Add(-f), LastSeen: testNow.Add(-last)}
	}
	tests := []struct {
		name   string
		rates  []SamplingRate
		want   []HintKind
		detail string
	}{
		{name: "none"},
		{name: "one rate", rates: []SamplingRate{rate(1, time.Minute)}},
		{
			name: "changed", rates: []SamplingRate{rate(1000, time.Minute, 2*time.Hour), rate(1, 3*time.Hour, 20*time.Hour)},
			want: []HintKind{HintSamplingChanged}, detail: "used to be sampled 1 in 1 (unsampled) and are now sampled 1 in 1000",
		},
		{
			name: "mixed", rates: []SamplingRate{rate(512, time.Minute), rate(256, 2*time.Minute)},
			want: []HintKind{HintSamplingMixed}, detail: "sampled 1 in 512 and 1 in 256",
		},
		{
			name:  "changed and mixed",
			rates: []SamplingRate{rate(512, time.Minute, time.Hour), rate(256, 2*time.Minute, time.Hour), rate(1, 5*time.Hour)},
			want:  []HintKind{HintSamplingChanged, HintSamplingMixed},
		},
		{name: "only old rates", rates: []SamplingRate{rate(512, 2*time.Hour), rate(256, 3*time.Hour)}},
		{
			// Two interfaces with their own rates; one went quiet.
			name:  "a rate in use at the same time stopped",
			rates: []SamplingRate{rate(1000, time.Minute, 20*time.Hour), rate(100, 3*time.Hour, 20*time.Hour)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hints := samplingHints(tt.rates, testNow)
			if got := kinds(hints); strings.Join(kindStrings(got), ",") != strings.Join(kindStrings(tt.want), ",") {
				t.Fatalf("hints %v, want %v", got, tt.want)
			}
			if tt.detail != "" && !strings.Contains(hints[0].Detail, tt.detail) {
				t.Errorf("detail %q, want it to contain %q", hints[0].Detail, tt.detail)
			}
		})
	}
}

func TestEvaluateOrdersWarningsFirst(t *testing.T) {
	ifaces := []interfaces.Interface{iface(1, 1, "a", interfaces.RoleWAN), iface(1, 2, "b", interfaces.RoleLAN)}
	data := &deviceData{
		traffic:    []pairTraffic{{2, 1, 100}},
		duplicates: duplicateStats{sampled: 1000, twice: 500},
		sampling:   []SamplingRate{{Rate: 2, LastSeen: testNow}, {Rate: 4, LastSeen: testNow}},
	}
	sum, hints := evaluate(receiving(), ifaces, data, false, evalEnv{now: testNow})
	if got := kinds(hints); len(got) != 2 || got[0] != HintDuplicateRecords || got[1] != HintSamplingMixed {
		t.Errorf("hints %v", got)
	}
	// Notes don't make a warning.
	if sum.Status != StatusWarning || len(sum.Reasons) != 1 || sum.Reasons[0] != hints[0].Title {
		t.Errorf("summary %+v", sum)
	}
}

func TestFormatting(t *testing.T) {
	shares := map[float64]string{0: "less than 1%", 0.005: "less than 1%", 0.05: "5.0%", 0.123: "12%", 0.999: "100%"}
	for in, want := range shares {
		if got := formatShare(in); got != want {
			t.Errorf("formatShare(%v) = %q, want %q", in, got, want)
		}
	}
	durations := map[time.Duration]string{
		30 * time.Second: "1 minute", 5 * time.Minute: "5 minutes", 90 * time.Minute: "90 minutes",
		3 * time.Hour: "3 hours", 50 * time.Hour: "2 days",
	}
	for in, want := range durations {
		if got := formatDuration(in); got != want {
			t.Errorf("formatDuration(%v) = %q, want %q", in, got, want)
		}
	}
	labels := []string{"a", "b", "c", "d", "e", "f", "g"}
	for n, want := range map[int]string{0: "", 1: "a", 2: "a and b", 3: "a, b, and c", 7: "a, b, c, d, and 3 more"} {
		if got := joinLabels(labels[:n]); got != want {
			t.Errorf("joinLabels(%d) = %q, want %q", n, got, want)
		}
	}
}

// A device that derives direction from addresses needs no WAN interface and
// no roles; the other checks still apply.
func TestEvaluateSkipsRoleChecksFromAddresses(t *testing.T) {
	ifaces := []interfaces.Interface{iface(1, 5, "br-lan", interfaces.RoleUnassigned)}
	data := &deviceData{
		traffic:    []pairTraffic{{5, 5, 1000}, {5, 6, 1000}},
		duplicates: duplicateStats{sampled: 1000, twice: 500},
	}
	if _, hints := evaluate(receiving(), ifaces, data, false, evalEnv{now: testNow}); !slices.Contains(kinds(hints), HintUnassignedInterfaces) {
		t.Fatalf("interface mode: hints %v, want unassigned interfaces", kinds(hints))
	}
	v := receiving()
	v.DirectionFrom = devices.DirectionFromAddresses
	sum, hints := evaluate(v, ifaces, data, false, evalEnv{now: testNow})
	if got := kinds(hints); len(got) != 1 || got[0] != HintDuplicateRecords {
		t.Errorf("address mode: hints %v, want only duplicate records", got)
	}
	if sum.Status != StatusWarning || len(sum.Reasons) != 1 {
		t.Errorf("address mode: summary %+v", sum)
	}

	// Without unassigned interfaces, interface mode warns about the missing
	// WAN interface and address mode doesn't.
	lan := []interfaces.Interface{iface(1, 5, "br-lan", interfaces.RoleLAN), iface(1, 6, "wlan0", interfaces.RoleLAN)}
	data.duplicates = duplicateStats{}
	if _, hints := evaluate(receiving(), lan, data, false, evalEnv{now: testNow}); !slices.Contains(kinds(hints), HintNoWAN) {
		t.Errorf("interface mode: hints %v, want no WAN", kinds(hints))
	}
	if sum, hints := evaluate(v, lan, data, false, evalEnv{now: testNow}); len(hints) != 0 || sum.Status != StatusOK {
		t.Errorf("address mode: %+v, hints %v", sum, kinds(hints))
	}
}
