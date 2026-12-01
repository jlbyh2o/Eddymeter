package settings_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/settings"
	"github.com/jlbyh2o/Flowalyzer/internal/settings/settingstest"
)

func newService(t *testing.T, store settings.Store) *settings.Service {
	t.Helper()
	svc := settings.New(settings.Options{Store: store})
	if err := svc.Load(context.Background()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	return svc
}

func fieldErrors(t *testing.T, err error) map[string]string {
	t.Helper()
	v, ok := errors.AsType[*settings.ValidationError](err)
	if !ok {
		t.Fatalf("error %v is not a ValidationError", err)
	}
	return v.Fields
}

func TestDefaults(t *testing.T) {
	got := newService(t, settingstest.NewStore()).Get()
	want := settings.Settings{
		Retention:     settings.Retention{FlowDays: 30, HourlyDays: 365},
		Collection:    settings.Collection{ListenAddrs: []string{":2055", ":4739"}, SFlowListenAddrs: []string{":6343"}},
		ReferenceData: settings.ReferenceData{GeoSource: settings.GeoSourceDBIPLite},
		Export:        settings.Export{RawRowCap: 1_000_000},
		Updates:       settings.Updates{Check: true},
		Audit:         settings.Audit{RetentionDays: 365},
	}
	if !got.Equal(want) {
		t.Errorf("defaults = %+v, want %+v", got, want)
	}
	if loc := got.Organization.Location(); loc.String() != "UTC" {
		t.Errorf("Location() without a time zone = %v, want UTC", loc)
	}
}

func TestLoadIgnoresInvalidValues(t *testing.T) {
	store := settingstest.NewStore()
	store.Set(settings.KeyOrganizationName, `"  Example Co  "`)
	store.Set(settings.KeyTimeZone, `"Mars/Olympus_Mons"`)
	store.Set(settings.KeyFlowRetentionDays, `3650`)
	store.Set(settings.KeyFlowListenAddrs, `["9995"]`)
	store.Set(settings.KeyGeoSource, `"maxmind"`)
	store.Set(settings.KeyRawExportRowCap, `"lots"`)
	got := newService(t, store).Get()

	if got.Organization.Name != "Example Co" {
		t.Errorf("name = %q, want the trimmed saved name", got.Organization.Name)
	}
	if got.Organization.TimeZone != "" || got.Export.RawRowCap != 1_000_000 {
		t.Errorf("invalid values not replaced by defaults: %+v", got)
	}
	// A retention above the maximum, which earlier versions allowed, keeps
	// as much data as possible instead of dropping to the default.
	if got.Retention.FlowDays != settings.MaxFlowRetentionDays {
		t.Errorf("retention = %d, want the maximum", got.Retention.FlowDays)
	}
	if got.ReferenceData.GeoSource != settings.GeoSourceDBIPLite {
		t.Errorf("geo source = %q, want the default", got.ReferenceData.GeoSource)
	}
	if !slices.Equal(got.Collection.ListenAddrs, []string{":9995"}) {
		t.Errorf("listen addrs = %v, want [:9995]", got.Collection.ListenAddrs)
	}
}

func TestOrganizationValidation(t *testing.T) {
	svc := newService(t, settingstest.NewStore())
	ctx := context.Background()

	got, err := svc.SetOrganization(ctx, settings.Organization{Name: " Example ", TimeZone: "America/Denver"})
	if err != nil {
		t.Fatalf("SetOrganization: %v", err)
	}
	if got.Organization != (settings.Organization{Name: "Example", TimeZone: "America/Denver"}) {
		t.Errorf("organization = %+v", got.Organization)
	}
	if loc := got.Organization.Location(); loc.String() != "America/Denver" {
		t.Errorf("Location() = %v", loc)
	}

	for _, tc := range []struct {
		org   settings.Organization
		field string
	}{
		{settings.Organization{TimeZone: "Nowhere/Special"}, "time_zone"},
		{settings.Organization{TimeZone: "Local"}, "time_zone"},
		{settings.Organization{TimeZone: "../etc/passwd"}, "time_zone"},
		{settings.Organization{Name: strings.Repeat("x", 101)}, "name"},
		{settings.Organization{Name: "a\tb"}, "name"},
	} {
		_, err := svc.SetOrganization(ctx, tc.org)
		if fields := fieldErrors(t, err); fields[tc.field] == "" || len(fields) != 1 {
			t.Errorf("SetOrganization(%+v) errors = %v, want one for %s", tc.org, fields, tc.field)
		}
	}
	if svc.Get().Organization.TimeZone != "America/Denver" {
		t.Error("a rejected change was kept")
	}
}

func TestRetentionAndExportValidation(t *testing.T) {
	svc := newService(t, settingstest.NewStore())
	ctx := context.Background()
	for _, days := range []int{0, -1, 366} {
		if _, err := svc.SetRetention(ctx, settings.Retention{FlowDays: days}); fieldErrors(t, err)["flow_days"] == "" {
			t.Errorf("SetRetention(%d) accepted", days)
		}
	}
	if _, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 365}); err != nil {
		t.Errorf("SetRetention(365): %v", err)
	}
	for _, rows := range []int{0, settings.MaxRawRowCap + 1} {
		if _, err := svc.SetExport(ctx, settings.Export{RawRowCap: rows}); fieldErrors(t, err)["raw_row_cap"] == "" {
			t.Errorf("SetExport(%d) accepted", rows)
		}
	}
	if got, err := svc.SetExport(ctx, settings.Export{RawRowCap: 5000}); err != nil || got.Export.RawRowCap != 5000 {
		t.Errorf("SetExport(5000) = %+v, %v", got.Export, err)
	}
}

func TestReferenceDataValidation(t *testing.T) {
	svc := newService(t, settingstest.NewStore())
	ctx := context.Background()
	if _, err := svc.SetReferenceData(ctx, settings.ReferenceData{GeoSource: "maxmind"}); fieldErrors(t, err)["geo_source"] == "" {
		t.Error("an unsupported source was accepted")
	}
	got, err := svc.SetReferenceData(ctx, settings.ReferenceData{})
	if err != nil || got.ReferenceData.GeoSource != settings.GeoSourceDBIPLite {
		t.Errorf("empty source = %+v, %v; want the default", got.ReferenceData, err)
	}
}

func TestNormalizeListenAddrs(t *testing.T) {
	ok := []struct {
		in   []string
		want []string
	}{
		{[]string{"2055"}, []string{":2055"}},
		{[]string{" 2055 ", ":4739"}, []string{":2055", ":4739"}},
		{[]string{"0.0.0.0:2055"}, []string{":2055"}},
		{[]string{"[::]:2055"}, []string{":2055"}},
		{[]string{"192.0.2.1:2055", "192.0.2.2:2055"}, []string{"192.0.2.1:2055", "192.0.2.2:2055"}},
		{[]string{"[2001:DB8::1]:4739"}, []string{"[2001:db8::1]:4739"}},
		{[]string{"[::ffff:192.0.2.1]:4739"}, []string{"192.0.2.1:4739"}},
	}
	for _, tc := range ok {
		got, msg := settings.NormalizeListenAddrs(tc.in)
		if msg != "" || !slices.Equal(got, tc.want) {
			t.Errorf("NormalizeListenAddrs(%q) = %q, %q; want %q", tc.in, got, msg, tc.want)
		}
	}

	bad := [][]string{
		nil,
		{""},
		{"0"},
		{"65536"},
		{"-1"},
		{"+2055"},
		{"localhost:2055"},
		{"[fe80::1%eth0]:2055"},
		{"192.0.2.1"},
		{"2055", "2055"},
		{"2055", "192.0.2.1:2055"},
		{"192.0.2.1:2055", "[::ffff:192.0.2.1]:2055"},
		slices.Repeat([]string{"1"}, settings.MaxListenAddrs+1),
	}
	for _, in := range bad {
		if got, msg := settings.NormalizeListenAddrs(in); msg == "" {
			t.Errorf("NormalizeListenAddrs(%q) = %q, want an error", in, got)
		}
	}
}

func TestSFlowListenAddrs(t *testing.T) {
	svc := newService(t, settingstest.NewStore())
	ctx := context.Background()

	got, err := svc.SetCollection(ctx, settings.Collection{ListenAddrs: []string{"2055"}, SFlowListenAddrs: []string{"6343", "192.0.2.1:6400"}})
	if err != nil || !slices.Equal(got.Collection.SFlowListenAddrs, []string{":6343", "192.0.2.1:6400"}) {
		t.Fatalf("SetCollection = %+v, %v", got.Collection, err)
	}
	if all := got.Collection.AllListenAddrs(); !slices.Equal(all, []string{":2055", ":6343", "192.0.2.1:6400"}) {
		t.Errorf("AllListenAddrs() = %v", all)
	}

	// Without the sFlow list, as from a client that predates it, the
	// current one is kept.
	got, err = svc.SetCollection(ctx, settings.Collection{ListenAddrs: []string{"2056"}})
	if err != nil || !slices.Equal(got.Collection.SFlowListenAddrs, []string{":6343", "192.0.2.1:6400"}) {
		t.Errorf("sFlow ports left out = %#v, %v", got.Collection.SFlowListenAddrs, err)
	}

	// The sFlow list may be empty; the NetFlow and IPFIX list may not.
	got, err = svc.SetCollection(ctx, settings.Collection{ListenAddrs: []string{"2055"}, SFlowListenAddrs: []string{}})
	if err != nil || got.Collection.SFlowListenAddrs == nil || len(got.Collection.SFlowListenAddrs) != 0 {
		t.Errorf("no sFlow ports = %#v, %v", got.Collection.SFlowListenAddrs, err)
	}

	bad := []settings.Collection{
		{ListenAddrs: []string{"2055"}, SFlowListenAddrs: []string{"2055"}},
		{ListenAddrs: []string{"2055"}, SFlowListenAddrs: []string{"192.0.2.1:2055"}},
		{ListenAddrs: []string{"192.0.2.1:2055"}, SFlowListenAddrs: []string{"0.0.0.0:2055"}},
		{ListenAddrs: []string{"2055"}, SFlowListenAddrs: []string{"6343", "6343"}},
		{ListenAddrs: []string{"2055"}, SFlowListenAddrs: []string{"host:6343"}},
	}
	for _, c := range bad {
		_, err := svc.SetCollection(ctx, c)
		if fields := fieldErrors(t, err); fields["sflow_listen_addrs"] == "" {
			t.Errorf("SetCollection(%+v) errors = %v, want one on sflow_listen_addrs", c, fields)
		}
	}
	// Different addresses can share a port.
	if _, err := svc.SetCollection(ctx, settings.Collection{
		ListenAddrs: []string{"192.0.2.1:2055"}, SFlowListenAddrs: []string{"192.0.2.2:2055"},
	}); err != nil {
		t.Errorf("the same port on different addresses: %v", err)
	}
}

func TestLoadDropsConflictingSFlowPorts(t *testing.T) {
	// An install from before the sFlow setting listed 6343 with the other
	// ports. The default sFlow port then conflicts, and is left out.
	store := settingstest.NewStore()
	store.Set(settings.KeyFlowListenAddrs, `[":2055", ":6343"]`)
	got := newService(t, store).Get().Collection
	if !slices.Equal(got.ListenAddrs, []string{":2055", ":6343"}) || len(got.SFlowListenAddrs) != 0 {
		t.Errorf("collection = %+v", got)
	}

	// A saved sFlow list keeps the ports that don't conflict.
	store.Set(settings.KeySFlowListenAddrs, `[":6343", ":6400"]`)
	got = newService(t, store).Get().Collection
	if !slices.Equal(got.SFlowListenAddrs, []string{":6400"}) {
		t.Errorf("sFlow addrs = %v, want [:6400]", got.SFlowListenAddrs)
	}
}

func TestChangesAreSavedAndReloaded(t *testing.T) {
	store := settingstest.NewStore()
	svc := newService(t, store)
	ctx := context.Background()
	if _, err := svc.SetCollection(ctx, settings.Collection{ListenAddrs: []string{"9995", "192.0.2.1:4739"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 7}); err != nil {
		t.Fatal(err)
	}
	if v := store.Values(); v[settings.KeyFlowListenAddrs] != `[":9995","192.0.2.1:4739"]` || v[settings.KeyFlowRetentionDays] != "7" {
		t.Errorf("stored values = %v", v)
	}
	reloaded := newService(t, store).Get()
	if !reloaded.Equal(svc.Get()) {
		t.Errorf("reloaded %+v, want %+v", reloaded, svc.Get())
	}
	// Changing one section leaves the others' saved values alone.
	if _, ok := store.Values()[settings.KeyRawExportRowCap]; ok {
		t.Error("an untouched setting was saved")
	}
}

func TestSubscribersAreNotifiedOfSavedChanges(t *testing.T) {
	svc := newService(t, settingstest.NewStore())
	ctx := context.Background()
	var calls []int
	unsubscribe := svc.Subscribe(func(old, next settings.Settings) {
		if old.Retention.FlowDays == next.Retention.FlowDays {
			t.Errorf("notified with no change: %d", next.Retention.FlowDays)
		}
		calls = append(calls, next.Retention.FlowDays)
	})

	if _, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 10}); err != nil {
		t.Fatal(err)
	}
	// No change, and an invalid change: no notification.
	if _, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 10}); err != nil {
		t.Fatal(err)
	}
	_, _ = svc.SetRetention(ctx, settings.Retention{FlowDays: 0})
	if !slices.Equal(calls, []int{10}) {
		t.Errorf("notifications = %v, want [10]", calls)
	}

	unsubscribe()
	if _, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 11}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Errorf("notified after unsubscribing: %v", calls)
	}
}

// recorder is an Applier that records its calls and can fail.
type recorder struct {
	calls   [][2]int // old and new retention
	undoing []bool   // settings.Undoing for each call
	fail    error
}

func (r *recorder) apply(ctx context.Context, old, next settings.Settings) error {
	r.calls = append(r.calls, [2]int{old.Retention.FlowDays, next.Retention.FlowDays})
	r.undoing = append(r.undoing, settings.Undoing(ctx))
	if r.fail != nil && next.Retention.FlowDays != 30 {
		return r.fail
	}
	return nil
}

func TestAppliersRunBeforeSavingAndUndoOnFailure(t *testing.T) {
	store := settingstest.NewStore()
	svc := newService(t, store)
	ctx := context.Background()
	first, second := &recorder{}, &recorder{}
	svc.AddApplier(first.apply)
	svc.AddApplier(second.apply)

	if _, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 60}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(first.calls, [][2]int{{30, 60}}) || !slices.Equal(second.calls, [][2]int{{30, 60}}) {
		t.Fatalf("calls = %v, %v", first.calls, second.calls)
	}
	first.calls, second.calls = nil, nil

	// The second applier fails: the first is undone, nothing is saved.
	second.fail = settings.FieldError("flow_days", "nope")
	_, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 90})
	if fieldErrors(t, err)["flow_days"] != "nope" {
		t.Errorf("error = %v, want the applier's field error", err)
	}
	if !slices.Equal(first.calls, [][2]int{{60, 90}, {90, 60}}) {
		t.Errorf("first applier calls = %v, want apply then undo", first.calls)
	}
	if svc.Get().Retention.FlowDays != 60 || store.Values()[settings.KeyFlowRetentionDays] != "60" {
		t.Error("a change that failed to apply was kept")
	}

	// Other errors are reported as ApplyErrors.
	second.fail = errors.New("database unavailable")
	_, err = svc.SetRetention(ctx, settings.Retention{FlowDays: 90})
	if _, ok := errors.AsType[*settings.ApplyError](err); !ok {
		t.Errorf("error = %v, want an ApplyError", err)
	}

	// A failed save undoes every applier.
	second.fail = nil
	first.calls, second.calls = nil, nil
	first.undoing, second.undoing = nil, nil
	store.FailSaves(true)
	if _, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 90}); !errors.Is(err, settingstest.ErrSaveFailed) {
		t.Errorf("error = %v, want the save error", err)
	}
	if !slices.Equal(second.calls, [][2]int{{60, 90}, {90, 60}}) || !slices.Equal(first.calls, [][2]int{{60, 90}, {90, 60}}) {
		t.Errorf("calls = %v, %v; want apply then undo", first.calls, second.calls)
	}
	if !slices.Equal(first.undoing, []bool{false, true}) || !slices.Equal(second.undoing, []bool{false, true}) {
		t.Errorf("Undoing = %v, %v; want false when applying and true when undoing", first.undoing, second.undoing)
	}
	if svc.Get().Retention.FlowDays != 60 {
		t.Error("a change that failed to save was kept")
	}
}

func TestGetReturnsACopy(t *testing.T) {
	svc := newService(t, settingstest.NewStore())
	s := svc.Get()
	s.Collection.ListenAddrs[0] = ":1"
	if svc.Get().Collection.ListenAddrs[0] != ":2055" {
		t.Error("changing the result of Get changed the service's settings")
	}
}

func TestLoadReplacesATooShortRetentionWithTheDefault(t *testing.T) {
	store := settingstest.NewStore()
	store.Set(settings.KeyFlowRetentionDays, `0`)
	if got := newService(t, store).Get().Retention.FlowDays; got != 30 {
		t.Errorf("retention = %d, want the default", got)
	}
}

func TestHourlyRetention(t *testing.T) {
	store := settingstest.NewStore()
	svc := newService(t, store)
	ctx := context.Background()

	got, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 14, HourlyDays: 730})
	if err != nil || got.Retention != (settings.Retention{FlowDays: 14, HourlyDays: 730}) {
		t.Fatalf("SetRetention = %+v, %v", got.Retention, err)
	}
	if v := store.Values()[settings.KeyHourlyRetentionDays]; v != "730" {
		t.Errorf("saved %q", v)
	}
	// Without hourly_days, the hourly retention is kept.
	if got, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 20}); err != nil || got.Retention.HourlyDays != 730 {
		t.Errorf("SetRetention(flow only) = %+v, %v", got.Retention, err)
	}
	if _, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 20, HourlyDays: 30}); err != nil {
		t.Fatal(err)
	}
	// ... raised to the flow retention if that is longer.
	if got, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 60}); err != nil || got.Retention.HourlyDays != 60 {
		t.Errorf("SetRetention(flow only, longer) = %+v, %v", got.Retention, err)
	}
	if _, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 20, HourlyDays: 730}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []settings.Retention{
		{FlowDays: 30, HourlyDays: settings.MinHourlyRetentionDays - 1},
		{FlowDays: 30, HourlyDays: settings.MaxHourlyRetentionDays + 1},
		{FlowDays: 60, HourlyDays: 59}, // shorter than flow retention
	} {
		if _, err := svc.SetRetention(ctx, r); fieldErrors(t, err)["hourly_days"] == "" {
			t.Errorf("SetRetention(%+v) accepted", r)
		}
	}
	if got := svc.Get().Retention; got != (settings.Retention{FlowDays: 20, HourlyDays: 730}) {
		t.Errorf("retention = %+v after rejected changes", got)
	}
	if _, err := svc.SetRetention(ctx, settings.Retention{FlowDays: 60, HourlyDays: 60}); err != nil {
		t.Errorf("equal retentions: %v", err)
	}
}

func TestLoadRepairsAnHourlyRetentionShorterThanFlowRetention(t *testing.T) {
	store := settingstest.NewStore()
	store.Set(settings.KeyFlowRetentionDays, `90`)
	store.Set(settings.KeyHourlyRetentionDays, `30`)
	if got := newService(t, store).Get().Retention; got != (settings.Retention{FlowDays: 90, HourlyDays: 90}) {
		t.Errorf("retention = %+v, want hourly raised to 90", got)
	}
}

func TestUpdatesSetting(t *testing.T) {
	store := settingstest.NewStore()
	svc := newService(t, store)
	got, err := svc.SetUpdates(context.Background(), settings.Updates{Check: false})
	if err != nil || got.Updates.Check {
		t.Fatalf("SetUpdates(off) = %+v, %v", got.Updates, err)
	}
	// It is saved and loaded again.
	if reloaded := newService(t, store).Get(); reloaded.Updates.Check {
		t.Error("the update check is on again after a reload")
	}
	if got, err := svc.SetUpdates(context.Background(), settings.Updates{Check: true}); err != nil || !got.Updates.Check {
		t.Errorf("SetUpdates(on) = %+v, %v", got.Updates, err)
	}
}

func TestAuditSetting(t *testing.T) {
	store := settingstest.NewStore()
	svc := newService(t, store)
	got, err := svc.SetAudit(context.Background(), settings.Audit{RetentionDays: 90})
	if err != nil || got.Audit.RetentionDays != 90 {
		t.Fatalf("SetAudit(90) = %+v, %v", got.Audit, err)
	}
	if reloaded := newService(t, store).Get(); reloaded.Audit.RetentionDays != 90 {
		t.Errorf("audit retention after a reload = %d, want 90", reloaded.Audit.RetentionDays)
	}
	for _, days := range []int{0, -1, 3651} {
		_, err := svc.SetAudit(context.Background(), settings.Audit{RetentionDays: days})
		if fields := fieldErrors(t, err); fields["retention_days"] == "" {
			t.Errorf("SetAudit(%d) fields = %v, want a retention_days message", days, fields)
		}
	}
}
