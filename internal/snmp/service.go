package snmp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/interfaces"
	"github.com/jlbyh2o/Eddymeter/internal/secrets"
)

// Default Options values.
const (
	// DefaultInterval is how often each device is polled. Interface names
	// rarely change.
	DefaultInterval = 15 * time.Minute
	// DefaultConcurrency is how many devices are polled at once.
	DefaultConcurrency = 4
	// pollTimeout bounds one device's poll, however many requests it takes.
	pollTimeout = time.Minute
	// checkInterval is how often Run looks for devices that are due.
	checkInterval = time.Minute
)

// DeviceSource looks up devices. *devices.Service implements it.
type DeviceSource interface {
	Get(ctx context.Context, id uint32) (devices.View, error)
}

// InterfaceSink stores what polls find. *interfaces.Service implements it.
type InterfaceSink interface {
	ApplySNMP(ctx context.Context, deviceID uint32, found []interfaces.SNMPData) error
}

// Options configures a Service. Zero fields take their defaults, except
// those marked required.
type Options struct {
	// Store, Box, Devices, and Interfaces are required. Box encrypts the
	// community and keys in the store.
	Store      Store
	Box        *secrets.Box
	Devices    DeviceSource
	Interfaces InterfaceSink
	// Poll polls a device. The default is Poll.
	Poll PollFunc
	// PollOptions sets the timeout and retries of each request. The
	// defaults are DefaultTimeout and DefaultRetries; a negative Retries
	// means none.
	PollOptions PollOptions
	// Interval is how often each device is polled. The default is
	// DefaultInterval.
	Interval time.Duration
	// Concurrency is how many devices are polled at once. The default is
	// DefaultConcurrency.
	Concurrency int
	// Logger receives poll failures. The default is slog.Default().
	Logger *slog.Logger
	// Now returns the current time. The default is time.Now.
	Now func() time.Time
}

// Service manages devices' SNMP settings and polls them. It is safe for
// concurrent use. Run it in the background to poll periodically.
type Service struct {
	store       Store
	box         *secrets.Box
	devices     DeviceSource
	interfaces  InterfaceSink
	poll        PollFunc
	pollOptions PollOptions
	interval    time.Duration
	concurrency int
	log         *slog.Logger
	now         func() time.Time

	// soon holds devices to poll at the next round, whatever their last
	// poll; wake starts that round.
	mu   sync.Mutex
	soon map[uint32]bool
	wake chan struct{}
}

// New returns a Service.
func New(opts Options) *Service {
	if opts.Poll == nil {
		opts.Poll = Poll
	}
	if opts.PollOptions.Timeout <= 0 {
		opts.PollOptions.Timeout = DefaultTimeout
	}
	if opts.PollOptions.Retries == 0 {
		opts.PollOptions.Retries = DefaultRetries
	}
	if opts.Interval <= 0 {
		opts.Interval = DefaultInterval
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = DefaultConcurrency
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Service{
		store:       opts.Store,
		box:         opts.Box,
		devices:     opts.Devices,
		interfaces:  opts.Interfaces,
		poll:        opts.Poll,
		pollOptions: opts.PollOptions,
		interval:    opts.Interval,
		concurrency: opts.Concurrency,
		log:         opts.Logger.With(slog.String("component", "snmp")),
		now:         opts.Now,
		soon:        map[uint32]bool{},
		wake:        make(chan struct{}, 1),
	}
}

// Interval returns how often each device is polled.
func (s *Service) Interval() time.Duration { return s.interval }

// View is a device's SNMP settings as shown to users: secrets are never
// included, only whether they are set.
type View struct {
	// Configured is false for a device without SNMP settings; the other
	// fields are then zero.
	Configured    bool
	Enabled       bool
	Port          uint16
	Target        netip.Addr
	Version       Version
	SecurityLevel SecurityLevel
	Username      string
	AuthProtocol  AuthProtocol
	PrivProtocol  PrivProtocol
	HasCommunity  bool
	HasAuthKey    bool
	HasPrivKey    bool
	Status        Status
	// NextPoll is when the device is next due; zero when polling is off.
	NextPoll  time.Time
	UpdatedAt time.Time
}

func (s *Service) view(st Stored) View {
	v := View{
		Configured: true, Enabled: st.Enabled, Port: st.Port, Target: st.Target,
		Version: st.Version, SecurityLevel: st.SecurityLevel, Username: st.Username,
		AuthProtocol: st.AuthProtocol, PrivProtocol: st.PrivProtocol,
		HasCommunity: st.Community != nil, HasAuthKey: st.AuthKey != nil, HasPrivKey: st.PrivKey != nil,
		Status: st.Status, UpdatedAt: st.UpdatedAt,
	}
	if st.Enabled {
		v.NextPoll = s.now().UTC()
		if !st.Status.LastPoll.IsZero() && !st.Status.LastPoll.Before(st.UpdatedAt) {
			v.NextPoll = st.Status.LastPoll.Add(s.interval)
		}
	}
	return v
}

// Get returns a device's SNMP settings. A device without settings gets a
// View with Configured false.
func (s *Service) Get(ctx context.Context, deviceID uint32) (View, error) {
	if _, err := s.devices.Get(ctx, deviceID); err != nil {
		return View{}, err
	}
	st, err := s.store.Get(ctx, deviceID)
	if errors.Is(err, ErrNotConfigured) {
		return View{}, nil
	}
	if err != nil {
		return View{}, err
	}
	return s.view(st), nil
}

// Save stores a device's SNMP settings. An empty community or key keeps
// the stored one, so admins don't have to enter secrets again to change
// other settings. The vendor detected by earlier polls is cleared. If
// polling is enabled, the device is polled right away.
func (s *Service) Save(ctx context.Context, deviceID uint32, in Settings) (View, error) {
	if _, err := s.devices.Get(ctx, deviceID); err != nil {
		return View{}, err
	}
	settings, err := s.complete(ctx, deviceID, in)
	if err != nil {
		return View{}, err
	}
	st := Stored{
		DeviceID: deviceID, Enabled: settings.Enabled, Port: settings.Port, Target: settings.Target,
		Version: settings.Version, SecurityLevel: settings.SecurityLevel, Username: settings.Username,
		AuthProtocol: settings.AuthProtocol, PrivProtocol: settings.PrivProtocol,
		UpdatedAt: s.now().UTC().Truncate(time.Microsecond),
	}
	for _, f := range []struct {
		name  string
		value string
		out   *[]byte
	}{
		{"community", settings.Community, &st.Community},
		{"auth_key", settings.AuthKey, &st.AuthKey},
		{"priv_key", settings.PrivKey, &st.PrivKey},
	} {
		if f.value == "" {
			continue
		}
		if *f.out, err = s.box.Seal([]byte(f.value), label(deviceID, f.name)); err != nil {
			return View{}, err
		}
	}
	if err := s.store.Save(ctx, st); err != nil {
		if errors.Is(err, ErrNoDevice) {
			return View{}, devices.ErrNotFound
		}
		return View{}, err
	}
	if st.Enabled {
		s.PollSoon(deviceID)
	}
	saved, err := s.store.Get(ctx, deviceID)
	if err != nil {
		return View{}, err
	}
	return s.view(saved), nil
}

// Delete removes a device's SNMP settings and stops polling it. Names
// already read from the device stay.
func (s *Service) Delete(ctx context.Context, deviceID uint32) error {
	if _, err := s.devices.Get(ctx, deviceID); err != nil {
		return err
	}
	return s.store.Delete(ctx, deviceID)
}

// Test polls a device once with settings that need not be saved, and
// returns what it read. As with Save, an empty community or key means the
// stored one. Nothing is stored. A failed poll returns a *PollError whose
// message says what to check.
func (s *Service) Test(ctx context.Context, deviceID uint32, in Settings) (Result, error) {
	dev, err := s.devices.Get(ctx, deviceID)
	if err != nil {
		return Result{}, err
	}
	settings, err := s.complete(ctx, deviceID, in)
	if err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	return s.poll(ctx, target(settings, dev.Addr), s.pollOptions)
}

// complete fills empty secrets in from the stored settings and normalizes
// the result.
//
// A stored secret is reused only for the address it was saved for (and,
// for SNMPv3, the same user), so that changing the address can't make the
// server send a stored community or key to another host. Only the secrets
// the version and security level use are decrypted.
func (s *Service) complete(ctx context.Context, deviceID uint32, in Settings) (Settings, error) {
	stored, err := s.store.Get(ctx, deviceID)
	switch {
	case errors.Is(err, ErrNotConfigured):
		return in.Normalize()
	case err != nil:
		return Settings{}, err
	}
	v3 := in.Version == V3
	uses := map[string]bool{
		"community": in.Version == V2c,
		"auth_key":  v3 && (in.SecurityLevel == AuthNoPriv || in.SecurityLevel == AuthPriv),
		"priv_key":  v3 && in.SecurityLevel == AuthPriv,
	}
	sameTarget := normalTarget(in.Target) == normalTarget(stored.Target) &&
		(!v3 || strings.TrimSpace(in.Username) == stored.Username)
	for _, f := range []struct {
		name   string
		sealed []byte
		value  *string
	}{
		{"community", stored.Community, &in.Community},
		{"auth_key", stored.AuthKey, &in.AuthKey},
		{"priv_key", stored.PrivKey, &in.PrivKey},
	} {
		if *f.value != "" || !uses[f.name] || f.sealed == nil {
			continue
		}
		if !sameTarget {
			return Settings{}, &ValidationError{Message: "enter the community or keys again: " +
				"stored credentials are only used with the address and user they were saved with"}
		}
		plain, err := s.box.Open(f.sealed, label(deviceID, f.name))
		if err != nil {
			return Settings{}, &ValidationError{Message: errUndecryptable.Error()}
		}
		*f.value = string(plain)
	}
	return in.Normalize()
}

// normalTarget returns a target address as it is stored.
func normalTarget(a netip.Addr) netip.Addr {
	if !a.IsValid() {
		return a
	}
	return a.Unmap().WithZone("")
}

// errUndecryptable explains stored secrets that can't be decrypted.
var errUndecryptable = errors.New("the stored SNMP credentials can't be decrypted with this server's " +
	"encryption key (was it replaced?); enter the community or keys again")

// open decrypts stored credentials.
func (s *Service) open(st Stored) (Credentials, error) {
	c := Credentials{
		Version: st.Version, SecurityLevel: st.SecurityLevel, Username: st.Username,
		AuthProtocol: st.AuthProtocol, PrivProtocol: st.PrivProtocol,
	}
	for _, f := range []struct {
		name   string
		sealed []byte
		out    *string
	}{
		{"community", st.Community, &c.Community},
		{"auth_key", st.AuthKey, &c.AuthKey},
		{"priv_key", st.PrivKey, &c.PrivKey},
	} {
		if f.sealed == nil {
			continue
		}
		plain, err := s.box.Open(f.sealed, label(st.DeviceID, f.name))
		if err != nil {
			return Credentials{}, errUndecryptable
		}
		*f.out = string(plain)
	}
	return c, nil
}

// label is the associated data a secret is sealed with, so it can't be
// decrypted as another device's secret or as another field.
func label(deviceID uint32, field string) []byte {
	return []byte("snmp:" + strconv.FormatUint(uint64(deviceID), 10) + ":" + field)
}

// SecretLabel returns the associated data a device's SNMP secret is sealed
// with (see secrets.Box), for configuration backups, which decrypt and
// restore the secrets. field is "community", "auth_key", or "priv_key".
func SecretLabel(deviceID uint32, field string) []byte { return label(deviceID, field) }

func target(settings Settings, deviceAddr netip.Addr) Target {
	addr := settings.Target
	if !addr.IsValid() {
		addr = deviceAddr
	}
	return Target{Addr: addr, Port: settings.Port, Credentials: settings.Credentials}
}

// PollSoon makes Run poll a device at its next round, which starts right
// away, rather than when the device is due.
func (s *Service) PollSoon(deviceID uint32) {
	s.mu.Lock()
	s.soon[deviceID] = true
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run polls every device that is due, about once a minute and right after
// PollSoon, until ctx is canceled.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(min(checkInterval, s.interval))
	defer ticker.Stop()
	for {
		if err := s.PollDue(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("could not check which devices to poll over SNMP", slog.Any("error", err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

// PollDue polls the devices that are due, a few at a time, and returns when
// they are done: approved devices with polling enabled, whose last poll was
// an interval ago or before their settings were saved, and those passed to
// PollSoon. Run calls it; it is exported for tests and tools.
func (s *Service) PollDue(ctx context.Context) error {
	list, err := s.store.List(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	soon := s.soon
	s.soon = map[uint32]bool{}
	s.mu.Unlock()

	now := s.now()
	sem := make(chan struct{}, s.concurrency)
	var wg sync.WaitGroup
	for _, st := range list {
		last := st.Status.LastPoll
		due := last.IsZero() || last.Before(st.UpdatedAt) || !now.Before(last.Add(s.interval))
		if !st.Enabled || !due && !soon[st.DeviceID] {
			continue
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return ctx.Err()
		}
		wg.Go(func() {
			defer func() { <-sem }()
			s.pollDevice(ctx, st)
		})
	}
	wg.Wait()
	return nil
}

// pollDevice polls one device and records the outcome.
func (s *Service) pollDevice(ctx context.Context, st Stored) {
	dev, err := s.devices.Get(ctx, st.DeviceID)
	switch {
	case errors.Is(err, devices.ErrNotFound):
		return
	case err != nil:
		s.log.Error("could not look up a device to poll over SNMP",
			slog.Uint64("device_id", uint64(st.DeviceID)), slog.Any("error", err))
		return
	case dev.Status != devices.StatusApproved:
		// Only approved devices have interfaces.
		return
	}

	status := Status{LastSuccess: st.Status.LastSuccess, Interfaces: st.Status.Interfaces, System: st.Status.System}
	found, err := s.pollStored(ctx, st, dev.Addr)
	if err == nil {
		err = s.interfaces.ApplySNMP(ctx, st.DeviceID, interfaceData(found.Interfaces))
		if err != nil {
			s.log.Error("could not save interfaces found over SNMP",
				slog.Uint64("device_id", uint64(st.DeviceID)), slog.Any("error", err))
			err = errors.New("the interfaces were read but could not be saved; see the server log")
		}
	}
	status.LastPoll = s.now().UTC()
	if err != nil {
		if ctx.Err() != nil {
			return // shutting down
		}
		status.LastError = err.Error()
		if st.Status.LastError == "" {
			s.log.Warn("SNMP poll failed", slog.Uint64("device_id", uint64(st.DeviceID)),
				slog.String("device", dev.Name), slog.String("error", status.LastError))
		}
	} else {
		status.LastSuccess, status.Interfaces = status.LastPoll, len(found.Interfaces)
		if found.System != (System{}) {
			status.System = found.System
		}
		if st.Status.LastError != "" {
			s.log.Info("SNMP poll succeeded again", slog.Uint64("device_id", uint64(st.DeviceID)),
				slog.String("device", dev.Name))
		}
	}
	if err := s.store.SaveStatus(context.WithoutCancel(ctx), st.DeviceID, st.UpdatedAt, status); err != nil {
		s.log.Error("could not save an SNMP poll result",
			slog.Uint64("device_id", uint64(st.DeviceID)), slog.Any("error", err))
	}
}

func (s *Service) pollStored(ctx context.Context, st Stored, deviceAddr netip.Addr) (Result, error) {
	creds, err := s.open(st)
	if err != nil {
		return Result{}, err
	}
	settings := Settings{Enabled: st.Enabled, Port: st.Port, Target: st.Target, Credentials: creds}
	ctx, cancel := context.WithTimeout(ctx, pollTimeout)
	defer cancel()
	found, err := s.poll(ctx, target(settings, deviceAddr), s.pollOptions)
	if err != nil {
		if _, ok := errors.AsType[*PollError](err); !ok {
			err = fmt.Errorf("SNMP poll failed: %w", err)
		}
	}
	return found, err
}

func interfaceData(found []Interface) []interfaces.SNMPData {
	out := make([]interfaces.SNMPData, len(found))
	for i, f := range found {
		out[i] = interfaces.SNMPData{IfIndex: f.IfIndex, Name: f.Name, Description: f.Description, Speed: f.Speed}
	}
	return out
}
