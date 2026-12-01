package namesync_test

import (
	"context"
	"iter"
	"maps"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/devices"
	"github.com/jlbyh2o/Eddymeter/internal/devices/devicestest"
	"github.com/jlbyh2o/Eddymeter/internal/flow"
	"github.com/jlbyh2o/Eddymeter/internal/interfaces"
	"github.com/jlbyh2o/Eddymeter/internal/interfaces/interfacestest"
	"github.com/jlbyh2o/Eddymeter/internal/labels"
	"github.com/jlbyh2o/Eddymeter/internal/labels/labelstest"
	"github.com/jlbyh2o/Eddymeter/internal/namesync"
)

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestDevicesFrom(t *testing.T) {
	ctx := context.Background()
	svc := devices.New(devices.Options{Store: devicestest.NewStore()})
	if err := svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	watch := namesync.DevicesFrom(svc)
	rows, changed := watch()
	if len(rows) != 0 {
		t.Fatalf("rows %v before any device", rows)
	}

	exporter := netip.MustParseAddr("192.0.2.10")
	svc.ExporterDiscovered(exporter)
	if err := svc.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	views, err := svc.List(ctx)
	if err != nil || len(views) != 1 {
		t.Fatalf("List: %v, %v", views, err)
	}
	if _, err := svc.Approve(ctx, views[0].ID, "Main Router"); err != nil {
		t.Fatal(err)
	}
	if !closed(changed) {
		t.Fatal("approving a device didn't signal a change")
	}
	rows, _ = watch()
	if want := []namesync.Device{{ID: views[0].ID, Name: "Main Router", Addr: exporter, DirectionFrom: "interfaces"}}; !slices.Equal(rows, want) {
		t.Errorf("rows %v, want %v", rows, want)
	}
}

func TestInterfacesFromIncludesSuggestedRoles(t *testing.T) {
	ctx := context.Background()
	store := interfacestest.NewStore()
	store.AddDevice(1)
	svc := interfaces.New(interfaces.Options{Store: store})
	if err := svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	watch := namesync.InterfacesFrom(svc)
	_, changed := watch()

	// Enough LAN-to-internet traffic for the service to suggest roles.
	now := time.Now()
	lan, wan, remote := netip.MustParseAddr("192.168.88.20"), netip.MustParseAddr("203.0.113.5"),
		netip.MustParseAddr("198.51.100.80")
	var records []flow.Record
	for range interfaces.MinClassifiedFlows {
		records = append(records,
			flow.Record{TimeReceived: now, DeviceID: 1, InIf: 7, OutIf: 1, SrcAddr: lan, DstAddr: remote, NATSrcAddr: wan, Bytes: 1000},
			flow.Record{TimeReceived: now, DeviceID: 1, InIf: 1, OutIf: 7, SrcAddr: remote, DstAddr: wan, NATDstAddr: lan, Bytes: 9000})
	}
	svc.Observe(records)
	if err := svc.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Rename(ctx, interfaces.Key{DeviceID: 1, IfIndex: 1}, "uplink"); err != nil {
		t.Fatal(err)
	}
	if !closed(changed) {
		t.Fatal("new interfaces didn't signal a change")
	}
	rows, _ := watch()
	want := []namesync.Interface{
		{DeviceID: 1, IfIndex: 1, Name: "uplink", Role: "wan"},
		{DeviceID: 1, IfIndex: 7, Role: "lan"},
	}
	if !slices.Equal(rows, want) {
		t.Errorf("rows %+v, want %+v", rows, want)
	}
}

func TestSubnetsAndLabelsFrom(t *testing.T) {
	ctx := context.Background()
	svc := labels.NewService(labelstest.NewStore(), labels.Options{})
	if err := svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	subnets, names := namesync.SubnetsFrom(svc), namesync.LabelsFrom(svc)
	_, subnetsChanged := subnets()
	_, namesChanged := names()

	office, err := svc.Create(ctx, labels.NewLabel{Name: "Office", CIDRs: []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("2001:db8::/32"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !closed(subnetsChanged) || !closed(namesChanged) {
		t.Fatal("a new label didn't signal a change")
	}
	gotSubnets, _ := subnets()
	wantSubnets := []namesync.Subnet{
		{Prefix: netip.MustParsePrefix("10.0.0.0/8"), LabelID: office.ID, Internal: true},
		{Prefix: netip.MustParsePrefix("2001:db8::/32"), LabelID: office.ID, Internal: true},
	}
	if !slices.Equal(gotSubnets, wantSubnets) {
		t.Errorf("subnets %v, want %v", gotSubnets, wantSubnets)
	}
	external := false
	if _, err := svc.Update(ctx, office.ID, labels.Update{Internal: &external}); err != nil {
		t.Fatal(err)
	}
	gotSubnets, _ = subnets()
	for i := range wantSubnets {
		wantSubnets[i].Internal = false
	}
	if !slices.Equal(gotSubnets, wantSubnets) {
		t.Errorf("subnets after clearing Internal %v, want %v", gotSubnets, wantSubnets)
	}
	gotNames, _ := names()
	if want := []namesync.Label{{ID: office.ID, Name: "Office"}}; !slices.Equal(gotNames, want) {
		t.Errorf("labels %v, want %v", gotNames, want)
	}
}

// fakeAS is an AS name source.
type fakeAS struct {
	names   map[uint32]string
	changed chan struct{}
}

func (f *fakeAS) ASNames() iter.Seq2[uint32, string] { return maps.All(f.names) }
func (f *fakeAS) ASNamesChanged() <-chan struct{}    { return f.changed }

func TestASNamesFrom(t *testing.T) {
	src := &fakeAS{names: map[uint32]string{13335: "Cloudflare", 15169: "Google"}, changed: make(chan struct{})}
	rows, changed := namesync.ASNamesFrom(src)()
	slices.SortFunc(rows, func(a, b namesync.AS) int { return int(a.Number) - int(b.Number) })
	if want := []namesync.AS{{13335, "Cloudflare"}, {15169, "Google"}}; !slices.Equal(rows, want) {
		t.Errorf("rows %v, want %v", rows, want)
	}
	if changed != src.changed {
		t.Error("the change channel isn't the source's")
	}
}

func TestServiceSourcesSkipsNil(t *testing.T) {
	src := namesync.ServiceSources(nil, nil, nil, nil)
	if src.Devices != nil || src.Interfaces != nil || src.Subnets != nil || src.Labels != nil || src.ASNames != nil {
		t.Errorf("sources %+v, want none", src)
	}
}
