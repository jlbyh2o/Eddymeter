package updates

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// releaseServer is a fake GitHub latest-release API.
type releaseServer struct {
	*httptest.Server
	mu       sync.Mutex
	status   int
	body     string
	etag     string
	requests []*http.Request
	count    atomic.Int32
}

func newReleaseServer(t *testing.T) *releaseServer {
	t.Helper()
	s := &releaseServer{status: http.StatusOK}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.requests = append(s.requests, r)
		s.count.Add(1)
		if s.etag != "" && r.Header.Get("If-None-Match") == s.etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if s.etag != "" {
			w.Header().Set("ETag", s.etag)
		}
		w.WriteHeader(s.status)
		_, _ = w.Write([]byte(s.body))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *releaseServer) set(status int, body, etag string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.body, s.etag = status, body, etag
}

func (s *releaseServer) lastRequest() *http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[len(s.requests)-1]
}

func release(tag string) string {
	return `{"tag_name":"` + tag + `","html_url":"https://github.com/jlbyh2o/Flowalyzer/releases/tag/` + tag +
		`","published_at":"2026-11-20T15:04:05Z","draft":false,"prerelease":false,"assets":[]}`
}

// logCounter counts log records at Info level and above.
type logCounter struct {
	mu   sync.Mutex
	msgs []string
}

func (l *logCounter) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelInfo
}
func (l *logCounter) Handle(_ context.Context, r slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.msgs = append(l.msgs, r.Message)
	return nil
}
func (l *logCounter) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *logCounter) WithGroup(string) slog.Handler      { return l }

func (l *logCounter) count(substr string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, m := range l.msgs {
		if strings.Contains(m, substr) {
			n++
		}
	}
	return n
}

func TestCheckFindsANewerRelease(t *testing.T) {
	srv := newReleaseServer(t)
	srv.set(http.StatusOK, release("v1.3.0"), `"abc"`)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	c := New(Options{URL: srv.URL, Current: "1.2.3", Now: func() time.Time { return now },
		Logger: slog.New(slog.DiscardHandler)})

	if st := c.Status(); st.Latest != nil || st.UpdateAvailable || !st.CheckedAt.IsZero() || !st.Enabled {
		t.Fatalf("Status before a check = %+v", st)
	}
	if err := c.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	req := srv.lastRequest()
	if ua := req.Header.Get("User-Agent"); ua != "Flowalyzer/1.2.3" {
		t.Errorf("User-Agent = %q", ua)
	}
	if req.Header.Get("If-None-Match") != "" {
		t.Error("the first request sent If-None-Match")
	}
	st := c.Status()
	want := Release{Version: "1.3.0", Tag: "v1.3.0", URL: "https://github.com/jlbyh2o/Flowalyzer/releases/tag/v1.3.0",
		PublishedAt: time.Date(2026, 11, 20, 15, 4, 5, 0, time.UTC)}
	if st.Latest == nil || *st.Latest != want || !st.UpdateAvailable || !st.CheckedAt.Equal(now) ||
		st.Current != "1.2.3" || st.DevelopmentBuild {
		t.Fatalf("Status = %+v, latest %+v", st, st.Latest)
	}

	// The next check sends the ETag; "not modified" keeps the release.
	now = now.Add(24 * time.Hour)
	if err := c.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := srv.lastRequest().Header.Get("If-None-Match"); got != `"abc"` {
		t.Errorf("If-None-Match = %q", got)
	}
	if st := c.Status(); st.Latest == nil || st.Latest.Version != "1.3.0" || !st.UpdateAvailable || !st.CheckedAt.Equal(now) {
		t.Errorf("Status after not modified = %+v", st)
	}
}

func TestCheckComparesVersions(t *testing.T) {
	tests := []struct {
		current, latest string
		want            bool
	}{
		{"1.2.3", "v1.2.3", false},
		{"1.2.3", "v1.2.2", false},
		{"v1.2.3", "v1.2.4", true},
		{"1.2.3", "v1.10.0", true},
		{"1.3.0-rc.1", "v1.3.0", true},
		{"1.3.0", "v2.0.0", true},
	}
	for _, tt := range tests {
		srv := newReleaseServer(t)
		srv.set(http.StatusOK, release(tt.latest), "")
		c := New(Options{URL: srv.URL, Current: tt.current, Logger: slog.New(slog.DiscardHandler)})
		if err := c.Check(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := c.Status().UpdateAvailable; got != tt.want {
			t.Errorf("current %s, latest %s: UpdateAvailable = %v, want %v", tt.current, tt.latest, got, tt.want)
		}
	}
}

func TestCheckIgnoresReleasesThatAreNotStable(t *testing.T) {
	for _, body := range []string{
		`{"tag_name":"v2.0.0","draft":true}`,
		`{"tag_name":"v2.0.0-rc.1","prerelease":false}`,
		`{"tag_name":"v2.0.0","prerelease":true}`,
		`{"tag_name":"nightly"}`,
		`{"tag_name":"v2.0.0-1-gabc1234"}`,
	} {
		srv := newReleaseServer(t)
		srv.set(http.StatusOK, body, "")
		c := New(Options{URL: srv.URL, Current: "1.0.0", Logger: slog.New(slog.DiscardHandler)})
		if err := c.Check(t.Context()); err != nil {
			t.Fatal(err)
		}
		if st := c.Status(); st.Latest != nil || st.UpdateAvailable || st.CheckedAt.IsZero() {
			t.Errorf("%s: Status = %+v", body, st)
		}
	}

	// A release page outside GitHub isn't linked.
	srv := newReleaseServer(t)
	srv.set(http.StatusOK, `{"tag_name":"v2.0.0","html_url":"https://example.com/phish"}`, "")
	c := New(Options{URL: srv.URL, Current: "1.0.0", Logger: slog.New(slog.DiscardHandler)})
	if err := c.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := c.Status(); st.Latest == nil || st.Latest.URL != "https://github.com/jlbyh2o/Flowalyzer/releases/tag/v2.0.0" {
		t.Errorf("Status = %+v, latest %+v", st, st.Latest)
	}
}

func TestCheckWithNoReleases(t *testing.T) {
	srv := newReleaseServer(t)
	srv.set(http.StatusOK, release("v1.3.0"), "")
	c := New(Options{URL: srv.URL, Current: "1.0.0", Logger: slog.New(slog.DiscardHandler)})
	if err := c.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The release was withdrawn.
	srv.set(http.StatusNotFound, `{"message":"Not Found"}`, "")
	if err := c.Check(t.Context()); err != nil {
		t.Fatalf("Check with no releases: %v", err)
	}
	if st := c.Status(); st.Latest != nil || st.UpdateAvailable {
		t.Errorf("Status = %+v", st)
	}
}

func TestCheckFailsQuietly(t *testing.T) {
	srv := newReleaseServer(t)
	logs := &logCounter{}
	c := New(Options{URL: srv.URL, Current: "1.0.0", Logger: slog.New(logs)})
	srv.set(http.StatusOK, release("v1.1.0"), "")
	if err := c.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if logs.count("new Flowalyzer release is available") != 1 {
		t.Errorf("logs = %v, want the new release logged", logs.msgs)
	}

	// Failures keep what is known and are logged once per change.
	srv.set(http.StatusInternalServerError, "", "")
	for range 3 {
		if err := c.Check(t.Context()); err == nil {
			t.Fatal("Check succeeded on a server error")
		}
	}
	if st := c.Status(); st.Latest == nil || !st.UpdateAvailable {
		t.Errorf("Status after failures = %+v, want the known release kept", st)
	}
	if n := logs.count("could not check"); n != 1 {
		t.Errorf("failure logged %d times, want once", n)
	}

	// Offline.
	srv.Close()
	for range 2 {
		if err := c.Check(t.Context()); err == nil {
			t.Fatal("Check succeeded offline")
		}
	}
	if n := logs.count("could not check"); n != 2 {
		t.Errorf("failure logged %d times, want twice: once per kind of failure", n)
	}
	if logs.count("new Flowalyzer release is available") != 1 {
		t.Errorf("the same release was logged again: %v", logs.msgs)
	}
}

func TestDevelopmentBuildsAreNeverChecked(t *testing.T) {
	srv := newReleaseServer(t)
	srv.set(http.StatusOK, release("v9.0.0"), "")
	for _, v := range []string{"dev", "vm-test", "ci", "1.2.3-4-gabc1234", "1.2.3-dirty"} {
		c := New(Options{URL: srv.URL, Current: v, StartDelay: time.Millisecond, Logger: slog.New(slog.DiscardHandler)})
		if err := c.Check(t.Context()); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		c.Run(ctx) // Returns at once.
		if ctx.Err() != nil {
			t.Errorf("%s: Run waited", v)
		}
		cancel()
		if st := c.Status(); !st.DevelopmentBuild || st.UpdateAvailable || st.Latest != nil {
			t.Errorf("%s: Status = %+v", v, st)
		}
	}
	if n := srv.count.Load(); n != 0 {
		t.Errorf("%d requests for development builds, want none", n)
	}
}

func TestRunChecksOnlyWhileEnabled(t *testing.T) {
	srv := newReleaseServer(t)
	srv.set(http.StatusOK, release("v1.1.0"), "")
	var enabled atomic.Bool
	c := New(Options{
		URL: srv.URL, Current: "1.0.0", Enabled: enabled.Load,
		StartDelay: time.Millisecond, Interval: 20 * time.Millisecond, Jitter: -1,
		Logger: slog.New(slog.DiscardHandler),
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()

	// Off: no requests, and nothing to show.
	time.Sleep(100 * time.Millisecond)
	if n := srv.count.Load(); n != 0 {
		t.Fatalf("%d requests while the check is off", n)
	}
	if st := c.Status(); st.Enabled || st.UpdateAvailable {
		t.Errorf("Status while off = %+v", st)
	}

	// Turned on: it checks at once.
	enabled.Store(true)
	c.Wake()
	waitFor(t, func() bool { return c.Status().UpdateAvailable })

	// And again each interval.
	n := srv.count.Load()
	waitFor(t, func() bool { return srv.count.Load() > n+1 })

	// Turned off again: the requests stop and the notice goes away.
	enabled.Store(false)
	if st := c.Status(); st.UpdateAvailable {
		t.Errorf("Status after turning the check off = %+v", st)
	}
	time.Sleep(30 * time.Millisecond) // Let a check in progress finish.
	n = srv.count.Load()
	time.Sleep(100 * time.Millisecond)
	if got := srv.count.Load(); got != n {
		t.Errorf("%d requests after turning the check off", got-n)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
