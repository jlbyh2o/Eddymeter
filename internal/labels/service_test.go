package labels_test

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/labels"
	"github.com/jlbyh2o/Eddymeter/internal/labels/labelstest"
)

func prefixes(ss ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

func ptr[T any](v T) *T { return &v }

// testService returns a loaded Service backed by store, or by an in-memory
// store if store is nil.
func testService(t *testing.T, store labels.Store) *labels.Service {
	t.Helper()
	if store == nil {
		store = labelstest.NewStore()
	}
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	svc := labels.NewService(store, labels.Options{Now: func() time.Time {
		clock = clock.Add(time.Second)
		return clock
	}})
	if err := svc.Load(context.Background()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	return svc
}

func expectConflict(t *testing.T, err, target error) {
	t.Helper()
	if _, ok := errors.AsType[*labels.ConflictError](err); !ok || !errors.Is(err, target) {
		t.Fatalf("error = %v, want a ConflictError wrapping %v", err, target)
	}
}

func expectInvalid(t *testing.T, err error) {
	t.Helper()
	if _, ok := errors.AsType[*labels.ValidationError](err); !ok {
		t.Fatalf("error = %v, want a ValidationError", err)
	}
}

// exerciseService runs the Service's behavior against a store, so the
// in-memory and PostgreSQL stores are held to the same rules.
func exerciseService(t *testing.T, store labels.Store) {
	ctx := context.Background()
	svc := testService(t, store)
	v0 := svc.Snapshot().Version()

	office, err := svc.Create(ctx, labels.NewLabel{
		Name:        " Office ",
		Description: "Main office",
		CIDRs:       prefixes("2001:db8::/32", "10.0.0.5/8"),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if office.ID == 0 || office.Name != "Office" || !slices.Equal(office.CIDRs, prefixes("10.0.0.0/8", "2001:db8::/32")) {
		t.Errorf("created %+v", office)
	}
	if office.CreatedAt.IsZero() || !office.CreatedAt.Equal(office.UpdatedAt) {
		t.Errorf("timestamps %v / %v", office.CreatedAt, office.UpdatedAt)
	}
	if svc.Snapshot().Version() <= v0 {
		t.Error("version did not increase after Create")
	}

	acct, err := svc.Create(ctx, labels.NewLabel{Name: "Accounting", CIDRs: prefixes("10.0.20.0/24")})
	if err != nil {
		t.Fatalf("Create nested: %v", err)
	}
	if m, ok := svc.Match(netip.MustParseAddr("10.0.20.15")); !ok || m.LabelID != acct.ID {
		t.Errorf("Match = %+v, %v; want Accounting", m, ok)
	}

	// Labels are internal unless created or changed otherwise.
	if !office.Internal || !acct.Internal {
		t.Errorf("new labels not internal: %+v, %+v", office, acct)
	}
	external := false
	vpn, err := svc.Create(ctx, labels.NewLabel{Name: "Partner VPN", Internal: &external, CIDRs: prefixes("192.168.77.0/24")})
	if err != nil || vpn.Internal {
		t.Fatalf("Create external: %+v, %v", vpn, err)
	}
	internal := true
	if vpn, err = svc.Update(ctx, vpn.ID, labels.Update{Internal: &internal}); err != nil || !vpn.Internal || vpn.Name != "Partner VPN" {
		t.Fatalf("Update internal: %+v, %v", vpn, err)
	}
	if vpn, err = svc.Update(ctx, vpn.ID, labels.Update{Internal: &external}); err != nil || vpn.Internal {
		t.Fatalf("Update external: %+v, %v", vpn, err)
	}
	if err := svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.Get(vpn.ID); got.Internal {
		t.Errorf("stored %+v, want not internal", got)
	}
	if err := svc.Delete(ctx, vpn.ID); err != nil {
		t.Fatal(err)
	}

	_, err = svc.Create(ctx, labels.NewLabel{Name: "OFFICE", CIDRs: prefixes("192.168.0.0/16")})
	expectConflict(t, err, labels.ErrNameTaken)
	_, err = svc.Create(ctx, labels.NewLabel{Name: "Lab", CIDRs: prefixes("10.0.20.0/24")})
	expectConflict(t, err, labels.ErrCIDRTaken)
	_, err = svc.Create(ctx, labels.NewLabel{Name: "Lab"})
	expectInvalid(t, err)
	_, err = svc.Create(ctx, labels.NewLabel{Name: "", CIDRs: prefixes("192.168.0.0/16")})
	expectInvalid(t, err)

	// Names are compared ignoring case beyond ASCII too.
	if _, err := svc.Create(ctx, labels.NewLabel{Name: "Ärzte", CIDRs: prefixes("172.16.0.0/24")}); err != nil {
		t.Fatalf("Create Ärzte: %v", err)
	}
	_, err = svc.Create(ctx, labels.NewLabel{Name: "äRZTE", CIDRs: prefixes("172.16.1.0/24")})
	expectConflict(t, err, labels.ErrNameTaken)

	// Renaming keeps the ID; changing only the case of a name is allowed.
	before := svc.Snapshot()
	renamed, err := svc.Update(ctx, acct.ID, labels.Update{Name: ptr("Finance")})
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if renamed.ID != acct.ID || renamed.Name != "Finance" || !slices.Equal(renamed.CIDRs, acct.CIDRs) {
		t.Errorf("renamed %+v", renamed)
	}
	if !renamed.UpdatedAt.After(acct.UpdatedAt) || !renamed.CreatedAt.Equal(acct.CreatedAt) {
		t.Errorf("rename timestamps %v / %v", renamed.CreatedAt, renamed.UpdatedAt)
	}
	select {
	case <-before.Replaced():
	default:
		t.Error("the old snapshot was not marked replaced")
	}
	if _, ok := svc.LookupByName("accounting"); ok {
		t.Error("old name still resolves")
	}
	if l, ok := svc.LookupByName("finance"); !ok || l.ID != acct.ID {
		t.Error("new name does not resolve")
	}
	if _, err := svc.Update(ctx, acct.ID, labels.Update{Name: ptr("FINANCE")}); err != nil {
		t.Errorf("change case of own name: %v", err)
	}
	_, err = svc.Update(ctx, acct.ID, labels.Update{Name: ptr("office")})
	expectConflict(t, err, labels.ErrNameTaken)

	// Replacing networks.
	updated, err := svc.Update(ctx, acct.ID, labels.Update{
		Description: ptr("Finance team"),
		CIDRs:       prefixes("10.0.21.0/24", "2001:db8:21::/48"),
	})
	if err != nil {
		t.Fatalf("replace networks: %v", err)
	}
	if updated.Description != "Finance team" || !slices.Equal(updated.CIDRs, prefixes("10.0.21.0/24", "2001:db8:21::/48")) {
		t.Errorf("updated %+v", updated)
	}
	if m, _ := svc.Match(netip.MustParseAddr("10.0.20.15")); m.LabelID != office.ID {
		t.Errorf("10.0.20.15 = %+v after its network moved, want Office", m)
	}
	_, err = svc.Update(ctx, acct.ID, labels.Update{CIDRs: prefixes("10.0.0.0/8")})
	expectConflict(t, err, labels.ErrCIDRTaken)
	_, err = svc.Update(ctx, acct.ID, labels.Update{CIDRs: []netip.Prefix{}})
	expectInvalid(t, err)
	if _, err := svc.Update(ctx, 9999, labels.Update{Name: ptr("x")}); !errors.Is(err, labels.ErrNotFound) {
		t.Errorf("update missing label: %v", err)
	}

	// Adding and removing single networks.
	added, err := svc.AddCIDR(ctx, acct.ID, netip.MustParsePrefix("::ffff:10.0.22.0/120"))
	if err != nil {
		t.Fatalf("AddCIDR: %v", err)
	}
	if !slices.Contains(added.CIDRs, netip.MustParsePrefix("10.0.22.0/24")) {
		t.Errorf("AddCIDR networks %v", added.CIDRs)
	}
	if again, err := svc.AddCIDR(ctx, acct.ID, netip.MustParsePrefix("10.0.22.0/24")); err != nil || len(again.CIDRs) != 3 {
		t.Errorf("adding an existing network: %v, %v", again.CIDRs, err)
	}
	_, err = svc.AddCIDR(ctx, acct.ID, netip.MustParsePrefix("2001:db8::/32"))
	expectConflict(t, err, labels.ErrCIDRTaken)
	removed, err := svc.RemoveCIDR(ctx, acct.ID, netip.MustParsePrefix("10.0.21.7/24"))
	if err != nil {
		t.Fatalf("RemoveCIDR: %v", err)
	}
	if !slices.Equal(removed.CIDRs, prefixes("10.0.22.0/24", "2001:db8:21::/48")) {
		t.Errorf("RemoveCIDR networks %v", removed.CIDRs)
	}
	if _, err = svc.RemoveCIDR(ctx, acct.ID, netip.MustParsePrefix("10.9.9.0/24")); !errors.Is(err, labels.ErrNotFound) {
		t.Errorf("remove a network the label doesn't have: %v", err)
	}
	if _, err := svc.RemoveCIDR(ctx, acct.ID, netip.MustParsePrefix("10.0.22.0/24")); err != nil {
		t.Fatal(err)
	}
	_, err = svc.RemoveCIDR(ctx, acct.ID, netip.MustParsePrefix("2001:db8:21::/48"))
	expectInvalid(t, err) // the last network

	// A network freed by one label can be taken by another.
	if _, err := svc.AddCIDR(ctx, office.ID, netip.MustParsePrefix("10.0.21.0/24")); err != nil {
		t.Errorf("take a freed network: %v", err)
	}

	// A fresh Service sees the same labels.
	other := testService(t, store)
	if l, ok := other.LookupByName("ÄRZTE"); !ok || l.Name != "Ärzte" {
		t.Errorf("reloaded LookupByName(ÄRZTE) = %+v, %v", l, ok)
	}
	if got, want := other.List(), svc.List(); !slices.EqualFunc(got, want, equalLabels) {
		t.Errorf("reloaded labels differ:\n%v\n%v", got, want)
	}

	if err := svc.Delete(ctx, acct.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok := svc.Get(acct.ID); ok {
		t.Error("deleted label still exists")
	}
	if err := svc.Delete(ctx, acct.ID); !errors.Is(err, labels.ErrNotFound) {
		t.Errorf("delete twice: %v", err)
	}
	if _, err := svc.Create(ctx, labels.NewLabel{Name: "Finance", CIDRs: prefixes("2001:db8:21::/48")}); err != nil {
		t.Errorf("reuse a deleted label's name and network: %v", err)
	}
}

func equalLabels(a, b labels.Label) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Description == b.Description &&
		slices.Equal(a.CIDRs, b.CIDRs) && a.CreatedAt.Equal(b.CreatedAt) && a.UpdatedAt.Equal(b.UpdatedAt)
}

func TestService(t *testing.T) {
	exerciseService(t, labelstest.NewStore())
}

// hidingStore can hide every label from the Service's snapshot, so that
// only the store's own constraints can catch conflicts.
type hidingStore struct {
	labels.Store
	hidden bool
}

func (s *hidingStore) ListLabels(ctx context.Context) ([]labels.Label, error) {
	if s.hidden {
		return nil, nil
	}
	return s.Store.ListLabels(ctx)
}

// exerciseConstraints checks that a store rejects conflicts that the
// Service's snapshot missed, as can happen if the database is changed by
// another process.
func exerciseConstraints(t *testing.T, store labels.Store) {
	ctx := context.Background()
	hiding := &hidingStore{Store: store}
	svc := testService(t, hiding)
	if _, err := svc.Create(ctx, labels.NewLabel{Name: "Office", CIDRs: prefixes("10.0.0.0/8", "2001:db8::/32")}); err != nil {
		t.Fatal(err)
	}
	lab, err := svc.Create(ctx, labels.NewLabel{Name: "Lab", CIDRs: prefixes("192.168.0.0/16")})
	if err != nil {
		t.Fatal(err)
	}
	hiding.hidden = true
	if err := svc.Load(ctx); err != nil {
		t.Fatal(err)
	}

	_, err = svc.Create(ctx, labels.NewLabel{Name: "OFFICE", CIDRs: prefixes("172.16.0.0/12")})
	expectConflict(t, err, labels.ErrNameTaken)
	_, err = svc.Create(ctx, labels.NewLabel{Name: "Other", CIDRs: prefixes("172.16.0.0/12", "2001:db8::/32")})
	expectConflict(t, err, labels.ErrCIDRTaken)
	if want := `2001:db8::/32 already belongs to the subnet label "Office"`; err.Error() != want {
		t.Errorf("message %q, want %q", err, want)
	}

	// A failed change leaves the label as it was.
	err = store.UpdateLabel(ctx, lab.ID, labels.Update{Name: ptr("Lab 2"), CIDRs: prefixes("172.16.0.0/12", "10.0.0.0/8")}, lab.CreatedAt)
	expectConflict(t, err, labels.ErrCIDRTaken)
	all, err := store.ListLabels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("store has %d labels after failed changes, want 2", len(all))
	}
	for _, l := range all {
		if l.ID == lab.ID && (l.Name != "Lab" || !slices.Equal(l.CIDRs, lab.CIDRs)) {
			t.Errorf("failed update left %+v", l)
		}
	}
}

func TestStoreConstraints(t *testing.T) {
	exerciseConstraints(t, labelstest.NewStore())
}

// failingStore fails ListLabels while broken is set.
type failingStore struct {
	labels.Store
	broken bool
}

func (s *failingStore) ListLabels(ctx context.Context) ([]labels.Label, error) {
	if s.broken {
		return nil, errors.New("database unavailable")
	}
	return s.Store.ListLabels(ctx)
}

func TestReloadFailureAfterWrite(t *testing.T) {
	ctx := context.Background()
	store := &failingStore{Store: labelstest.NewStore()}
	svc := testService(t, store)

	// The write is committed even though the reload after it fails.
	store.broken = true
	office, err := svc.Create(ctx, labels.NewLabel{Name: "Office", CIDRs: prefixes("10.0.0.0/8")})
	if err != nil {
		t.Fatalf("Create with failing reload: %v", err)
	}
	if office.ID == 0 || office.Name != "Office" || !slices.Equal(office.CIDRs, prefixes("10.0.0.0/8")) || office.CreatedAt.IsZero() {
		t.Errorf("Create returned %+v", office)
	}
	if len(svc.List()) != 0 {
		t.Error("snapshot changed although the reload failed")
	}

	// The next write reloads first, so it sees the label.
	store.broken = false
	_, err = svc.Create(ctx, labels.NewLabel{Name: "office", CIDRs: prefixes("192.168.0.0/16")})
	expectConflict(t, err, labels.ErrNameTaken)
	if _, ok := svc.Get(office.ID); !ok {
		t.Error("label missing after the snapshot was refreshed")
	}

	store.broken = true
	renamed, err := svc.Update(ctx, office.ID, labels.Update{Name: ptr("HQ")})
	if err != nil || renamed.Name != "HQ" || !slices.Equal(renamed.CIDRs, office.CIDRs) || !renamed.UpdatedAt.After(office.UpdatedAt) {
		t.Errorf("Update with failing reload = %+v, %v", renamed, err)
	}
	if err := svc.Delete(ctx, office.ID); err != nil {
		t.Errorf("Delete with failing reload: %v", err)
	}

	// While the store is down, writes fail rather than use stale data.
	if _, err := svc.Create(ctx, labels.NewLabel{Name: "Lab", CIDRs: prefixes("172.16.0.0/12")}); err == nil {
		t.Error("Create succeeded with a stale snapshot and a failing store")
	}

	// Once the store is back, a reload (as Run does) catches up.
	store.broken = false
	if err := svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if len(svc.List()) != 0 {
		t.Errorf("labels after reload: %v", svc.List())
	}
}

func TestServiceStartsEmpty(t *testing.T) {
	svc := labels.NewService(labelstest.NewStore(), labels.Options{})
	if svc.Snapshot().Version() != 0 || len(svc.List()) != 0 {
		t.Error("new Service is not empty")
	}
	if _, ok := svc.Match(netip.MustParseAddr("10.0.0.1")); ok {
		t.Error("new Service matched an address")
	}
}
