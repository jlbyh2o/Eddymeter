package auth

import (
	"fmt"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestLimiter() (*limiter, *clock) {
	c := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	return newLimiter(LimitPolicy{FreeAttempts: 3, BaseDelay: time.Second, MaxDelay: 8 * time.Second, ResetAfter: time.Hour}, c.now), c
}

func TestLimiterAllowsFreeAttempts(t *testing.T) {
	l, _ := newTestLimiter()
	for i := range 3 {
		if wait := l.begin("alice"); wait != 0 {
			t.Fatalf("attempt %d: wait %v, want 0", i+1, wait)
		}
	}
	if wait := l.wait("alice"); wait != 0 {
		t.Errorf("after free attempts: wait %v, want 0", wait)
	}
}

func TestLimiterBacksOffExponentially(t *testing.T) {
	l, c := newTestLimiter()
	for range 3 {
		l.begin("alice")
	}
	for _, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second} {
		if wait := l.begin("alice"); wait != 0 {
			t.Fatalf("attempt after waiting: wait %v, want 0", wait)
		}
		if got := l.begin("alice"); got != want {
			t.Fatalf("locked attempt: wait %v, want %v", got, want)
		}
		c.advance(want)
	}
}

func TestLimiterKeysAreIndependent(t *testing.T) {
	l, _ := newTestLimiter()
	for range 4 {
		l.begin("alice")
	}
	if l.wait("alice") == 0 {
		t.Error("alice is not locked out")
	}
	if l.wait("bob") != 0 {
		t.Error("bob is locked out")
	}
}

func TestLimiterResetsAfterQuietPeriod(t *testing.T) {
	l, c := newTestLimiter()
	for range 4 {
		l.begin("alice")
	}
	c.advance(time.Hour)
	for i := range 3 {
		if wait := l.begin("alice"); wait != 0 {
			t.Fatalf("attempt %d after reset: wait %v", i+1, wait)
		}
	}
}

func TestLimiterForgiveAndReset(t *testing.T) {
	l, _ := newTestLimiter()
	for range 4 {
		l.begin("alice")
	}
	l.forgive("alice")
	if wait := l.wait("alice"); wait != 0 {
		t.Errorf("after forgiving the attempt past the limit: wait %v, want 0", wait)
	}
	l.begin("alice")
	l.reset("alice")
	if _, ok := l.entries["alice"]; ok {
		t.Error("reset left an entry")
	}
}

func TestLimiterBoundsMemory(t *testing.T) {
	l, c := newTestLimiter()
	for i := range maxLimiterEntries + 50 {
		l.begin(fmt.Sprintf("user%d", i))
		c.advance(time.Millisecond)
	}
	if n := len(l.entries); n > maxLimiterEntries {
		t.Errorf("%d entries, want at most %d", n, maxLimiterEntries)
	}
	if _, ok := l.entries["user0"]; ok {
		t.Error("the oldest entry was not evicted")
	}
}

func TestLimiterEvictionKeepsLockouts(t *testing.T) {
	l, c := newTestLimiter()
	for range 4 {
		l.begin("victim")
	}
	if l.wait("victim") == 0 {
		t.Fatal("victim is not locked out")
	}
	for i := range maxLimiterEntries + 50 {
		l.begin(fmt.Sprintf("flood%d", i))
		c.advance(time.Microsecond)
	}
	if l.wait("victim") == 0 {
		t.Error("flooding the limiter cleared an active lockout")
	}
}

func TestLimiterPrune(t *testing.T) {
	l, c := newTestLimiter()
	l.begin("alice")
	c.advance(2 * time.Hour)
	l.prune()
	if len(l.entries) != 0 {
		t.Errorf("%d entries after prune, want 0", len(l.entries))
	}
}

func TestClientKey(t *testing.T) {
	tests := map[string]string{
		"192.0.2.10:51234":           "192.0.2.10",
		"[2001:db8:1:2:3:4:5:6]:443": "2001:db8:1:2::/64",
		"[2001:db8:1:2:ffff::1]:443": "2001:db8:1:2::/64",
		"[::ffff:192.0.2.10]:80":     "192.0.2.10",
		"[fe80::1%eth0]:80":          "fe80::/64",
		"192.0.2.10":                 "192.0.2.10",
		"not an address":             "not an address",
	}
	for in, want := range tests {
		if got := clientKey(in); got != want {
			t.Errorf("clientKey(%q) = %q, want %q", in, got, want)
		}
	}
}
