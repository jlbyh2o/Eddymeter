package namesync

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jlbyh2o/Eddymeter/internal/query"
)

// fakeSource is a Watch whose rows tests can change.
type fakeSource[T any] struct {
	mu      sync.Mutex
	rows    []T
	changed chan struct{}
	reads   int
}

func newFakeSource[T any](rows ...T) *fakeSource[T] {
	return &fakeSource[T]{rows: rows, changed: make(chan struct{})}
}

func (f *fakeSource[T]) watch() ([]T, <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return slices.Clone(f.rows), f.changed
}

func (f *fakeSource[T]) set(rows ...T) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows = rows
	close(f.changed)
	f.changed = make(chan struct{})
}

// fakeWriter records what a Syncer writes.
type fakeWriter struct {
	mu       sync.Mutex
	created  map[string]int
	replaced map[string][][]any // every replace's columns, per dictionary
	fail     error
	notify   chan string
}

func newFakeWriter() *fakeWriter {
	return &fakeWriter{created: map[string]int{}, replaced: map[string][][]any{}, notify: make(chan string, 100)}
}

func (w *fakeWriter) setFail(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fail = err
}

func (w *fakeWriter) create(_ context.Context, d *dictionary) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fail != nil {
		return w.fail
	}
	w.created[d.name]++
	return nil
}

func (w *fakeWriter) replace(_ context.Context, d *dictionary, columns []any, rows int) error {
	w.mu.Lock()
	err := w.fail
	if err == nil {
		for _, c := range columns {
			if n := lenOf(c); n != rows {
				err = errors.New("column length mismatch")
			}
		}
		if err == nil {
			w.replaced[d.name] = append(w.replaced[d.name], columns)
		}
	}
	w.mu.Unlock()
	if err == nil {
		w.notify <- d.name
	}
	return err
}

func lenOf(col any) int {
	switch c := col.(type) {
	case []uint32:
		return len(c)
	case []uint64:
		return len(c)
	case []string:
		return len(c)
	case []uint8:
		return len(c)
	case []netip.Addr:
		return len(c)
	}
	return -1
}

func (w *fakeWriter) replaces(dict string) [][]any {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.replaced[dict])
}

// waitSync waits until dict has been replaced n times in total.
func (w *fakeWriter) waitSync(t *testing.T, dict string, n int) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for len(w.replaces(dict)) < n {
		select {
		case <-w.notify:
		case <-deadline:
			t.Fatalf("%s synced %d times, want %d", dict, len(w.replaces(dict)), n)
		}
	}
}

// waitFor waits until cond holds.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(time.Millisecond)
	}
}

var quiet = slog.New(slog.DiscardHandler)

type fixture struct {
	w       *fakeWriter
	s       *Syncer
	devices *fakeSource[Device]
	ifaces  *fakeSource[Interface]
	subnets *fakeSource[Subnet]
	labels  *fakeSource[Label]
	as      *fakeSource[AS]
}

func start(t *testing.T, debounce time.Duration) *fixture {
	t.Helper()
	f := &fixture{
		w:       newFakeWriter(),
		devices: newFakeSource(Device{ID: 1, Name: "Main Router", Addr: netip.MustParseAddr("192.0.2.1"), DirectionFrom: "addresses"}),
		ifaces:  newFakeSource(Interface{1, 2, "ether2", "LAN", "lan"}),
		subnets: newFakeSource(Subnet{Prefix: netip.MustParsePrefix("10.0.0.0/8"), LabelID: 7, Internal: true}),
		labels:  newFakeSource(Label{7, "Office"}),
		as:      newFakeSource(AS{13335, "Cloudflare"}),
	}
	f.s = newSyncer(f.w, Options{
		Sources: Sources{
			Devices: f.devices.watch, Interfaces: f.ifaces.watch, Subnets: f.subnets.watch,
			Labels: f.labels.watch, ASNames: f.as.watch,
		},
		Debounce: debounce,
		Logger:   quiet,
		RetryMin: time.Millisecond,
		RetryMax: 5 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.s.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return f
}

func TestSyncsEverythingAtStart(t *testing.T) {
	f := start(t, time.Millisecond)
	for _, d := range dictionaries {
		f.w.waitSync(t, d.name, 1)
	}
	// The label's 10.0.0.0/8 replaces the built-in internal network; the
	// other built-in networks follow, internal and without a label.
	builtIn := query.InternalNetworks()
	if got := f.w.replaces(query.DictSubnets)[0]; len(got[0].([]string)) != len(builtIn) ||
		got[0].([]string)[0] != "10.0.0.0/8" || got[1].([]uint32)[0] != 7 || got[1].([]uint32)[1] != 0 ||
		slices.ContainsFunc(got[2].([]uint8), func(s uint8) bool { return s != query.ScopeInternal }) {
		t.Errorf("subnet columns %v", got)
	}
	if got := f.w.replaces(query.DictDevices)[0]; !slices.Equal(got[2].([]netip.Addr), []netip.Addr{netip.MustParseAddr("::ffff:192.0.2.1")}) ||
		!slices.Equal(got[3].([]string), []string{"addresses"}) {
		t.Errorf("device columns %v", got)
	}
	if got := f.w.replaces(query.DictInterfaces)[0]; !slices.Equal(got[4].([]string), []string{"lan"}) {
		t.Errorf("interface columns %v", got)
	}
	waitFor(t, func() bool {
		for _, st := range f.s.Status() {
			want := 1
			if st.Dictionary == query.DictSubnets {
				want = len(builtIn)
			}
			if st.Rows != want || st.SyncedAt.IsZero() || st.Error != "" {
				return false
			}
		}
		return true
	})
	if got := len(f.s.Status()); got != 5 {
		t.Errorf("%d statuses, want 5", got)
	}
}

func TestChangesAreSyncedAndBurstsDebounced(t *testing.T) {
	f := start(t, 50*time.Millisecond)
	f.w.waitSync(t, query.DictLabels, 1)

	// A burst of changes within the debounce delay is copied once, with the
	// latest rows.
	f.labels.set(Label{7, "HQ"})
	f.labels.set(Label{7, "Head Office"}, Label{8, "Guests"})
	f.w.waitSync(t, query.DictLabels, 2)
	time.Sleep(150 * time.Millisecond)
	syncs := f.w.replaces(query.DictLabels)
	if len(syncs) != 2 {
		t.Fatalf("%d syncs after a burst, want 2", len(syncs))
	}
	if got := syncs[1][1].([]string); !slices.Equal(got, []string{"Head Office", "Guests"}) {
		t.Errorf("names %v", got)
	}
	// Other dictionaries weren't touched.
	if n := len(f.w.replaces(query.DictDevices)); n != 1 {
		t.Errorf("devices synced %d times, want 1", n)
	}
	// Removing every row syncs an empty table.
	f.labels.set()
	f.w.waitSync(t, query.DictLabels, 3)
	if got := f.w.replaces(query.DictLabels)[2]; lenOf(got[0]) != 0 {
		t.Errorf("columns %v, want empty", got)
	}
}

func TestRetriesUntilClickHouseIsBack(t *testing.T) {
	w := newFakeWriter()
	w.setFail(errors.New("connection refused"))
	devices := newFakeSource(Device{ID: 1, Name: "Main Router", Addr: netip.MustParseAddr("192.0.2.1"), DirectionFrom: "addresses"})
	s := newSyncer(w, Options{
		Sources:  Sources{Devices: devices.watch},
		Logger:   quiet,
		RetryMin: time.Millisecond, RetryMax: 4 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()

	deadline := time.Now().Add(5 * time.Second)
	for {
		st := s.Status()[0]
		if st.Error != "" {
			if !strings.Contains(st.Error, "connection refused") || st.FailedAt.IsZero() || !st.SyncedAt.IsZero() {
				t.Fatalf("status %+v", st)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no failure reported")
		}
		time.Sleep(time.Millisecond)
	}
	// The source changes while ClickHouse is down; the retry copies the
	// latest rows.
	// (A retry that read the rows before the change may land first; the
	// change then triggers another sync.)
	devices.set(Device{ID: 1, Name: "Core"})
	w.setFail(nil)
	waitFor(t, func() bool {
		syncs := w.replaces(query.DictDevices)
		return len(syncs) > 0 && slices.Equal(syncs[len(syncs)-1][1].([]string), []string{"Core"})
	})
	waitFor(t, func() bool {
		st := s.Status()[0]
		return st.Error == "" && st.FailedAt.IsZero() && !st.SyncedAt.IsZero() && st.Rows == 1
	})
	w.mu.Lock()
	created := w.created[query.DictDevices]
	w.mu.Unlock()
	if created != 1 {
		t.Errorf("dictionary created %d times, want 1", created)
	}
}

func TestNilSourcesSyncEmptyDictionaries(t *testing.T) {
	w := newFakeWriter()
	s := newSyncer(w, Options{Logger: quiet})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	for _, d := range dictionaries {
		w.waitSync(t, d.name, 1)
		cols := w.replaces(d.name)[0]
		if len(cols) != len(d.cols) {
			t.Errorf("%s: %d columns, want %d", d.name, len(cols), len(d.cols))
		}
	}
	cancel()
	<-done
}

func TestPrefixKey(t *testing.T) {
	tests := map[string]string{
		"10.0.0.0/8":             "10.0.0.0/8",
		"10.0.20.7/24":           "10.0.20.0/24",
		"::ffff:10.0.50.0/120":   "10.0.50.0/24",
		"::ffff:0.0.0.0/96":      "0.0.0.0/0",
		"2001:db8:20::/48":       "2001:db8:20::/48",
		"2001:db8:20::1/128":     "2001:db8:20::1/128",
		"::/0":                   "::/0",
		"::ffff:10.0.0.0/88":     "::ff00:0:0/88", // shorter than the mapped range: stays IPv6
		"192.168.1.1/32":         "192.168.1.1/32",
		"2001:db8:aaaa:bbbb::/1": "::/1",
	}
	for in, want := range tests {
		if got := prefixKey(netip.MustParsePrefix(in)); got != want {
			t.Errorf("prefixKey(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestCreateSQLQuotesCredentials(t *testing.T) {
	d := dictionaries[0]
	got := d.createSQL("flows", "flow'user", `p\a'ss`)
	want := `CREATE OR REPLACE DICTIONARY dict_devices (device_id UInt64, name String DEFAULT '', ` +
		`address IPv6 DEFAULT '::', direction_from String DEFAULT '') PRIMARY KEY device_id ` +
		`SOURCE(CLICKHOUSE(DB 'flows' TABLE 'names_devices' USER 'flow\'user' PASSWORD 'p\\a\'ss')) LAYOUT(HASHED()) LIFETIME(0)`
	if got != want {
		t.Errorf("createSQL =\n%s\nwant\n%s", got, want)
	}
}
