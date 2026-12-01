package audit_test

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jlbyh2o/Flowalyzer/internal/audit"
	"github.com/jlbyh2o/Flowalyzer/internal/audit/audittest"
)

func TestMemoryStore(t *testing.T) {
	exerciseStore(t, func(t *testing.T) audit.Store {
		t.Helper()
		return audittest.NewStore()
	})
}

// exerciseStore runs the Service against a store, so the in-memory and
// PostgreSQL stores are held to the same behavior. newStore must return a
// store with no entries for the actors these tests use.
func exerciseStore(t *testing.T, newStore func(t *testing.T) audit.Store) {
	t.Run("RecordAndList", func(t *testing.T) { testRecordAndList(t, newStore(t)) })
	t.Run("Filters", func(t *testing.T) { testFilters(t, newStore(t)) })
	t.Run("Paging", func(t *testing.T) { testPaging(t, newStore(t)) })
	t.Run("Prune", func(t *testing.T) { testPrune(t, newStore(t)) })
}

var base = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

// runID tells this test run's entries apart from earlier runs'.
var runID = time.Now().Format("150405.000000000")

// uniqueActor returns a username no other test uses, so tests that share a
// database don't see each other's entries. Every call in a test returns the
// same name.
func uniqueActor(t *testing.T) string {
	t.Helper()
	return strings.ToLower(strings.NewReplacer("/", "-", " ", "-").Replace(t.Name())) + "-" + runID
}

func testRecordAndList(t *testing.T, store audit.Store) {
	ctx := context.Background()
	svc := audit.NewService(store, audit.Options{Now: func() time.Time { return base }})
	actor := uniqueActor(t)
	err := svc.Record(ctx, audit.Entry{
		ActorID:    7,
		ActorName:  actor,
		ClientAddr: netip.MustParseAddr("::ffff:192.0.2.10"),
		Action:     "device.approve",
		TargetType: "device",
		TargetID:   "3",
		Summary:    "Approved device \"edge\"\nfrom 192.0.2.1",
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	page, err := svc.List(ctx, audit.Query{Actor: actor})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page.Entries) != 1 || !page.Next.IsZero() {
		t.Fatalf("List = %+v, want one entry and no next page", page)
	}
	got := page.Entries[0]
	if got.ID == 0 {
		t.Error("ID was not assigned")
	}
	want := audit.Entry{
		ID: got.ID, Time: base, ActorID: 7, ActorName: actor,
		ClientAddr: netip.MustParseAddr("192.0.2.10"), Action: "device.approve",
		TargetType: "device", TargetID: "3", Summary: `Approved device "edge" from 192.0.2.1`,
	}
	if got != want {
		t.Errorf("entry = %+v\nwant    %+v", got, want)
	}

	// No actor or address.
	if err := svc.Record(ctx, audit.Entry{Action: "auth.login_failed", ActorName: actor}); err != nil {
		t.Fatalf("Record without actor: %v", err)
	}
	page, err = svc.List(ctx, audit.Query{Actor: actor, ActionPrefix: "auth."})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page.Entries) != 1 || page.Entries[0].ActorID != 0 || page.Entries[0].ClientAddr.IsValid() {
		t.Errorf("entry without actor = %+v", page.Entries)
	}
}

func testFilters(t *testing.T, store audit.Store) {
	ctx := context.Background()
	svc := audit.NewService(store, audit.Options{})
	alice, bob := uniqueActor(t)+"-alice", uniqueActor(t)+"-bob"
	record := func(actor, action string, at time.Time) {
		t.Helper()
		if err := svc.Record(ctx, audit.Entry{ActorName: actor, Action: action, Time: at}); err != nil {
			t.Fatalf("Record: %v", err)
		}
	}
	record(alice, "device.approve", base)
	record(alice, "device.delete", base.Add(time.Hour))
	record(bob, "device.rename", base.Add(2*time.Hour))
	record(alice, "devices_x.other", base.Add(3*time.Hour))
	record(alice, "settings.retention", base.Add(4*time.Hour))

	actions := func(q audit.Query) []string {
		t.Helper()
		page, err := svc.List(ctx, q)
		if err != nil {
			t.Fatalf("List(%+v): %v", q, err)
		}
		var out []string
		for _, e := range page.Entries {
			out = append(out, e.Action)
		}
		return out
	}
	check := func(name string, q audit.Query, want ...string) {
		t.Helper()
		if got := actions(q); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}

	check("actor, newest first", audit.Query{Actor: alice},
		"settings.retention", "devices_x.other", "device.delete", "device.approve")
	check("actor ignores case", audit.Query{Actor: " " + strings.ToUpper(bob) + " "}, "device.rename")
	// The underscore in "devices_x" must not act as a wildcard.
	check("prefix", audit.Query{Actor: alice, ActionPrefix: "device."}, "device.delete", "device.approve")
	check("prefix with underscore", audit.Query{Actor: alice, ActionPrefix: "devices_"}, "devices_x.other")
	check("since and until", audit.Query{Actor: alice, Since: base.Add(time.Hour), Until: base.Add(4 * time.Hour)},
		"devices_x.other", "device.delete")
}

func testPaging(t *testing.T, store audit.Store) {
	ctx := context.Background()
	svc := audit.NewService(store, audit.Options{})
	actor := uniqueActor(t)
	// Two entries share each time, so paging must break ties by ID.
	for i := range 7 {
		at := base.Add(time.Duration(i/2) * time.Minute)
		if err := svc.Record(ctx, audit.Entry{ActorName: actor, Action: "device.rename", Time: at}); err != nil {
			t.Fatalf("Record: %v", err)
		}
	}
	var seen []audit.Entry
	q := audit.Query{Actor: actor, Limit: 3}
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("paging does not end")
		}
		page, err := svc.List(ctx, q)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		seen = append(seen, page.Entries...)
		if page.Next.IsZero() {
			break
		}
		if len(page.Entries) != 3 {
			t.Fatalf("a page before the last has %d entries, want 3", len(page.Entries))
		}
		// The cursor survives a round trip through its text form.
		c, err := audit.ParseCursor(page.Next.String())
		if err != nil {
			t.Fatalf("ParseCursor: %v", err)
		}
		q.Before = c
	}
	if len(seen) != 7 {
		t.Fatalf("paged through %d entries, want 7", len(seen))
	}
	for i := 1; i < len(seen); i++ {
		a, b := seen[i-1], seen[i]
		if b.Time.After(a.Time) || b.Time.Equal(a.Time) && b.ID >= a.ID {
			t.Errorf("entries %d and %d are out of order: %+v, %+v", i-1, i, a, b)
		}
	}
}

func testPrune(t *testing.T, store audit.Store) {
	ctx := context.Background()
	now := base.AddDate(0, 0, 100)
	days := 30
	svc := audit.NewService(store, audit.Options{
		Now:           func() time.Time { return now },
		RetentionDays: func() int { return days },
	})
	actor := uniqueActor(t)
	for _, age := range []int{0, 29, 31, 90} {
		at := now.AddDate(0, 0, -age)
		if err := svc.Record(ctx, audit.Entry{ActorName: actor, Action: "device.rename", Time: at}); err != nil {
			t.Fatalf("Record: %v", err)
		}
	}
	if err := svc.Prune(ctx); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	page, err := svc.List(ctx, audit.Query{Actor: actor})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page.Entries) != 2 {
		t.Fatalf("after pruning %d entries are left, want 2 (newer than 30 days): %+v", len(page.Entries), page.Entries)
	}
	for _, e := range page.Entries {
		if now.Sub(e.Time) > 30*24*time.Hour {
			t.Errorf("entry from %v should have been pruned", e.Time)
		}
	}
}

func TestRecordRejectsBadActions(t *testing.T) {
	svc := audit.NewService(audittest.NewStore(), audit.Options{})
	for _, action := range []string{"", "device", "Device.approve", "device.", ".approve", "device approve", "device.approve!"} {
		if err := svc.Record(context.Background(), audit.Entry{Action: action}); !errors.Is(err, audit.ErrInvalidAction) {
			t.Errorf("Record(%q) = %v, want ErrInvalidAction", action, err)
		}
	}
}

func TestRecordLimitsText(t *testing.T) {
	store := audittest.NewStore()
	svc := audit.NewService(store, audit.Options{})
	long := strings.Repeat("é", audit.MaxSummaryLength+50)
	err := svc.Record(context.Background(), audit.Entry{
		Action: "settings.organization", Summary: long, ActorName: strings.Repeat("a", 300) + "\x00",
		TargetID: "bad\xffutf8",
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	e := store.Entries()[0]
	if n := utf8.RuneCountInString(e.Summary); n != audit.MaxSummaryLength || !strings.HasSuffix(e.Summary, "…") {
		t.Errorf("summary has %d characters, want %d ending in an ellipsis", n, audit.MaxSummaryLength)
	}
	if n := utf8.RuneCountInString(e.ActorName); n != audit.MaxActorNameLength {
		t.Errorf("actor name has %d characters, want %d", n, audit.MaxActorNameLength)
	}
	if !utf8.ValidString(e.TargetID) {
		t.Errorf("target ID %q is not valid UTF-8", e.TargetID)
	}
	if e.Time.IsZero() {
		t.Error("time was not set")
	}
}

func TestListPageSize(t *testing.T) {
	store := audittest.NewStore()
	svc := audit.NewService(store, audit.Options{})
	for range audit.DefaultPageSize + 1 {
		if err := svc.Record(context.Background(), audit.Entry{Action: "device.rename"}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := svc.List(context.Background(), audit.Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Entries) != audit.DefaultPageSize || page.Next.IsZero() {
		t.Errorf("default page has %d entries (next %v), want %d and a next page",
			len(page.Entries), page.Next, audit.DefaultPageSize)
	}
	empty, err := svc.List(context.Background(), audit.Query{Actor: "nobody"})
	if err != nil {
		t.Fatal(err)
	}
	if empty.Entries == nil || len(empty.Entries) != 0 {
		t.Errorf("empty page entries = %#v, want an empty slice", empty.Entries)
	}
}

func TestParseCursor(t *testing.T) {
	c := audit.Cursor{Time: base.Add(123 * time.Microsecond), ID: 42}
	got, err := audit.ParseCursor(c.String())
	if err != nil || got != c {
		t.Errorf("ParseCursor(%q) = %v, %v; want %v", c.String(), got, err, c)
	}
	if z, err := audit.ParseCursor(""); err != nil || !z.IsZero() {
		t.Errorf(`ParseCursor("") = %v, %v`, z, err)
	}
	for _, bad := range []string{"x", "1_", "_1", "1_0", "1_-3", "a_b"} {
		if _, err := audit.ParseCursor(bad); !errors.Is(err, audit.ErrInvalidCursor) {
			t.Errorf("ParseCursor(%q) = %v, want ErrInvalidCursor", bad, err)
		}
	}
}

func TestRunPrunes(t *testing.T) {
	store := audittest.NewStore()
	now := base
	svc := audit.NewService(store, audit.Options{Now: func() time.Time { return now }, RetentionDays: func() int { return 1 }})
	if err := svc.Record(context.Background(), audit.Entry{Action: "device.rename", Time: base.AddDate(0, 0, -2)}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		svc.Run(ctx)
		close(done)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for len(store.Entries()) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("Run did not prune the old entry")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
}
