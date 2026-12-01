package health

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/labels"
	"github.com/jlbyh2o/Eddymeter/internal/labels/labelstest"
)

var (
	lan1 = netip.MustParsePrefix("2001:db8:1:1::/64")
	lan2 = netip.MustParsePrefix("2001:db8:1:2::/64")
	lan3 = netip.MustParsePrefix("2001:db8:1:3::/64")
	lan4 = netip.MustParsePrefix("2001:db8:2:4::/64")
	lan5 = netip.MustParsePrefix("2001:db8:2:5::/64")
)

func addressMode(v devices.View) devices.View {
	v.DirectionFrom = devices.DirectionFromAddresses
	return v
}

// testLAN is a device's traffic: 1000 bytes, half of it transit, behind
// five candidate prefixes, the last carrying less than 1%.
func testLAN() *lanPrefixes {
	return &lanPrefixes{total: 1000, transit: 500, candidates: []prefixTraffic{
		{lan1, 300}, {lan2, 100}, {lan3, 50}, {lan4, 20}, {lan5, 5},
	}}
}

func suggested(hints []Hint) []netip.Prefix {
	h := hasKind(hints, HintPublicLANPrefixes)
	if h == nil {
		return nil
	}
	out := make([]netip.Prefix, len(h.Prefixes))
	for i, p := range h.Prefixes {
		out[i] = p.Prefix
	}
	return out
}

// testLabels returns a snapshot of the labels created by each NewLabel.
func testLabels(t *testing.T, nls ...labels.NewLabel) *labels.Snapshot {
	t.Helper()
	svc := labels.NewService(labelstest.NewStore(), labels.Options{})
	for _, nl := range nls {
		if _, err := svc.Create(context.Background(), nl); err != nil {
			t.Fatalf("create label %q: %v", nl.Name, err)
		}
	}
	return svc.Snapshot()
}

func TestLANPrefixHint(t *testing.T) {
	v := addressMode(receiving())
	data := &deviceData{lan: testLAN()}
	sum, hints := evaluate(v, nil, data, false, evalEnv{now: testNow})
	h := hasKind(hints, HintPublicLANPrefixes)
	if h == nil {
		t.Fatalf("hints %v, want public LAN prefixes", kinds(hints))
	}
	if got := suggested(hints); !slices.Equal(got, []netip.Prefix{lan1, lan2, lan3}) {
		t.Errorf("suggested %v, want the three busiest", got)
	}
	if h.Severity != SeverityWarning || sum.Status != StatusWarning || !slices.Contains(sum.Reasons, h.Title) {
		t.Errorf("summary %+v, hint %+v; want a warning", sum, h)
	}
	if !strings.Contains(h.Title, "3 prefixes") {
		t.Errorf("title %q", h.Title)
	}
	for _, s := range []string{"50%", "2001:db8:1:1::/64 (30%)", "2001:db8:1:2::/64 (10%)", "2001:db8:1:3::/64 (5.0%)", "Internal network"} {
		if !strings.Contains(h.Detail, s) {
			t.Errorf("detail %q lacks %q", h.Detail, s)
		}
	}
	p := h.Prefixes[0]
	if p.Bytes != 300 || p.Share != 0.3 || p.LabelName != "LAN IPv6 2001:db8:1:1::/64" {
		t.Errorf("first suggestion %+v", p)
	}

	// Interface mode leaves it to roles.
	if got := suggested(func() []Hint { _, h := evaluate(receiving(), nil, data, false, evalEnv{now: testNow}); return h }()); got != nil {
		t.Errorf("interface mode suggested %v", got)
	}

	// Too little transit traffic.
	data.lan = testLAN()
	data.lan.transit = 40
	if _, hints := evaluate(v, nil, data, false, evalEnv{now: testNow}); len(hints) != 0 {
		t.Errorf("little transit: hints %v", kinds(hints))
	}
	data.lan = &lanPrefixes{}
	if _, hints := evaluate(v, nil, data, false, evalEnv{now: testNow}); len(hints) != 0 {
		t.Errorf("no traffic: hints %v", kinds(hints))
	}
}

func TestLANPrefixHintSkipsDismissedAndLabeled(t *testing.T) {
	v := addressMode(receiving())
	data := &deviceData{lan: testLAN()}
	hints := func(env evalEnv) []Hint {
		env.now = testNow
		_, h := evaluate(v, nil, data, false, env)
		return h
	}

	if got := suggested(hints(evalEnv{dismissed: []netip.Prefix{lan1}})); !slices.Equal(got, []netip.Prefix{lan2, lan3, lan4}) {
		t.Errorf("lan1 dismissed: suggested %v", got)
	}
	// lan5 carries too little to replace dismissed ones.
	if got := suggested(hints(evalEnv{dismissed: []netip.Prefix{lan1, lan2, lan3, lan4}})); got != nil {
		t.Errorf("all dismissed: suggested %v", got)
	}

	no := false
	snap := testLabels(t,
		// The same network, internal: covered.
		labels.NewLabel{Name: "LAN 2", CIDRs: []netip.Prefix{lan2}},
		// An external network around lan1 doesn't cover it, and an
		// internal one inside it covers only part.
		labels.NewLabel{Name: "ISP", Internal: &no, CIDRs: []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/48")}},
		labels.NewLabel{Name: "Servers", CIDRs: []netip.Prefix{netip.MustParsePrefix("2001:db8:1:1::/80")}},
		// An internal network around lan4 covers it.
		labels.NewLabel{Name: "Site 2", CIDRs: []netip.Prefix{netip.MustParsePrefix("2001:db8:2::/56")}},
	)
	if got := suggested(hints(evalEnv{labels: snap})); !slices.Equal(got, []netip.Prefix{lan1, lan3}) {
		t.Errorf("labeled: suggested %v, want lan1 and lan3", got)
	}
	// An external label for exactly the prefix: the admin decided.
	snap = testLabels(t, labels.NewLabel{Name: "Not ours", Internal: &no, CIDRs: []netip.Prefix{lan1}})
	if got := suggested(hints(evalEnv{labels: snap, dismissed: []netip.Prefix{lan2, lan3}})); !slices.Equal(got, []netip.Prefix{lan4}) {
		t.Errorf("external label: suggested %v, want lan4", got)
	}
	h := hasKind(hints(evalEnv{labels: snap, dismissed: []netip.Prefix{lan2, lan3}}), HintPublicLANPrefixes)
	if h.Title != "Traffic of 2001:db8:2:4::/64 counts as transit." || !strings.Contains(h.Detail, "If it is on your LAN") {
		t.Errorf("one suggestion: %+v", h)
	}
}

func TestDismissPrefix(t *testing.T) {
	clk := &clock{t: testNow}
	f := &fakeReader{}
	views := fakeDevices{addressMode(approved(1, "Home", testNow)), approved(2, "Office", testNow)}
	s := newTestService(views, f, clk)
	store := &MemoryDismissals{}
	s.opts.Dismissals = store
	var lanRuns []uint32
	s.readLAN = func(_ context.Context, ids []uint32, _ time.Time) (map[uint32]*lanPrefixes, error) {
		lanRuns = append(lanRuns, ids...)
		return map[uint32]*lanPrefixes{1: testLAN()}, nil
	}
	ctx := context.Background()

	r, err := s.Report(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := suggested(r.Hints); !slices.Equal(got, []netip.Prefix{lan1, lan2, lan3}) || !slices.Equal(lanRuns, []uint32{1}) {
		t.Fatalf("suggested %v after LAN checks of %v", got, lanRuns)
	}

	// The prefix is normalized.
	got, err := s.DismissPrefix(ctx, 1, netip.MustParsePrefix("2001:db8:1:1::5/64"))
	if err != nil || got != lan1 {
		t.Fatalf("DismissPrefix = %v, %v", got, err)
	}
	if _, err := s.DismissPrefix(ctx, 1, lan1); err != nil {
		t.Errorf("dismissing twice: %v", err)
	}
	r, err = s.Report(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := suggested(r.Hints); !slices.Equal(got, []netip.Prefix{lan2, lan3, lan4}) {
		t.Errorf("after dismissing: suggested %v", got)
	}
	if !slices.Equal(r.DismissedPrefixes, []netip.Prefix{lan1}) {
		t.Errorf("dismissed %v", r.DismissedPrefixes)
	}
	// Interface-mode devices' reports don't list dismissals.
	if r, err := s.Report(ctx, 2); err != nil || r.DismissedPrefixes != nil {
		t.Errorf("Report(2) dismissed %v, %v", r.DismissedPrefixes, err)
	}

	if _, err := s.RestorePrefix(ctx, 1, lan1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestorePrefix(ctx, 1, lan1); err != nil {
		t.Errorf("restoring twice: %v", err)
	}
	r, _ = s.Report(ctx, 1)
	if got := suggested(r.Hints); !slices.Equal(got, []netip.Prefix{lan1, lan2, lan3}) || len(r.DismissedPrefixes) != 0 {
		t.Errorf("after restoring: suggested %v, dismissed %v", got, r.DismissedPrefixes)
	}

	if _, err := s.DismissPrefix(ctx, 9, lan1); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown device: %v", err)
	}
	if _, err := s.DismissPrefix(ctx, 1, netip.MustParsePrefix("::ffff:10.0.0.0/80")); !errors.As(err, new(*ValidationError)) {
		t.Errorf("invalid prefix: %v", err)
	}
	s.opts.Dismissals = nil
	if _, err := s.DismissPrefix(ctx, 1, lan1); !errors.Is(err, ErrNoDismissals) {
		t.Errorf("without a store: %v", err)
	}
}

// A failed LAN prefix query is reported for address-mode devices only, and
// leaves the other checks alone.
func TestLANPrefixQueryFailure(t *testing.T) {
	clk := &clock{t: testNow}
	s := newTestService(fakeDevices{addressMode(approved(1, "Home", testNow)), approved(2, "Office", testNow)}, &fakeReader{}, clk)
	s.log = slog.New(slog.DiscardHandler)
	s.readLAN = func(context.Context, []uint32, time.Time) (map[uint32]*lanPrefixes, error) {
		return nil, errors.New("no dictionary")
	}
	r, err := s.Report(context.Background(), 1)
	if err != nil || !r.ChecksFailed || r.Status != StatusWarning || len(r.Reasons) != 1 {
		t.Errorf("Report(1) = %+v, %v; want failed checks", r, err)
	}
	sums, err := s.Summaries(context.Background())
	// Device 2's warning is about its (fake) traffic, not the checks.
	if err != nil || sums[1].Status != StatusWarning || slices.Contains(sums[2].Reasons, sums[1].Reasons[0]) {
		t.Errorf("Summaries = %+v, %v", sums, err)
	}
	if r, err := s.Report(context.Background(), 2); err != nil || r.ChecksFailed {
		t.Errorf("Report(2) = %+v, %v; want the checks to count", r, err)
	}
}
