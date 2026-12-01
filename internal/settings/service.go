package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/jlbyh2o/Eddymeter/internal/secrets"
)

// Store persists settings as JSON values by key.
type Store interface {
	// Load returns the stored values of the given keys. Keys that were
	// never saved are missing from the map.
	Load(ctx context.Context, keys []string) (map[string]json.RawMessage, error)
	// Save stores the values, all or none.
	Save(ctx context.Context, values map[string]json.RawMessage) error
}

// Applier makes a settings change take effect in a running component. It
// is called with the settings before and after the change, before the
// change is saved, and should do nothing if the settings it uses did not
// change. If it returns an error the change is rejected: appliers that
// already ran are called again with old and new swapped, to undo their
// part, and the error is returned to the caller. An Applier can return a
// *ValidationError to blame a field, such as a port that is in use.
//
// When an Applier is called to undo a change, Undoing(ctx) is true. It
// should then restore the old settings as far as it can rather than fail,
// since they are the ones that stay saved.
type Applier func(ctx context.Context, old, next Settings) error

// undoingKey marks the context of an Applier called to undo a change.
type undoingKey struct{}

// Undoing reports whether an Applier is being called to undo a change that
// was rejected, such as one that could not be saved.
func Undoing(ctx context.Context) bool {
	undoing, _ := ctx.Value(undoingKey{}).(bool)
	return undoing
}

// ApplyError reports a change that could not be applied for a reason other
// than invalid input, such as a database error.
type ApplyError struct{ Err error }

func (e *ApplyError) Error() string { return "could not apply the change: " + e.Err.Error() }

func (e *ApplyError) Unwrap() error { return e.Err }

// Options configures a Service.
type Options struct {
	Store Store
	// Secrets encrypts secret settings, such as a MaxMind license key. If
	// it is nil, secrets can't be saved and saved ones are ignored.
	Secrets *secrets.Box
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

// Service caches the settings and applies and saves changes. It is safe for
// concurrent use.
type Service struct {
	store Store
	box   *secrets.Box
	log   *slog.Logger

	// updateMu serializes changes, including applying and notifying.
	updateMu    sync.Mutex
	appliers    []Applier
	subscribers map[int]func(old, next Settings)
	nextSub     int

	mu  sync.RWMutex
	cur Settings
}

// New returns a Service with the default settings. Call Load to read the
// saved ones.
func New(opts Options) *Service {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Service{
		store:       opts.Store,
		box:         opts.Secrets,
		log:         opts.Logger.With(slog.String("component", "settings")),
		subscribers: map[int]func(old, next Settings){},
		cur:         Defaults(),
	}
}

// Load reads the saved settings. A saved value that is no longer valid, for
// example a retention above a lowered maximum, is logged and replaced by
// its default.
func (s *Service) Load(ctx context.Context) error {
	keys := make([]string, len(allFields))
	for i, f := range allFields {
		keys[i] = f.key
	}
	values, err := s.store.Load(ctx, keys)
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}

	loaded := Defaults()
	for _, f := range allFields {
		raw, ok := values[f.key]
		if !ok {
			continue
		}
		candidate := loaded.Clone()
		err := s.decode(f, raw, &candidate)
		msg := ""
		if err == nil {
			msg = f.normalize(&candidate)
		} else {
			msg = err.Error()
		}
		if msg != "" && err == nil && f.repair != nil && f.repair(&candidate) {
			if f.normalize(&candidate) == "" {
				s.log.Warn("a saved setting is out of range; using the closest allowed value",
					slog.String("key", f.key), slog.String("problem", msg))
				loaded = candidate
				continue
			}
		}
		if msg != "" {
			s.log.Warn("ignoring an invalid saved setting; using its default",
				slog.String("key", f.key), slog.String("problem", msg))
			continue
		}
		loaded = candidate
	}
	// The default sFlow port may be saved as a NetFlow and IPFIX port.
	if loaded.Collection.dropSFlowConflicts() {
		s.log.Info("an sFlow port is also a NetFlow and IPFIX port, which accepts sFlow too; listening on it once")
	}

	s.mu.Lock()
	s.cur = loaded
	s.mu.Unlock()
	return nil
}

// Get returns the current settings.
func (s *Service) Get() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cur.Clone()
}

// AddApplier registers a function that applies changes to a running
// component. Appliers run in the order they were added.
func (s *Service) AddApplier(fn Applier) {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	s.appliers = append(s.appliers, fn)
}

// Subscribe registers fn to be called after each saved change, with the
// settings before and after it. Calls are made one at a time, in order, and
// must return quickly; fn must not change settings. Call the returned
// function to unsubscribe.
func (s *Service) Subscribe(fn func(old, next Settings)) (unsubscribe func()) {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	id := s.nextSub
	s.nextSub++
	s.subscribers[id] = fn
	return func() {
		s.updateMu.Lock()
		defer s.updateMu.Unlock()
		delete(s.subscribers, id)
	}
}

// SetOrganization changes the organization section.
func (s *Service) SetOrganization(ctx context.Context, o Organization) (Settings, error) {
	return s.update(ctx, organizationFields, func(st *Settings) { st.Organization = o })
}

// SetRetention changes the retention section. A zero (or omitted)
// HourlyDays keeps the current hourly retention, raised to FlowDays if that
// is longer, so clients that only know about flow retention keep working.
func (s *Service) SetRetention(ctx context.Context, r Retention) (Settings, error) {
	return s.update(ctx, retentionFields, func(st *Settings) {
		if r.HourlyDays == 0 {
			r.HourlyDays = max(st.Retention.HourlyDays, r.FlowDays)
		}
		st.Retention = r
	})
}

// SetCollection changes the flow collection section. A nil
// SFlowListenAddrs keeps the current sFlow addresses, so API clients that
// predate that setting don't close the sFlow port; an empty, non-nil list
// closes it.
func (s *Service) SetCollection(ctx context.Context, c Collection) (Settings, error) {
	return s.update(ctx, collectionFields, func(st *Settings) {
		if c.SFlowListenAddrs == nil {
			c.SFlowListenAddrs = st.Collection.SFlowListenAddrs
		}
		st.Collection = c
	})
}

// SetReferenceData changes the reference data section. An empty account ID,
// license key, or token of the selected source keeps the saved one, so
// clients never need to know the secrets to change other settings. The
// credentials of the other sources are deleted, so choosing another source
// is how they are removed.
func (s *Service) SetReferenceData(ctx context.Context, r ReferenceData) (Settings, error) {
	return s.update(ctx, referenceDataFields, func(st *Settings) {
		st.ReferenceData = r.withSaved(st.ReferenceData)
	})
}

// ReferenceDataFor returns the reference data settings that
// SetReferenceData would save for r, without saving them: empty
// credentials are filled in from the saved ones, and the values are
// checked. It is for testing credentials before saving them.
func (s *Service) ReferenceDataFor(r ReferenceData) (ReferenceData, error) {
	next := s.Get()
	next.ReferenceData = r.withSaved(next.ReferenceData)
	if err := normalizeFields(&next, referenceDataFields); err != nil {
		return ReferenceData{}, err
	}
	return next.ReferenceData, nil
}

// withSaved returns r with the empty credentials of its source taken from
// saved, and without the other sources' credentials.
func (r ReferenceData) withSaved(saved ReferenceData) ReferenceData {
	keep := func(v *string, old string) {
		if strings.TrimSpace(*v) == "" {
			*v = old
		}
	}
	switch strings.TrimSpace(r.GeoSource) {
	case GeoSourceMaxMind:
		keep(&r.MaxMindAccountID, saved.MaxMindAccountID)
		keep(&r.MaxMindLicenseKey, saved.MaxMindLicenseKey)
		r.IPinfoToken, r.IP2LocationToken = "", ""
	case GeoSourceIPinfo:
		keep(&r.IPinfoToken, saved.IPinfoToken)
		r.MaxMindAccountID, r.MaxMindLicenseKey, r.IP2LocationToken = "", "", ""
	case GeoSourceIP2Location:
		keep(&r.IP2LocationToken, saved.IP2LocationToken)
		r.MaxMindAccountID, r.MaxMindLicenseKey, r.IPinfoToken = "", "", ""
	default:
		r.MaxMindAccountID, r.MaxMindLicenseKey, r.IPinfoToken, r.IP2LocationToken = "", "", "", ""
	}
	return r
}

// SetExport changes the export section.
func (s *Service) SetExport(ctx context.Context, e Export) (Settings, error) {
	return s.update(ctx, exportFields, func(st *Settings) { st.Export = e })
}

// SetUpdates changes the update check section.
func (s *Service) SetUpdates(ctx context.Context, u Updates) (Settings, error) {
	return s.update(ctx, updatesFields, func(st *Settings) { st.Updates = u })
}

// SetAudit changes the audit log section.
func (s *Service) SetAudit(ctx context.Context, a Audit) (Settings, error) {
	return s.update(ctx, auditFields, func(st *Settings) { st.Audit = a })
}

// Replace validates every section of next, applies it, and saves it by
// calling save with the stored form of every setting, keyed by settings
// table key. It is for restoring a configuration backup: save writes the
// values in the restore's transaction and commits it, so the settings are
// saved with everything else or not at all. If save fails, the change is
// undone in the running components. Unlike the Set methods, save is called
// even if nothing changed.
func (s *Service) Replace(ctx context.Context, next Settings,
	save func(ctx context.Context, values map[string]json.RawMessage) error,
) (Settings, error) {
	return s.change(ctx, allFields, func(st *Settings) { *st = next.Clone() }, true, save)
}

// Validate checks every section of st and returns it normalized, as Replace
// would save it. Errors are *ValidationError.
func Validate(st Settings) (Settings, error) {
	st = st.Clone()
	if err := normalizeFields(&st, allFields); err != nil {
		return st, err
	}
	return st, nil
}

// update validates a change to one section, applies it, saves it, and
// notifies subscribers. It returns the resulting settings.
func (s *Service) update(ctx context.Context, fields []field, change func(*Settings)) (Settings, error) {
	return s.change(ctx, fields, change, false, s.store.Save)
}

// change is update with the function that saves the values, which is
// called even if nothing changed if always is true.
func (s *Service) change(ctx context.Context, fields []field, change func(*Settings), always bool,
	save func(ctx context.Context, values map[string]json.RawMessage) error,
) (Settings, error) {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()

	old := s.Get()
	next := old.Clone()
	change(&next)
	if err := normalizeFields(&next, fields); err != nil {
		return old, err
	}
	if next.Equal(old) && !always {
		return old, nil
	}

	for i, apply := range s.appliers {
		if err := apply(ctx, old, next); err != nil {
			s.undo(ctx, s.appliers[:i], old, next)
			if _, ok := errors.AsType[*ValidationError](err); ok {
				return old, err
			}
			return old, &ApplyError{Err: err}
		}
	}

	values := make(map[string]json.RawMessage, len(fields))
	for _, f := range fields {
		raw, err := s.encode(f, &next)
		if err != nil {
			s.undo(ctx, s.appliers, old, next)
			return old, err
		}
		values[f.key] = raw
	}
	if err := save(ctx, values); err != nil {
		s.undo(ctx, s.appliers, old, next)
		return old, fmt.Errorf("save settings: %w", err)
	}

	s.mu.Lock()
	s.cur = next.Clone()
	s.mu.Unlock()
	for _, fn := range s.subscribers {
		fn(old.Clone(), next.Clone())
	}
	return next, nil
}

// undo reverts the appliers that already applied a change, newest first.
func (s *Service) undo(ctx context.Context, applied []Applier, old, next Settings) {
	ctx = context.WithValue(context.WithoutCancel(ctx), undoingKey{}, true)
	for i := len(applied) - 1; i >= 0; i-- {
		if err := applied[i](ctx, next, old); err != nil {
			s.log.Error("could not undo part of a failed settings change", slog.Any("error", err))
		}
	}
}

// sealedValue is how a secret setting is stored: encrypted, and bound to
// its key so it can't be copied to another one.
type sealedValue struct {
	Sealed []byte `json:"sealed"`
}

// encode returns the stored form of a field of st.
func (s *Service) encode(f field, st *Settings) (json.RawMessage, error) {
	if !f.secret {
		return json.Marshal(f.ptr(st))
	}
	plain := *f.ptr(st).(*string)
	if plain == "" {
		return json.Marshal("")
	}
	if s.box == nil {
		return nil, fmt.Errorf("save setting %s: no encryption key for secrets", f.key)
	}
	sealed, err := s.box.Seal([]byte(plain), secretLabel(f.key))
	if err != nil {
		return nil, fmt.Errorf("save setting %s: %w", f.key, err)
	}
	return json.Marshal(sealedValue{Sealed: sealed})
}

// decode reads the stored form of a field into st.
func (s *Service) decode(f field, raw json.RawMessage, st *Settings) error {
	if !f.secret {
		return json.Unmarshal(raw, f.ptr(st))
	}
	var empty string
	if json.Unmarshal(raw, &empty) == nil && empty == "" {
		*f.ptr(st).(*string) = ""
		return nil
	}
	var v sealedValue
	if err := json.Unmarshal(raw, &v); err != nil || len(v.Sealed) == 0 {
		return errors.New("not an encrypted value")
	}
	if s.box == nil {
		return errors.New("no encryption key for secrets")
	}
	plain, err := s.box.Open(v.Sealed, secretLabel(f.key))
	if err != nil {
		return fmt.Errorf("decrypt: %w", err)
	}
	*f.ptr(st).(*string) = string(plain)
	return nil
}

// secretLabel is the associated data a secret setting is sealed with.
func secretLabel(key string) []byte {
	return []byte("setting:" + key)
}
