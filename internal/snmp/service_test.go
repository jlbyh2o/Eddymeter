package snmp_test

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/interfaces"
	"github.com/jlbyh2o/Eddymeter/internal/secrets"
	"github.com/jlbyh2o/Eddymeter/internal/snmp"
	"github.com/jlbyh2o/Eddymeter/internal/snmp/snmptest"
)

var start = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// fakeDevices is a DeviceSource with fixed devices.
type fakeDevices struct {
	mu   sync.Mutex
	list map[uint32]devices.View
}

func (f *fakeDevices) Get(_ context.Context, id uint32) (devices.View, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.list[id]
	if !ok {
		return devices.View{}, devices.ErrNotFound
	}
	return v, nil
}

func (f *fakeDevices) setStatus(id uint32, status devices.Status) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v := f.list[id]
	v.Status = status
	f.list[id] = v
}

// fakeSink records what ApplySNMP is given.
type fakeSink struct {
	mu      sync.Mutex
	applied map[uint32][]interfaces.SNMPData
	err     error
}

func (f *fakeSink) ApplySNMP(_ context.Context, deviceID uint32, found []interfaces.SNMPData) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.applied[deviceID] = found
	return nil
}

func (f *fakeSink) get(id uint32) []interfaces.SNMPData {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.applied[id]
}

type pollCall struct {
	target snmp.Target
	opts   snmp.PollOptions
}

type fixture struct {
	t       *testing.T
	store   *snmptest.Store
	box     *secrets.Box
	devices *fakeDevices
	sink    *fakeSink
	svc     *snmp.Service
	now     time.Time

	mu      sync.Mutex
	calls   []pollCall
	pollErr error
	system  snmp.System
	running atomic.Int32
	maxRun  atomic.Int32
	delay   time.Duration
}

var found = []snmp.Interface{
	{IfIndex: 1, Name: "ether1", Description: "ISP", Speed: 1_000_000_000},
	{IfIndex: 7, Name: "bridge"},
}

func newFixture(t *testing.T, opts snmp.Options) *fixture {
	t.Helper()
	box, err := secrets.LoadOrCreateBox(filepath.Join(t.TempDir(), secrets.KeyFile))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{
		t: t, store: snmptest.NewStore(), box: box, now: start,
		devices: &fakeDevices{list: map[uint32]devices.View{}},
		sink:    &fakeSink{applied: map[uint32][]interfaces.SNMPData{}},
	}
	for id := uint32(1); id <= 8; id++ {
		f.store.AddDevice(id)
		f.devices.list[id] = devices.View{Device: devices.Device{
			ID: id, Name: "router", Status: devices.StatusApproved,
			Addr: netip.AddrFrom4([4]byte{192, 0, 2, byte(id)}),
		}}
	}
	opts.Store, opts.Box, opts.Devices, opts.Interfaces = f.store, box, f.devices, f.sink
	opts.Logger = slog.New(slog.DiscardHandler)
	opts.Now = func() time.Time {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.now
	}
	if opts.Poll == nil {
		opts.Poll = f.poll
	}
	f.svc = snmp.New(opts)
	return f
}

func (f *fixture) poll(ctx context.Context, t snmp.Target, opts snmp.PollOptions) (snmp.Result, error) {
	n := f.running.Add(1)
	defer f.running.Add(-1)
	for {
		m := f.maxRun.Load()
		if n <= m || f.maxRun.CompareAndSwap(m, n) {
			break
		}
	}
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return snmp.Result{}, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, pollCall{target: t, opts: opts})
	if f.pollErr != nil {
		return snmp.Result{}, f.pollErr
	}
	return snmp.Result{System: f.system, Interfaces: slices.Clone(found)}, nil
}

func (f *fixture) setSystem(s snmp.System) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.system = s
}

func (f *fixture) advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
}

func (f *fixture) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fixture) lastCall() pollCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		f.t.Fatal("no poll")
	}
	return f.calls[len(f.calls)-1]
}

func (f *fixture) pollDue() {
	f.t.Helper()
	if err := f.svc.PollDue(context.Background()); err != nil {
		f.t.Fatalf("PollDue: %v", err)
	}
}

func (f *fixture) save(id uint32, s snmp.Settings) snmp.View {
	f.t.Helper()
	v, err := f.svc.Save(context.Background(), id, s)
	if err != nil {
		f.t.Fatalf("Save: %v", err)
	}
	return v
}

var v2cSettings = snmp.Settings{Enabled: true, Credentials: snmp.Credentials{Version: snmp.V2c, Community: "s3cret"}}

var v3Settings = snmp.Settings{Enabled: true, Port: 1161, Credentials: snmp.Credentials{
	Version: snmp.V3, SecurityLevel: snmp.AuthPriv, Username: "eddymeter",
	AuthProtocol: snmp.AuthSHA256, AuthKey: "auth-key-1", PrivProtocol: snmp.PrivAES, PrivKey: "priv-key-1",
}}

func TestSaveEncryptsAndHidesSecrets(t *testing.T) {
	f := newFixture(t, snmp.Options{})
	v := f.save(1, v3Settings)
	if !v.Configured || !v.HasAuthKey || !v.HasPrivKey || v.HasCommunity || v.Username != "eddymeter" ||
		v.Port != 1161 || v.AuthProtocol != snmp.AuthSHA256 || v.PrivProtocol != snmp.PrivAES {
		t.Errorf("View = %+v", v)
	}

	st, err := f.store.Get(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, sealed := range [][]byte{st.AuthKey, st.PrivKey} {
		if len(sealed) == 0 || strings.Contains(string(sealed), "key-1") {
			t.Errorf("stored secret is not encrypted: %q", sealed)
		}
	}
	// A sealed key is bound to its device and field.
	if _, err := f.box.Open(st.AuthKey, []byte("snmp:1:auth_key")); err != nil {
		t.Errorf("Open with the right label: %v", err)
	}
	if _, err := f.box.Open(st.AuthKey, []byte("snmp:2:auth_key")); err == nil {
		t.Error("the auth key opened as another device's")
	}
	if _, err := f.box.Open(st.AuthKey, []byte("snmp:1:priv_key")); err == nil {
		t.Error("the auth key opened as the privacy key")
	}
}

func TestSaveKeepsSecretsLeftBlank(t *testing.T) {
	f := newFixture(t, snmp.Options{})
	f.save(1, v3Settings)

	// Change the port and turn polling off without entering the keys.
	changed := v3Settings
	changed.Enabled, changed.Port, changed.AuthKey, changed.PrivKey = false, 1162, "", ""
	v := f.save(1, changed)
	if v.Port != 1162 || v.Enabled || !v.HasAuthKey || !v.HasPrivKey {
		t.Errorf("View = %+v", v)
	}
	if _, err := f.svc.Test(context.Background(), 1, changed); err != nil {
		t.Fatalf("Test: %v", err)
	}
	if c := f.lastCall().target.Credentials; c.AuthKey != "auth-key-1" || c.PrivKey != "priv-key-1" {
		t.Errorf("Test polled with %+v, want the stored keys", c)
	}

	// Stored keys are used only with the user and address they were saved
	// with, so they can't be sent anywhere else.
	other := changed
	other.Username = "other"
	if _, err := f.svc.Test(context.Background(), 1, other); !isValidation(err) {
		t.Errorf("Test with another user and the stored keys: %v", err)
	}
	other = changed
	other.Target = netip.MustParseAddr("203.0.113.9")
	if _, err := f.svc.Test(context.Background(), 1, other); !isValidation(err) {
		t.Errorf("Test with another address and the stored keys: %v", err)
	}
	if got := f.lastCall().target.Addr; got == other.Target {
		t.Error("polled another address with the stored keys")
	}
	// With the keys entered again, the address can change.
	other.AuthKey, other.PrivKey = "auth-key-1", "priv-key-1"
	if _, err := f.svc.Test(context.Background(), 1, other); err != nil {
		t.Errorf("Test with another address and new keys: %v", err)
	}

	// Switching to v2c drops the v3 keys and needs a community.
	if _, err := f.svc.Save(context.Background(), 1, snmp.Settings{Credentials: snmp.Credentials{Version: snmp.V2c}}); !isValidation(err) {
		t.Errorf("v2c without a community: %v", err)
	}
	v = f.save(1, v2cSettings)
	if !v.HasCommunity || v.HasAuthKey || v.HasPrivKey || v.Username != "" {
		t.Errorf("after switching to v2c: %+v", v)
	}
	// A v2c community isn't sent to another address either.
	moved := v2cSettings
	moved.Community, moved.Target = "", netip.MustParseAddr("203.0.113.9")
	if _, err := f.svc.Save(context.Background(), 1, moved); !isValidation(err) {
		t.Errorf("Save with another address and the stored community: %v", err)
	}
	// Back to v3, the keys are gone and must be entered.
	if _, err := f.svc.Save(context.Background(), 1, changed); !isValidation(err) {
		t.Errorf("v3 without keys after switching: %v", err)
	}
}

func isValidation(err error) bool {
	_, ok := errors.AsType[*snmp.ValidationError](err)
	return ok
}

func TestSaveValidates(t *testing.T) {
	f := newFixture(t, snmp.Options{})
	bad := []snmp.Settings{
		{Credentials: snmp.Credentials{Version: "v1", Community: "public"}},
		{Credentials: snmp.Credentials{Version: snmp.V2c}},
		{Credentials: snmp.Credentials{Version: snmp.V2c, Community: "bad\x00"}},
		{Credentials: snmp.Credentials{Version: snmp.V3, SecurityLevel: snmp.NoAuthNoPriv}},
		{Credentials: snmp.Credentials{Version: snmp.V3, SecurityLevel: "secret", Username: "u"}},
		{Credentials: snmp.Credentials{Version: snmp.V3, SecurityLevel: snmp.AuthNoPriv, Username: "u",
			AuthProtocol: "SHA-1", AuthKey: "12345678"}},
		{Credentials: snmp.Credentials{Version: snmp.V3, SecurityLevel: snmp.AuthNoPriv, Username: "u",
			AuthProtocol: snmp.AuthSHA, AuthKey: "short"}},
		{Credentials: snmp.Credentials{Version: snmp.V3, SecurityLevel: snmp.AuthPriv, Username: "u",
			AuthProtocol: snmp.AuthSHA, AuthKey: "12345678", PrivProtocol: snmp.PrivAES}},
		{Target: netip.MustParseAddr("224.0.0.1"), Credentials: v2cSettings.Credentials},
	}
	for _, s := range bad {
		if _, err := f.svc.Save(context.Background(), 1, s); !isValidation(err) {
			t.Errorf("Save(%+v) error = %v, want a ValidationError", s, err)
		}
	}
	if _, err := f.svc.Save(context.Background(), 99, v2cSettings); !errors.Is(err, devices.ErrNotFound) {
		t.Errorf("Save for a missing device: %v", err)
	}

	// Values the version or security level doesn't use are dropped.
	s := v3Settings
	s.SecurityLevel, s.Community = snmp.AuthNoPriv, "unused"
	v := f.save(1, s)
	if v.HasPrivKey || v.HasCommunity || v.PrivProtocol != "" || v.Port != 1161 {
		t.Errorf("View = %+v", v)
	}
	v = f.save(2, snmp.Settings{Credentials: v2cSettings.Credentials, Target: netip.MustParseAddr("::ffff:192.0.2.50")})
	if v.Port != snmp.DefaultPort || v.Target != netip.MustParseAddr("192.0.2.50") {
		t.Errorf("defaults: %+v", v)
	}
}

func TestGetAndDelete(t *testing.T) {
	f := newFixture(t, snmp.Options{})
	v, err := f.svc.Get(context.Background(), 1)
	if err != nil || v.Configured {
		t.Errorf("Get before saving = %+v, %v", v, err)
	}
	if _, err := f.svc.Get(context.Background(), 99); !errors.Is(err, devices.ErrNotFound) {
		t.Errorf("Get of a missing device: %v", err)
	}
	f.save(1, v2cSettings)
	if v, err := f.svc.Get(context.Background(), 1); err != nil || !v.Configured || !v.HasCommunity {
		t.Errorf("Get = %+v, %v", v, err)
	}
	if err := f.svc.Delete(context.Background(), 1); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := f.svc.Delete(context.Background(), 1); !errors.Is(err, snmp.ErrNotConfigured) {
		t.Errorf("second Delete: %v", err)
	}
}

func TestTestPollsWithoutSaving(t *testing.T) {
	f := newFixture(t, snmp.Options{PollOptions: snmp.PollOptions{Timeout: time.Second, Retries: 1}})
	got, err := f.svc.Test(context.Background(), 3, v2cSettings)
	if err != nil || !slices.Equal(got.Interfaces, found) {
		t.Fatalf("Test = %+v, %v", got, err)
	}
	call := f.lastCall()
	if call.target.Addr != netip.MustParseAddr("192.0.2.3") || call.target.Port != snmp.DefaultPort ||
		call.target.Community != "s3cret" || call.opts.Timeout != time.Second || call.opts.Retries != 1 {
		t.Errorf("polled %+v", call)
	}
	if v, _ := f.svc.Get(context.Background(), 3); v.Configured {
		t.Error("Test saved the settings")
	}
	if f.sink.get(3) != nil {
		t.Error("Test stored interfaces")
	}

	// A target address overrides the device's address.
	s := v2cSettings
	s.Target = netip.MustParseAddr("198.51.100.1")
	if _, err := f.svc.Test(context.Background(), 3, s); err != nil {
		t.Fatal(err)
	}
	if got := f.lastCall().target.Addr; got != s.Target {
		t.Errorf("polled %v, want %v", got, s.Target)
	}

	f.pollErr = &snmp.PollError{Message: "no response"}
	if _, err := f.svc.Test(context.Background(), 3, v2cSettings); err == nil || err.Error() != "no response" {
		t.Errorf("Test error = %v", err)
	}
}

func TestPollDue(t *testing.T) {
	f := newFixture(t, snmp.Options{Interval: 15 * time.Minute})
	f.save(1, v2cSettings)
	off := v2cSettings
	off.Enabled = false
	f.save(2, off)
	f.save(3, v2cSettings)
	f.devices.setStatus(3, devices.StatusPending)

	f.pollDue()
	// Only device 1: device 2 is off, and device 3 isn't approved.
	if n := f.callCount(); n != 1 {
		t.Fatalf("%d polls, want 1", n)
	}
	got := f.sink.get(1)
	want := []interfaces.SNMPData{{IfIndex: 1, Name: "ether1", Description: "ISP", Speed: 1_000_000_000}, {IfIndex: 7, Name: "bridge"}}
	if !slices.Equal(got, want) {
		t.Errorf("applied %+v, want %+v", got, want)
	}
	v, _ := f.svc.Get(context.Background(), 1)
	if !v.Status.LastPoll.Equal(start) || !v.Status.LastSuccess.Equal(start) || v.Status.LastError != "" ||
		v.Status.Interfaces != 2 || !v.NextPoll.Equal(start.Add(15*time.Minute)) {
		t.Errorf("status = %+v, next %v", v.Status, v.NextPoll)
	}

	// Not due again until the interval has passed.
	f.advance(14 * time.Minute)
	f.pollDue()
	if n := f.callCount(); n != 1 {
		t.Errorf("%d polls before the interval passed, want 1", n)
	}
	f.advance(time.Minute)
	f.pollErr = &snmp.PollError{Message: "no response from 192.0.2.1:161"}
	f.pollDue()
	if n := f.callCount(); n != 2 {
		t.Fatalf("%d polls after the interval, want 2", n)
	}
	v, _ = f.svc.Get(context.Background(), 1)
	if v.Status.LastError != "no response from 192.0.2.1:161" || !v.Status.LastSuccess.Equal(start) ||
		!v.Status.LastPoll.Equal(start.Add(15*time.Minute)) || v.Status.Interfaces != 2 {
		t.Errorf("status after a failure = %+v", v.Status)
	}

	// Saving the settings again makes the device due right away.
	f.advance(time.Minute)
	f.pollErr = nil
	f.save(1, v2cSettings)
	f.pollDue()
	if n := f.callCount(); n != 3 {
		t.Errorf("%d polls after saving, want 3", n)
	}
	if v, _ := f.svc.Get(context.Background(), 1); v.Status.LastError != "" {
		t.Errorf("status after saving and polling = %+v", v.Status)
	}
}

// TestPollRecordsSystem checks that a poll stores what the device says
// about itself, and that a failed poll, or one that couldn't read it,
// keeps the previous value.
func TestPollRecordsSystem(t *testing.T) {
	f := newFixture(t, snmp.Options{Interval: 15 * time.Minute})
	routerOS := snmp.System{ObjectID: "1.3.6.1.4.1.14988.1", Descr: "RouterOS RB5009UG+S+"}
	f.setSystem(routerOS)
	f.save(1, v2cSettings)
	f.pollDue()
	if v, _ := f.svc.Get(context.Background(), 1); v.Status.System != routerOS {
		t.Errorf("system = %+v, want %+v", v.Status.System, routerOS)
	}

	f.advance(15 * time.Minute)
	f.pollErr = &snmp.PollError{Message: "no response"}
	f.pollDue()
	if v, _ := f.svc.Get(context.Background(), 1); v.Status.LastError == "" || v.Status.System != routerOS {
		t.Errorf("after a failed poll: %+v", v.Status)
	}

	f.advance(15 * time.Minute)
	f.pollErr = nil
	f.setSystem(snmp.System{})
	f.pollDue()
	if v, _ := f.svc.Get(context.Background(), 1); v.Status.LastError != "" || v.Status.System != routerOS {
		t.Errorf("after a poll without the system group: %+v", v.Status)
	}

	f.advance(15 * time.Minute)
	edgeOS := snmp.System{ObjectID: "1.3.6.1.4.1.41112.1.5", Descr: "EdgeOS v2.0.9-hotfix.7"}
	f.setSystem(edgeOS)
	f.pollDue()
	if v, _ := f.svc.Get(context.Background(), 1); v.Status.System != edgeOS {
		t.Errorf("after the device changed: %+v", v.Status)
	}

	// New settings may reach another agent, so saving them forgets it.
	if v := f.save(1, v2cSettings); v.Status.System != (snmp.System{}) {
		t.Errorf("after saving the settings: %+v", v.Status)
	}
}

func TestPollSoonAndPollFailures(t *testing.T) {
	f := newFixture(t, snmp.Options{})
	f.save(1, v2cSettings)
	f.pollDue()
	f.svc.PollSoon(1)
	f.pollDue()
	if n := f.callCount(); n != 2 {
		t.Errorf("%d polls, want 2 after PollSoon", n)
	}

	// Saving the interfaces fails.
	f.sink.err = errors.New("database down")
	f.svc.PollSoon(1)
	f.pollDue()
	v, _ := f.svc.Get(context.Background(), 1)
	if !strings.Contains(v.Status.LastError, "could not be saved") {
		t.Errorf("status = %+v", v.Status)
	}
}

func TestUndecryptableSecrets(t *testing.T) {
	f := newFixture(t, snmp.Options{})
	f.save(1, v2cSettings)
	// The key file was replaced: a Service with another key reads the same
	// store.
	other, err := secrets.LoadOrCreateBox(filepath.Join(t.TempDir(), secrets.KeyFile))
	if err != nil {
		t.Fatal(err)
	}
	svc := snmp.New(snmp.Options{
		Store: f.store, Box: other, Devices: f.devices, Interfaces: f.sink, Poll: f.poll,
		Logger: slog.New(slog.DiscardHandler),
	})
	if err := svc.PollDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.callCount() != 0 {
		t.Error("polled with undecryptable credentials")
	}
	v, _ := svc.Get(context.Background(), 1)
	if !strings.Contains(v.Status.LastError, "can't be decrypted") {
		t.Errorf("status = %+v", v.Status)
	}
	// A security level that needs no stored key can be saved.
	if _, err := svc.Save(context.Background(), 1, snmp.Settings{Credentials: snmp.Credentials{
		Version: snmp.V3, SecurityLevel: snmp.NoAuthNoPriv, Username: "eddymeter",
	}}); err != nil {
		t.Errorf("Save noAuthNoPriv: %v", err)
	}
	// Saving needs the community again; entering it fixes things.
	keep := v2cSettings
	keep.Community = ""
	if _, err := svc.Save(context.Background(), 1, keep); !isValidation(err) {
		t.Errorf("Save without the community: %v", err)
	}
	if _, err := svc.Save(context.Background(), 1, v2cSettings); err != nil {
		t.Errorf("Save with the community: %v", err)
	}
}

func TestPollDueIsConcurrentButBounded(t *testing.T) {
	f := newFixture(t, snmp.Options{Concurrency: 3})
	f.delay = 20 * time.Millisecond
	for id := uint32(1); id <= 8; id++ {
		f.save(id, v2cSettings)
	}
	f.pollDue()
	if n := f.callCount(); n != 8 {
		t.Errorf("%d polls, want 8", n)
	}
	if m := f.maxRun.Load(); m != 3 {
		t.Errorf("at most %d polls ran at once, want 3", m)
	}
}

func TestRunPollsAfterSave(t *testing.T) {
	f := newFixture(t, snmp.Options{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.svc.Run(ctx)
	}()
	f.save(1, v2cSettings)
	deadline := time.Now().Add(5 * time.Second)
	for f.sink.get(1) == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if f.sink.get(1) == nil {
		t.Error("Run didn't poll after Save")
	}
	cancel()
	<-done
}

// TestEndToEnd polls a fake agent with the real poller.
func TestEndToEnd(t *testing.T) {
	agent := snmp.StartTestAgent(t, "s3cret")
	f := newFixture(t, snmp.Options{Poll: snmp.Poll, PollOptions: snmp.PollOptions{Timeout: 300 * time.Millisecond, Retries: 1}})
	s := v2cSettings
	s.Target, s.Port = agent.Addr(), agent.Port()
	got, err := f.svc.Test(context.Background(), 1, s)
	if err != nil || len(got.Interfaces) != 1 || got.Interfaces[0].Name != "ether1" {
		t.Fatalf("Test = %+v, %v", got, err)
	}
	if v, ok := got.System.Vendor(); !ok || v.Guide != "mikrotik" {
		t.Errorf("Test read system %+v, vendor %+v", got.System, v)
	}
	s.Community = "wrong"
	_, err = f.svc.Test(context.Background(), 1, s)
	if _, ok := errors.AsType[*snmp.PollError](err); !ok || !strings.Contains(err.Error(), "no response") {
		t.Errorf("Test with a wrong community: %v", err)
	}
}
