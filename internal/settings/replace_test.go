package settings_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/settings"
	"github.com/jlbyh2o/Flowalyzer/internal/settings/settingstest"
)

func TestValidate(t *testing.T) {
	st := settings.Defaults()
	st.Organization.Name = "  Example  "
	st.Collection.ListenAddrs = []string{"0.0.0.0:2055"}
	got, err := settings.Validate(st)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if got.Organization.Name != "Example" || got.Collection.ListenAddrs[0] != ":2055" {
		t.Errorf("Validate = %+v", got)
	}

	st.Retention.FlowDays = 0
	st.Organization.TimeZone = "Nowhere/Special"
	fields := fieldErrors(t, func() error { _, err := settings.Validate(st); return err }())
	if fields["flow_days"] == "" || fields["time_zone"] == "" {
		t.Errorf("fields = %v", fields)
	}
}

func TestReplace(t *testing.T) {
	ctx := context.Background()
	store := settingstest.NewStore()
	svc := newService(t, store)
	var applied []settings.Settings
	svc.AddApplier(func(_ context.Context, _, next settings.Settings) error {
		applied = append(applied, next)
		return nil
	})
	var notified int
	svc.Subscribe(func(_, _ settings.Settings) { notified++ })

	next := settings.Defaults()
	next.Organization = settings.Organization{Name: "Restored", TimeZone: "Europe/Berlin"}
	next.Audit.RetentionDays = 60

	// A failed save undoes the applied change and keeps the old settings.
	_, err := svc.Replace(ctx, next, func(context.Context, map[string]json.RawMessage) error {
		return errors.New("commit failed")
	})
	if err == nil || svc.Get().Organization.Name != "" || len(applied) != 2 || applied[1].Organization.Name != "" {
		t.Fatalf("failed Replace: err %v, settings %+v, applied %d", err, svc.Get(), len(applied))
	}

	var saved map[string]json.RawMessage
	got, err := svc.Replace(ctx, next, func(_ context.Context, values map[string]json.RawMessage) error {
		saved = values
		return nil
	})
	if err != nil || got.Organization.Name != "Restored" || svc.Get().Audit.RetentionDays != 60 || notified != 1 {
		t.Fatalf("Replace = %+v, %v (notified %d)", got, err, notified)
	}
	if string(saved[settings.KeyOrganizationName]) != `"Restored"` || len(saved) < 10 {
		t.Errorf("saved values = %v", saved)
	}
	if len(store.Values()) != 0 {
		t.Error("Replace saved through the store instead of save")
	}

	// save is called even if nothing changed, so a restore always commits.
	called := false
	if _, err := svc.Replace(ctx, next, func(context.Context, map[string]json.RawMessage) error {
		called = true
		return nil
	}); err != nil || !called {
		t.Errorf("Replace without changes: %v, save called %v", err, called)
	}

	bad := next
	bad.Retention.HourlyDays = 1
	if _, err := svc.Replace(ctx, bad, func(context.Context, map[string]json.RawMessage) error {
		t.Error("save called for invalid settings")
		return nil
	}); err == nil {
		t.Error("Replace accepted invalid settings")
	}
}
