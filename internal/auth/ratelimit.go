package auth

import (
	"net/netip"
	"sync"
	"time"
)

// LimitPolicy controls login throttling for one kind of key (a username or a
// client address).
type LimitPolicy struct {
	// FreeAttempts is how many attempts are allowed before delays start.
	FreeAttempts int
	// BaseDelay is the lockout after the first attempt past FreeAttempts. It
	// doubles with each further attempt, up to MaxDelay.
	BaseDelay time.Duration
	MaxDelay  time.Duration
	// ResetAfter forgets a key's failures once this long has passed since its
	// last attempt. It should be longer than MaxDelay.
	ResetAfter time.Duration
}

// Default throttling policies. A username gets a few free attempts, after
// which each attempt doubles the wait, reaching 15 minutes after 14 failures.
// A client address gets more free attempts because several people may share
// one address.
//
// The client address is the connection's remote address. Flowalyzer is meant
// to be reached directly, not through a reverse proxy; behind one, every
// client would share the proxy's address and its limit.
var (
	DefaultUserLimit = LimitPolicy{FreeAttempts: 5, BaseDelay: 2 * time.Second, MaxDelay: 15 * time.Minute, ResetAfter: time.Hour}
	DefaultIPLimit   = LimitPolicy{FreeAttempts: 20, BaseDelay: time.Second, MaxDelay: 15 * time.Minute, ResetAfter: time.Hour}
)

// maxLimiterEntries bounds the memory a flood of distinct usernames or
// addresses can use.
const maxLimiterEntries = 10000

// limiter tracks attempts per key in memory. Every attempt counts as a
// failure when it starts and is forgiven if it succeeds, so a burst of
// concurrent attempts cannot all slip past the check before any is recorded.
type limiter struct {
	policy LimitPolicy
	now    func() time.Time

	mu      sync.Mutex
	entries map[string]*limitEntry
}

type limitEntry struct {
	attempts    int
	last        time.Time
	lockedUntil time.Time
}

func newLimiter(policy LimitPolicy, now func() time.Time) *limiter {
	return &limiter{policy: policy, now: now, entries: map[string]*limitEntry{}}
}

// begin records an attempt for key. If key is locked out it records nothing
// and returns how long the caller must wait.
func (l *limiter) begin(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()

	e := l.entry(key, now)
	if e.lockedUntil.After(now) {
		return e.lockedUntil.Sub(now)
	}
	e.attempts++
	e.last = now
	if over := e.attempts - l.policy.FreeAttempts; over > 0 {
		e.lockedUntil = now.Add(l.delay(over))
	}
	return 0
}

// wait reports how long key is locked out, without recording an attempt.
func (l *limiter) wait(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if e, ok := l.entries[key]; ok && e.lockedUntil.After(now) {
		return e.lockedUntil.Sub(now)
	}
	return 0
}

// forgive undoes one attempt for key after it succeeded.
func (l *limiter) forgive(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[key]
	if !ok {
		return
	}
	e.attempts--
	if e.attempts <= l.policy.FreeAttempts {
		e.lockedUntil = time.Time{}
	}
	if e.attempts <= 0 {
		delete(l.entries, key)
	}
}

// reset forgets every attempt for key.
func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

func (l *limiter) delay(over int) time.Duration {
	d := l.policy.BaseDelay
	for i := 1; i < over && d < l.policy.MaxDelay; i++ {
		d *= 2
	}
	return min(d, l.policy.MaxDelay)
}

// entry returns key's entry, creating it or clearing it if it has expired.
// The caller holds l.mu.
func (l *limiter) entry(key string, now time.Time) *limitEntry {
	if e, ok := l.entries[key]; ok {
		if now.Sub(e.last) >= l.policy.ResetAfter && !e.lockedUntil.After(now) {
			*e = limitEntry{}
		}
		return e
	}
	if len(l.entries) >= maxLimiterEntries {
		l.pruneLocked(now)
	}
	if len(l.entries) >= maxLimiterEntries {
		l.evictLocked(now)
	}
	e := &limitEntry{}
	l.entries[key] = e
	return e
}

// prune removes expired entries.
func (l *limiter) prune() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked(l.now())
}

func (l *limiter) pruneLocked(now time.Time) {
	for key, e := range l.entries {
		if now.Sub(e.last) >= l.policy.ResetAfter && !e.lockedUntil.After(now) {
			delete(l.entries, key)
		}
	}
}

// evictLocked makes room for a new entry. It removes the least recently used
// entry that is not locked out, so flooding the limiter with new keys cannot
// clear an active lockout. If every entry is locked out, it removes the one
// whose lockout ends first.
func (l *limiter) evictLocked(now time.Time) {
	var victim string
	var victimLocked bool
	var victimTime time.Time
	for key, e := range l.entries {
		locked := e.lockedUntil.After(now)
		t := e.last
		if locked {
			t = e.lockedUntil
		}
		if victim == "" || (victimLocked && !locked) || (locked == victimLocked && t.Before(victimTime)) {
			victim, victimLocked, victimTime = key, locked, t
		}
	}
	delete(l.entries, victim)
}

// clientKey returns the throttling key for a client address. IPv6 clients are
// grouped by /64, since one host usually controls a whole /64.
func clientKey(remoteAddr string) string {
	ap, err := netip.ParseAddrPort(remoteAddr)
	var addr netip.Addr
	if err == nil {
		addr = ap.Addr()
	} else if addr, err = netip.ParseAddr(remoteAddr); err != nil {
		return remoteAddr
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		prefix, _ := addr.Prefix(64)
		return prefix.String()
	}
	return addr.String()
}
