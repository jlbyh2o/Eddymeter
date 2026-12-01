package interfaces_test

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/flow"
	"github.com/jlbyh2o/Flowalyzer/internal/interfaces"
	"github.com/jlbyh2o/Flowalyzer/internal/interfaces/interfacestest"
)

var (
	start    = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	lanHost  = netip.MustParseAddr("192.168.88.20")
	wanAddr  = netip.MustParseAddr("203.0.113.5")
	remote   = netip.MustParseAddr("198.51.100.80")
	remoteV6 = netip.MustParseAddr("2001:db8:1::80")
	lanHost6 = netip.MustParseAddr("2001:db8:2::20")
)

// Interface numbers of the test router.
const (
	ifWAN    = 1
	ifBridge = 7
	ifGuest  = 9
)

// outbound returns a LAN → WAN record: the internal host's packets to a
// remote server.
func outbound(device uint32, bytes uint64) flow.Record {
	return flow.Record{
		TimeReceived: start, DeviceID: device, InIf: ifBridge, OutIf: ifWAN,
		SrcAddr: lanHost, DstAddr: remote, NATSrcAddr: wanAddr, Bytes: bytes,
	}
}

// inbound returns the reply: WAN → LAN, addressed to the router's public
// address and translated to the internal host.
func inbound(device uint32, bytes uint64) flow.Record {
	return flow.Record{
		TimeReceived: start, DeviceID: device, InIf: ifWAN, OutIf: ifBridge,
		SrcAddr: remote, DstAddr: wanAddr, NATDstAddr: lanHost, Bytes: bytes,
	}
}

type fixture struct {
	t     *testing.T
	store *interfacestest.Store
	svc   *interfaces.Service
	now   time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, store: interfacestest.NewStore(), now: start}
	f.store.AddDevice(1, 2)
	f.svc = interfaces.New(interfaces.Options{Store: f.store, Now: func() time.Time { return f.now }})
	if err := f.svc.Load(context.Background()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	return f
}

func (f *fixture) sync() {
	f.t.Helper()
	if err := f.svc.Sync(context.Background()); err != nil {
		f.t.Fatalf("Sync: %v", err)
	}
}

// conversations observes n outbound and n inbound records on device 1.
func (f *fixture) conversations(n int) {
	records := make([]flow.Record, 0, 2*n)
	for range n {
		records = append(records, outbound(1, 1000), inbound(1, 9000))
	}
	f.svc.Observe(records)
}

func (f *fixture) get(ifIndex uint32) interfaces.Interface {
	f.t.Helper()
	in, ok := f.svc.Get(interfaces.Key{DeviceID: 1, IfIndex: ifIndex})
	if !ok {
		f.t.Fatalf("interface %d not found", ifIndex)
	}
	return in
}

func TestDiscoveryAndTrafficSuggestions(t *testing.T) {
	f := newFixture(t)
	f.conversations(interfaces.MinClassifiedFlows)
	// The router's own traffic (ifIndex 0) is not an interface.
	f.svc.Observe([]flow.Record{{
		TimeReceived: start, DeviceID: 1, InIf: 0, OutIf: ifWAN, SrcAddr: wanAddr, DstAddr: remote, Bytes: 100,
	}})
	if got := f.svc.List(); len(got) != 0 {
		t.Fatalf("interfaces before sync: %+v", got)
	}
	f.sync()

	list := f.svc.ListDevice(1)
	if len(list) != 2 || list[0].IfIndex != ifWAN || list[1].IfIndex != ifBridge {
		t.Fatalf("ListDevice = %+v, want ifIndex 1 and 7", list)
	}
	wan, bridge := list[0], list[1]
	if wan.Stats.Flows != 101 || wan.Stats.Bytes != 50*10000+100 || wan.Stats.PrivateBytes != 0 {
		t.Errorf("WAN stats = %+v", wan.Stats)
	}
	if bridge.Stats.Flows != 100 || bridge.Stats.PublicBytes != 0 || bridge.Stats.PrivateBytes != 50*10000 {
		t.Errorf("bridge stats = %+v", bridge.Stats)
	}
	if !wan.FirstSeen.Equal(start) || !wan.LastSeen.Equal(start) {
		t.Errorf("WAN seen %v–%v", wan.FirstSeen, wan.LastSeen)
	}
	if wan.Role != interfaces.RoleWAN || wan.RoleSource != interfaces.SourceSuggested ||
		wan.Suggestion.Reason != "100% of IPv4 traffic on this interface is to or from public addresses" {
		t.Errorf("WAN = %+v", wan)
	}
	if bridge.Role != interfaces.RoleLAN || bridge.RoleSource != interfaces.SourceSuggested {
		t.Errorf("bridge = %+v", bridge)
	}

	// Counters add up across syncs.
	later := outbound(1, 1)
	later.TimeReceived = start.Add(time.Minute)
	f.svc.Observe([]flow.Record{later})
	f.sync()
	if got := f.get(ifBridge); got.Stats.Flows != 101 || !got.LastSeen.Equal(start.Add(time.Minute)) ||
		!got.FirstSeen.Equal(start) {
		t.Errorf("after a second sync: %+v", got)
	}
}

func TestTooLittleTrafficSuggestsNothing(t *testing.T) {
	f := newFixture(t)
	f.conversations(interfaces.MinClassifiedFlows/2 - 1)
	f.sync()
	if got := f.get(ifWAN); got.Role != interfaces.RoleUnassigned || got.RoleSource != "" ||
		got.Suggestion != (interfaces.Suggestion{}) {
		t.Errorf("WAN = %+v, want unassigned", got)
	}
}

func TestIPv6TrafficIsDiscoveredButNotClassified(t *testing.T) {
	f := newFixture(t)
	records := make([]flow.Record, 0, 100)
	for range 100 {
		records = append(records, flow.Record{
			TimeReceived: start, DeviceID: 1, InIf: ifBridge, OutIf: ifWAN,
			SrcAddr: lanHost6, DstAddr: remoteV6, Bytes: 100,
		})
	}
	f.svc.Observe(records)
	f.sync()
	if got := f.get(ifBridge); got.Stats.Flows != 100 || got.Stats.ClassifiedFlows != 0 || got.Role != "" {
		t.Errorf("bridge = %+v", got)
	}
}

func TestRecordsWithoutDeviceAreSkipped(t *testing.T) {
	f := newFixture(t)
	f.svc.Observe([]flow.Record{outbound(0, 10), outbound(3, 10)}) // 3 is not a device
	f.sync()
	if got := f.svc.List(); len(got) != 0 {
		t.Errorf("interfaces = %+v", got)
	}
}

func TestManualRoleBeatsSuggestions(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.conversations(interfaces.MinClassifiedFlows)
	f.sync()

	key := interfaces.Key{DeviceID: 1, IfIndex: ifWAN}
	in, err := f.svc.SetRole(ctx, key, interfaces.RoleIgnore)
	if err != nil {
		t.Fatalf("SetRole: %v", err)
	}
	if in.Role != interfaces.RoleIgnore || in.RoleSource != interfaces.SourceManual ||
		in.Suggestion.Role != interfaces.RoleWAN {
		t.Errorf("after SetRole: %+v", in)
	}

	// More traffic and a name that suggests something else don't change it.
	f.conversations(10)
	f.sync()
	if in, err = f.svc.Rename(ctx, key, "Guest"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if in.Role != interfaces.RoleIgnore || in.RoleSource != interfaces.SourceManual ||
		in.Suggestion.Role != interfaces.RoleLAN || in.Name != "Guest" {
		t.Errorf("after Rename: %+v", in)
	}

	// Clearing the role brings back the suggestion, to be confirmed.
	if in, err = f.svc.ClearRole(ctx, key); err != nil {
		t.Fatalf("ClearRole: %v", err)
	}
	if in.Role != interfaces.RoleLAN || in.RoleSource != interfaces.SourceSuggested {
		t.Errorf("after ClearRole: %+v", in)
	}
}

func TestRenameUpdatesSuggestion(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.svc.Observe([]flow.Record{outbound(1, 10)})
	f.sync()
	key := interfaces.Key{DeviceID: 1, IfIndex: ifGuest}
	if _, err := f.svc.Rename(ctx, key, "x"); !errors.Is(err, interfaces.ErrNotFound) {
		t.Errorf("Rename of a missing interface: %v", err)
	}

	key.IfIndex = ifWAN
	in, err := f.svc.Rename(ctx, key, "  ISP uplink ")
	if err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if in.Name != "ISP uplink" || in.Role != interfaces.RoleWAN || in.RoleSource != interfaces.SourceSuggested ||
		!strings.Contains(in.Suggestion.Reason, `"isp"`) {
		t.Errorf("after Rename: %+v", in)
	}

	// Removing the name removes the suggestion; there is too little
	// traffic for another.
	if in, err = f.svc.Rename(ctx, key, ""); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if in.Name != "" || in.Role != interfaces.RoleUnassigned || in.RoleSource != "" {
		t.Errorf("after removing the name: %+v", in)
	}

	if _, err := f.svc.Rename(ctx, key, "Router"); !isValidation(err) {
		t.Errorf("Rename to a reserved name: %v", err)
	}
	if _, err := f.svc.Rename(ctx, interfaces.Key{DeviceID: 1, IfIndex: ifBridge}, "LAN"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if _, err := f.svc.Rename(ctx, key, "lan"); !errors.Is(err, interfaces.ErrNameTaken) {
		t.Errorf("Rename to a taken name: %v", err)
	}
}

func isValidation(err error) bool {
	_, ok := errors.AsType[*interfaces.ValidationError](err)
	return ok
}

func TestSetRoleValidates(t *testing.T) {
	f := newFixture(t)
	f.svc.Observe([]flow.Record{outbound(1, 10)})
	f.sync()
	for _, role := range []interfaces.Role{"", "router", "WAN"} {
		if _, err := f.svc.SetRole(context.Background(), interfaces.Key{DeviceID: 1, IfIndex: ifWAN}, role); !isValidation(err) {
			t.Errorf("SetRole(%q): %v", role, err)
		}
	}
}

func TestAcceptSuggestions(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.conversations(interfaces.MinClassifiedFlows)
	// Device 2 has a suggestion too, which stays unconfirmed.
	other := outbound(2, 10)
	other.InIf, other.OutIf = 3, 0
	f.svc.Observe([]flow.Record{other})
	f.sync()
	if _, err := f.svc.Rename(ctx, interfaces.Key{DeviceID: 2, IfIndex: 3}, "LAN"); err != nil {
		t.Fatalf("Rename: %v", err)
	}

	n, err := f.svc.AcceptSuggestions(ctx, 1)
	if err != nil || n != 2 {
		t.Fatalf("AcceptSuggestions = %d, %v; want 2", n, err)
	}
	for _, in := range f.svc.ListDevice(1) {
		if !in.Confirmed() {
			t.Errorf("interface %d not confirmed: %+v", in.IfIndex, in)
		}
	}
	if in, _ := f.svc.Get(interfaces.Key{DeviceID: 2, IfIndex: 3}); in.Confirmed() {
		t.Errorf("device 2's interface was confirmed: %+v", in)
	}
	if n, err := f.svc.AcceptSuggestions(ctx, 1); err != nil || n != 0 {
		t.Errorf("second AcceptSuggestions = %d, %v", n, err)
	}
}

func TestRoleSnapshotVersioning(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	v1 := f.svc.Roles()
	if v1.Version() != 1 || v1.Len() != 0 {
		t.Fatalf("initial roles: version %d, %d entries", v1.Version(), v1.Len())
	}

	f.conversations(interfaces.MinClassifiedFlows)
	f.sync()
	v2 := f.svc.Roles()
	select {
	case <-v1.Replaced():
	default:
		t.Fatal("the first snapshot was not marked replaced")
	}
	if v2.Version() != 2 || v2.Len() != 2 {
		t.Fatalf("roles after discovery: version %d, %d entries", v2.Version(), v2.Len())
	}
	if e, ok := v2.Lookup(1, ifWAN); !ok || e.Role != interfaces.RoleWAN || e.Source != interfaces.SourceSuggested {
		t.Errorf("Lookup(1, WAN) = %+v, %v", e, ok)
	}
	if _, ok := v2.Lookup(1, 0); ok {
		t.Error("ifIndex 0 has an entry")
	}

	// More traffic changes counters but not names or roles.
	f.conversations(5)
	f.sync()
	if got := f.svc.Roles(); got != v2 {
		t.Errorf("roles replaced by a counter change: version %d", got.Version())
	}

	if _, err := f.svc.Rename(ctx, interfaces.Key{DeviceID: 1, IfIndex: ifBridge}, "Office"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	v3 := f.svc.Roles()
	if v3.Version() != 3 {
		t.Errorf("version after rename = %d", v3.Version())
	}
	entries := v3.Entries()
	if len(entries) != 2 || entries[1].Name != "Office" || entries[1].Role != interfaces.RoleLAN {
		t.Errorf("entries = %+v", entries)
	}

	// Deleting the device removes its interfaces at the next sync.
	f.store.DeleteDevice(1)
	f.sync()
	if got := f.svc.Roles(); got.Len() != 0 || got.Version() != 4 {
		t.Errorf("after deleting the device: version %d, %d entries", got.Version(), got.Len())
	}
}

func TestFailedSyncKeepsTraffic(t *testing.T) {
	f := newFixture(t)
	f.conversations(interfaces.MinClassifiedFlows)
	f.store.SetError(errors.New("database down"))
	if err := f.svc.Sync(context.Background()); err == nil {
		t.Fatal("Sync succeeded")
	}
	f.store.SetError(nil)
	f.sync()
	if got := f.get(ifWAN); got.Stats.Flows != 2*interfaces.MinClassifiedFlows {
		t.Errorf("WAN flows = %d after a failed sync", got.Stats.Flows)
	}
}

func TestPendingIsBounded(t *testing.T) {
	store := interfacestest.NewStore()
	store.AddDevice(1)
	svc := interfaces.New(interfaces.Options{Store: store, MaxPending: 2})
	records := make([]flow.Record, 0, 10)
	for i := range uint32(10) {
		records = append(records, flow.Record{TimeReceived: start, DeviceID: 1, InIf: i + 1, Bytes: 1})
	}
	svc.Observe(records)
	if err := svc.Sync(context.Background()); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if got := svc.List(); len(got) != 2 {
		t.Errorf("%d interfaces, want 2", len(got))
	}
}

func TestRunSavesOnStop(t *testing.T) {
	store := interfacestest.NewStore()
	store.AddDevice(1)
	svc := interfaces.New(interfaces.Options{Store: store, SyncInterval: time.Hour})
	if err := svc.Load(context.Background()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.Run(ctx)
	}()
	svc.Observe([]flow.Record{outbound(1, 10)})
	cancel()
	<-done
	if got := svc.List(); len(got) != 2 {
		t.Errorf("%d interfaces after stopping, want 2", len(got))
	}
}

func TestObserveConcurrently(t *testing.T) {
	f := newFixture(t)
	done := make(chan struct{})
	for range 4 {
		go func() {
			defer func() { done <- struct{}{} }()
			for range 100 {
				f.svc.Observe([]flow.Record{outbound(1, 1), inbound(1, 1)})
			}
		}()
	}
	for range 4 {
		<-done
	}
	f.sync()
	if got := f.get(ifWAN); got.Stats.Flows != 800 {
		t.Errorf("WAN flows = %d, want 800", got.Stats.Flows)
	}
}

func TestApplySNMP(t *testing.T) {
	f := newFixture(t)
	f.conversations(interfaces.MinClassifiedFlows)
	f.sync()
	if _, err := f.svc.SetRole(context.Background(), interfaces.Key{DeviceID: 1, IfIndex: ifBridge}, interfaces.RoleIgnore); err != nil {
		t.Fatalf("SetRole: %v", err)
	}
	if _, err := f.svc.Rename(context.Background(), interfaces.Key{DeviceID: 1, IfIndex: ifWAN}, "Fiber"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	before := f.svc.Roles()

	err := f.svc.ApplySNMP(context.Background(), 1, []interfaces.SNMPData{
		{IfIndex: ifWAN, Name: "ether1", Description: "ISP"},
		{IfIndex: ifBridge, Name: "bridge", Description: "uplink to the ISP"},
		{IfIndex: ifGuest, Name: "vlan30", Description: "Guest WiFi"},
		{IfIndex: 12, Name: "ether5", Description: "spare"},
	})
	if err != nil {
		t.Fatalf("ApplySNMP: %v", err)
	}

	// An admin's name and role win over SNMP.
	if in := f.get(ifWAN); in.DisplayName() != "Fiber" || in.SNMPName != "ether1" {
		t.Errorf("WAN interface = %+v", in)
	}
	if in := f.get(ifBridge); in.Role != interfaces.RoleIgnore || in.RoleSource != interfaces.SourceManual ||
		in.Suggestion.Role != interfaces.RoleWAN {
		t.Errorf("manual role changed by SNMP: %+v", in)
	}
	// An interface found only by SNMP is listed, named from SNMP, and its
	// ifAlias suggests a role.
	in := f.get(ifGuest)
	if in.DisplayName() != "vlan30" || in.Role != interfaces.RoleLAN || in.RoleSource != interfaces.SourceSuggested ||
		in.Suggestion.Reason != `the description "Guest WiFi" contains "guest"` {
		t.Errorf("SNMP-only interface = %+v", in)
	}
	if in := f.get(12); in.Role != interfaces.RoleUnassigned || !in.LastSeen.IsZero() {
		t.Errorf("interface 12 = %+v", in)
	}

	// Accepting all suggestions skips interfaces without traffic.
	n, err := f.svc.AcceptSuggestions(context.Background(), 1)
	if err != nil {
		t.Fatalf("AcceptSuggestions: %v", err)
	}
	if in := f.get(ifGuest); in.RoleSource != interfaces.SourceSuggested {
		t.Errorf("accepted the suggestion of an interface without traffic (%d accepted): %+v", n, in)
	}

	// The new names reach the role snapshot that the name sync copies.
	select {
	case <-before.Replaced():
	default:
		t.Fatal("the role snapshot was not replaced")
	}
	entry, ok := f.svc.Roles().Lookup(1, ifGuest)
	if !ok || entry.Name != "vlan30" || entry.Description != "Guest WiFi" || entry.Role != interfaces.RoleLAN {
		t.Errorf("role entry = %+v, %v", entry, ok)
	}
}
