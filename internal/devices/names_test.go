package devices_test

import (
	"cmp"
	"context"
	"slices"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/devices"
	"github.com/jlbyh2o/Flowalyzer/internal/devices/devicestest"
)

func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestNamesListNamedDevices(t *testing.T) {
	ctx := context.Background()
	s, _ := newService(t, devicestest.NewStore())
	first := s.Names()
	if first.Version() != 1 || len(first.Entries()) != 0 {
		t.Fatalf("after Load: version %d, entries %v; want 1 and none", first.Version(), first.Entries())
	}

	// A new pending device has no name to publish.
	s.ExporterDiscovered(exporterA)
	s.ExporterDiscovered(exporterB)
	if err := s.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if s.Names() != first || isClosed(first.Replaced()) {
		t.Fatal("pending devices replaced the name snapshot")
	}

	a := approve(t, s, exporterA, "Main Router")
	b := approve(t, s, exporterB, "Branch")
	snap := s.Names()
	if !isClosed(first.Replaced()) || snap.Version() <= first.Version() {
		t.Fatal("approval did not replace the name snapshot")
	}
	want := byID(devices.NameEntry{ID: a.ID, Name: "Main Router"}, devices.NameEntry{ID: b.ID, Name: "Branch"})
	if got := snap.Entries(); !slices.Equal(got, want) {
		t.Fatalf("entries %v, want %v", got, want)
	}

	// A change that doesn't touch names keeps the snapshot.
	if _, err := s.SetVendorHint(ctx, a.ID, devices.VendorMikroTik); err != nil {
		t.Fatal(err)
	}
	if s.Names() != snap {
		t.Fatal("a vendor hint change replaced the name snapshot")
	}

	if _, err := s.Rename(ctx, a.ID, "Core"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ignore(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	// An ignored device keeps its name, so its earlier flows stay named.
	want = byID(devices.NameEntry{ID: a.ID, Name: "Core"}, devices.NameEntry{ID: b.ID, Name: "Branch"})
	if got := s.Names().Entries(); !slices.Equal(got, want) {
		t.Fatalf("after rename and ignore: %v, want %v", got, want)
	}
	if err := s.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if got, want := s.Names().Entries(), []devices.NameEntry{{ID: b.ID, Name: "Branch"}}; !slices.Equal(got, want) {
		t.Fatalf("after delete: %v, want %v", got, want)
	}
}

// byID returns entries ordered by device ID, the order Entries uses. IDs are
// assigned in discovery order, which the test doesn't control.
func byID(entries ...devices.NameEntry) []devices.NameEntry {
	slices.SortFunc(entries, func(x, y devices.NameEntry) int { return cmp.Compare(x.ID, y.ID) })
	return entries
}
