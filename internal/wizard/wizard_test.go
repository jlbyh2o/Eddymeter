package wizard

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/settings/settingstest"
)

func newService(t *testing.T, store *settingstest.Store) *Service {
	t.Helper()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.FixedZone("MDT", -6*3600))
	svc := New(Options{Store: store, Now: func() time.Time { return now }})
	if err := svc.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestInitialState(t *testing.T) {
	st := newService(t, settingstest.NewStore()).State()
	if st.Step != "" || st.Completed() || st.Skipped == nil || len(st.Skipped) != 0 {
		t.Errorf("initial state = %+v", st)
	}
}

func TestProgressAndResume(t *testing.T) {
	ctx := context.Background()
	store := settingstest.NewStore()
	svc := newService(t, store)

	st, err := svc.Progress(ctx, StepInterfaces, []Step{StepDevice})
	if err != nil {
		t.Fatal(err)
	}
	if st.Step != StepInterfaces || !slices.Equal(st.Skipped, []Step{StepDevice}) || st.Completed() {
		t.Errorf("state = %+v", st)
	}

	// A restart resumes where the admin left off.
	resumed := newService(t, store).State()
	if resumed.Step != StepInterfaces || !slices.Equal(resumed.Skipped, []Step{StepDevice}) {
		t.Errorf("resumed state = %+v", resumed)
	}

	// Skipped steps are kept in wizard order without repeats.
	st, err = svc.Progress(ctx, StepDone, []Step{StepInterfaces, StepDevice, StepInterfaces})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(st.Skipped, []Step{StepDevice, StepInterfaces}) {
		t.Errorf("skipped = %v", st.Skipped)
	}
}

func TestProgressRejectsBadInput(t *testing.T) {
	ctx := context.Background()
	svc := newService(t, settingstest.NewStore())
	for _, tc := range []struct {
		step    Step
		skipped []Step
	}{
		{"nowhere", nil},
		{"", nil},
		{StepDone, []Step{StepOrganization}},
		{StepDone, []Step{"nowhere"}},
	} {
		_, err := svc.Progress(ctx, tc.step, tc.skipped)
		if _, ok := errors.AsType[*ValidationError](err); !ok {
			t.Errorf("Progress(%q, %v) error = %v, want a ValidationError", tc.step, tc.skipped, err)
		}
	}
	if st := svc.State(); st.Step != "" {
		t.Errorf("a rejected change was kept: %+v", st)
	}
}

func TestComplete(t *testing.T) {
	ctx := context.Background()
	store := settingstest.NewStore()
	svc := newService(t, store)
	if _, err := svc.Progress(ctx, StepInterfaces, []Step{StepDevice, StepInterfaces}); err != nil {
		t.Fatal(err)
	}
	st, err := svc.Complete(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 6, 1, 18, 0, 0, 0, time.UTC)
	if !st.Completed() || !st.CompletedAt.Equal(want) || st.CompletedAt.Location() != time.UTC ||
		st.Step != StepDone || !slices.Equal(st.Skipped, []Step{StepDevice, StepInterfaces}) {
		t.Errorf("completed state = %+v", st)
	}

	// Going back to a skipped step later keeps setup completed, and
	// completing again keeps the first completion time.
	if st, err = svc.Progress(ctx, StepDevice, nil); err != nil || !st.Completed() {
		t.Fatalf("state = %+v, %v", st, err)
	}
	svc.now = func() time.Time { return want.Add(time.Hour) }
	if st, err = svc.Complete(ctx); err != nil || !st.CompletedAt.Equal(want) || len(st.Skipped) != 0 {
		t.Errorf("state = %+v, %v", st, err)
	}
	if got := newService(t, store).State(); !got.Completed() || got.Step != StepDone {
		t.Errorf("reloaded state = %+v", got)
	}
}

func TestSaveFailureKeepsState(t *testing.T) {
	ctx := context.Background()
	store := settingstest.NewStore()
	svc := newService(t, store)
	store.FailSaves(true)
	if _, err := svc.Complete(ctx); err == nil {
		t.Fatal("Complete succeeded although saving failed")
	}
	if svc.State().Completed() {
		t.Error("the state changed although saving failed")
	}
}

func TestLoadIgnoresBadState(t *testing.T) {
	for _, raw := range []string{
		`"not an object"`,
		`{"step":"nowhere","skipped":["organization","device","bogus"]}`,
	} {
		store := settingstest.NewStore()
		store.Set(SettingKey, raw)
		st := newService(t, store).State()
		if st.Step != "" || st.Completed() {
			t.Errorf("%s: state = %+v", raw, st)
		}
		if len(st.Skipped) > 1 || (len(st.Skipped) == 1 && st.Skipped[0] != StepDevice) {
			t.Errorf("%s: skipped = %v", raw, st.Skipped)
		}
	}
}

func TestCompleteExistingInstall(t *testing.T) {
	ctx := context.Background()

	// A new install has no accounts: the wizard runs.
	svc := newService(t, settingstest.NewStore())
	if done, err := svc.CompleteExistingInstall(ctx, false); err != nil || done || svc.State().Completed() {
		t.Errorf("new install: done %v, err %v, state %+v", done, err, svc.State())
	}

	// An install that had accounts before the wizard existed is done.
	store := settingstest.NewStore()
	svc = newService(t, store)
	if done, err := svc.CompleteExistingInstall(ctx, true); err != nil || !done || !svc.State().Completed() {
		t.Errorf("existing install: done %v, err %v, state %+v", done, err, svc.State())
	}
	if !newService(t, store).State().Completed() {
		t.Error("the completion was not saved")
	}

	// An install in the middle of the wizard stays there.
	store = settingstest.NewStore()
	svc = newService(t, store)
	if _, err := svc.Progress(ctx, StepCollection, nil); err != nil {
		t.Fatal(err)
	}
	svc = newService(t, store)
	if done, err := svc.CompleteExistingInstall(ctx, true); err != nil || done || svc.State().Completed() {
		t.Errorf("wizard in progress: done %v, err %v, state %+v", done, err, svc.State())
	}
}
