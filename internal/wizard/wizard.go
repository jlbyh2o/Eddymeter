// Package wizard keeps track of the first-run setup wizard: which step the
// first admin is on, which optional steps they skipped, and whether setup
// is finished. It also runs the wizard's system check.
//
// The state is stored as one JSON value in PostgreSQL's settings table, so a
// reload or a restart resumes the wizard where the admin left off.
//
// Until setup is finished, the web UI sends signed-in admins to the wizard.
// The API itself does not depend on the wizard: everything it configures
// can also be changed later on the Settings, Devices, and device pages.
package wizard

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/settings"
)

// Step identifies a wizard step.
type Step string

// The wizard's steps, in order.
const (
	StepWelcome       Step = "welcome"
	StepAdmin         Step = "admin"
	StepOrganization  Step = "organization"
	StepCollection    Step = "collection"
	StepReferenceData Step = "reference-data"
	StepDevice        Step = "device"
	StepInterfaces    Step = "interfaces"
	StepDone          Step = "done"
)

// Steps lists every step in order.
var Steps = []Step{
	StepWelcome, StepAdmin, StepOrganization, StepCollection,
	StepReferenceData, StepDevice, StepInterfaces, StepDone,
}

// SkippableSteps are the steps an admin may skip: they need a router that
// sends flows, which may not be ready yet.
var SkippableSteps = []Step{StepDevice, StepInterfaces}

// Valid reports whether s is a known step.
func (s Step) Valid() bool { return slices.Contains(Steps, s) }

// Skippable reports whether s may be skipped.
func (s Step) Skippable() bool { return slices.Contains(SkippableSteps, s) }

// State is the wizard's saved state.
type State struct {
	// Step is the step the admin was last on. Empty until the first admin
	// moves past the account step.
	Step Step `json:"step"`
	// Skipped lists the optional steps the admin skipped and has not
	// completed since, in wizard order. While any remain after setup is
	// completed, the web UI offers to finish them.
	Skipped []Step `json:"skipped"`
	// CompletedAt is when the admin finished the wizard, or nil if they
	// have not yet.
	CompletedAt *time.Time `json:"completed_at"`
}

// Completed reports whether the wizard has been finished.
func (s State) Completed() bool { return s.CompletedAt != nil }

func (s State) clone() State {
	s.Skipped = slices.Clone(s.Skipped)
	if s.CompletedAt != nil {
		t := *s.CompletedAt
		s.CompletedAt = &t
	}
	return s
}

// SettingKey is the settings table key the state is stored under.
const SettingKey = "setup_wizard"

// ValidationError reports invalid input, with a message meant for the
// user.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

// Options configures a Service.
type Options struct {
	// Store keeps the state; it is shared with the settings.
	Store settings.Store
	// Now returns the current time; it defaults to time.Now.
	Now func() time.Time
}

// Service holds the wizard state. It is safe for concurrent use.
type Service struct {
	store settings.Store
	now   func() time.Time

	mu    sync.Mutex
	state State
	// saved is whether any state has been saved, now or by an earlier run.
	saved bool
}

// New returns a Service. Call Load to read the saved state.
func New(opts Options) *Service {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Service{store: opts.Store, now: opts.Now, state: State{Skipped: []Step{}}}
}

// Load reads the saved state. A value that can't be decoded is replaced by
// the initial state, which restarts the wizard at its first signed-in step
// rather than failing startup.
func (s *Service) Load(ctx context.Context) error {
	values, err := s.store.Load(ctx, []string{SettingKey})
	if err != nil {
		return fmt.Errorf("load setup wizard state: %w", err)
	}
	st := State{}
	raw, saved := values[SettingKey]
	if saved {
		if err := json.Unmarshal(raw, &st); err != nil {
			st = State{}
		}
	}
	st = normalize(st)
	s.mu.Lock()
	s.state = st
	s.saved = saved
	s.mu.Unlock()
	return nil
}

// CompleteExistingInstall marks setup as finished on an install that was set
// up before the wizard existed: one with accounts but no saved wizard state.
// Call it at startup, after Load, with whether any account exists. It
// reports whether it marked setup as finished.
func (s *Service) CompleteExistingInstall(ctx context.Context, accountsExist bool) (bool, error) {
	s.mu.Lock()
	upgrade := accountsExist && !s.saved
	s.mu.Unlock()
	if !upgrade {
		return false, nil
	}
	if _, err := s.Complete(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// normalize drops unknown steps, so state saved by another version cannot
// send the web UI to a step that does not exist.
func normalize(st State) State {
	if !st.Step.Valid() {
		st.Step = ""
	}
	skipped := make([]Step, 0, len(st.Skipped))
	for _, step := range SkippableSteps {
		if slices.Contains(st.Skipped, step) {
			skipped = append(skipped, step)
		}
	}
	st.Skipped = skipped
	return st
}

// State returns the current state.
func (s *Service) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.clone()
}

// Progress records the step the admin is on and the optional steps they
// have skipped. It does not change whether setup is completed.
func (s *Service) Progress(ctx context.Context, step Step, skipped []Step) (State, error) {
	if !step.Valid() {
		return s.State(), &ValidationError{Message: fmt.Sprintf("%q is not a setup step", step)}
	}
	for _, sk := range skipped {
		if !sk.Skippable() {
			return s.State(), &ValidationError{Message: fmt.Sprintf("the %q step can't be skipped", sk)}
		}
	}
	return s.update(ctx, func(st *State) {
		st.Step = step
		st.Skipped = skipped
	})
}

// Complete marks setup as finished. The step is set to done, and the
// skipped steps stay recorded so the web UI can offer to finish them.
// Completing again keeps the original completion time.
func (s *Service) Complete(ctx context.Context) (State, error) {
	return s.update(ctx, func(st *State) {
		st.Step = StepDone
		if st.CompletedAt == nil {
			t := s.now().UTC()
			st.CompletedAt = &t
		}
	})
}

func (s *Service) update(ctx context.Context, change func(*State)) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.state.clone()
	change(&next)
	next = normalize(next)
	raw, err := json.Marshal(next)
	if err != nil {
		return s.state.clone(), err // Not reached: the state is plain data.
	}
	if err := s.store.Save(ctx, map[string]json.RawMessage{SettingKey: raw}); err != nil {
		return s.state.clone(), fmt.Errorf("save setup wizard state: %w", err)
	}
	s.state = next
	s.saved = true
	return next.clone(), nil
}
