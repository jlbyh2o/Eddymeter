// Package audit records who changed Flowalyzer's configuration, and when,
// along with sign-ins, and lets admins page through the record.
//
// Each Entry says when something happened, who did it (the account's ID and
// username, copied when the entry is written so it outlives the account),
// the client address the request came from, a stable dotted action code
// such as "device.approve", what it was done to, and a short summary for
// people. Summaries never contain secrets: callers describe a change by
// what it means, not by the values it carries.
//
// A Service writes entries to a Store, lists them newest first with keyset
// paging, and deletes entries older than the retention period.
package audit

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Limits on entry fields. Longer values are cut short when recorded.
const (
	MaxSummaryLength    = 500 // characters
	MaxActorNameLength  = 100 // characters
	MaxTargetLength     = 200 // characters
	DefaultPageSize     = 50
	MaxPageSize         = 500
	maxActionLength     = 100
	truncationIndicator = "…"
)

// Entry is one audit log record.
type Entry struct {
	// ID is assigned by the store; it is 0 in an entry to record.
	ID int64
	// Time is when it happened. Record sets it to the current time if it
	// is zero. It is stored with microsecond precision.
	Time time.Time
	// ActorID is the account that acted, or 0 for none, such as a failed
	// sign-in.
	ActorID int64
	// ActorName is the account's username when the entry was written. For
	// a failed sign-in it names the account whose username was tried, if
	// one exists.
	ActorName string
	// ClientAddr is the address the request came from; invalid if unknown.
	ClientAddr netip.Addr
	// Action is a stable dotted code, such as "device.approve". Its first
	// part is the kind of thing acted on, so a prefix such as "device."
	// selects every device action.
	Action string
	// TargetType and TargetID name what was acted on, such as "device" and
	// "3". Both may be empty.
	TargetType string
	TargetID   string
	// Summary describes the change for people. It must never contain
	// secrets such as passwords, keys, or SNMP communities.
	Summary string
}

// Actor is who performed an action.
type Actor struct {
	// ID is the account's ID, or 0 for none.
	ID int64
	// Name is the account's username.
	Name string
}

// Target is what an action was performed on.
type Target struct {
	Type string
	ID   string
}

// actionPattern matches action codes: two or more dot-separated lower-case
// words, such as "device.approve" or "settings.reference_data".
var actionPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

// ErrInvalidAction is returned for an action code that is not in dotted
// lower-case form.
var ErrInvalidAction = errors.New("invalid audit action code")

// normalize checks an entry before it is stored and cleans up its text
// fields: control characters are replaced by spaces, and fields longer than
// their limits are cut short.
func (e Entry) normalize(now time.Time) (Entry, error) {
	if len(e.Action) > maxActionLength || !actionPattern.MatchString(e.Action) {
		return e, fmt.Errorf("%w: %q", ErrInvalidAction, e.Action)
	}
	if e.Time.IsZero() {
		e.Time = now
	}
	e.Time = e.Time.UTC().Truncate(time.Microsecond)
	if e.ActorID < 0 {
		e.ActorID = 0
	}
	e.ActorName = cleanText(e.ActorName, MaxActorNameLength)
	e.TargetType = cleanText(e.TargetType, MaxTargetLength)
	e.TargetID = cleanText(e.TargetID, MaxTargetLength)
	e.Summary = cleanText(e.Summary, MaxSummaryLength)
	if e.ClientAddr.IsValid() {
		e.ClientAddr = e.ClientAddr.Unmap().WithZone("")
	}
	return e, nil
}

// cleanText makes s valid UTF-8 on one line, trims it, and cuts it to at
// most limit characters.
func cleanText(s string, limit int) string {
	s = strings.ToValidUTF8(s, "�")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:limit-1])) + truncationIndicator
}

// Query selects entries to list.
type Query struct {
	// Actor, if set, keeps entries whose username matches it, ignoring
	// letter case.
	Actor string
	// ActionPrefix, if set, keeps entries whose action starts with it, such
	// as "device." or "auth.login".
	ActionPrefix string
	// Since and Until, if set, keep entries from Since (inclusive) to
	// Until (exclusive).
	Since, Until time.Time
	// Before, if set, keeps entries older than the cursor: the next page.
	Before Cursor
	// Limit is the page size: DefaultPageSize if 0, at most MaxPageSize.
	Limit int
}

// normalize cleans up a query from a user.
func (q Query) normalize() Query {
	q.Actor = strings.ToLower(strings.TrimSpace(q.Actor))
	q.ActionPrefix = strings.ToLower(strings.TrimSpace(q.ActionPrefix))
	switch {
	case q.Limit <= 0:
		q.Limit = DefaultPageSize
	case q.Limit > MaxPageSize:
		q.Limit = MaxPageSize
	}
	return q
}

// Cursor marks a position in the newest-first order of entries: the last
// entry of a page. Entries are ordered by time, then by ID.
type Cursor struct {
	Time time.Time
	ID   int64
}

// IsZero reports whether c is the zero Cursor, which means the start.
func (c Cursor) IsZero() bool { return c.ID == 0 && c.Time.IsZero() }

// String encodes c for a URL. The zero Cursor encodes as "".
func (c Cursor) String() string {
	if c.IsZero() {
		return ""
	}
	return strconv.FormatInt(c.Time.UnixMicro(), 10) + "_" + strconv.FormatInt(c.ID, 10)
}

// ErrInvalidCursor is returned by ParseCursor for text that String did not
// produce.
var ErrInvalidCursor = errors.New("invalid audit log cursor")

// ParseCursor decodes a cursor made by Cursor.String. "" is the zero
// Cursor.
func ParseCursor(s string) (Cursor, error) {
	if s == "" {
		return Cursor{}, nil
	}
	micros, id, ok := strings.Cut(s, "_")
	if !ok {
		return Cursor{}, ErrInvalidCursor
	}
	us, err1 := strconv.ParseInt(micros, 10, 64)
	n, err2 := strconv.ParseInt(id, 10, 64)
	if err1 != nil || err2 != nil || n <= 0 {
		return Cursor{}, ErrInvalidCursor
	}
	return Cursor{Time: time.UnixMicro(us).UTC(), ID: n}, nil
}

// Page is one page of entries, newest first.
type Page struct {
	Entries []Entry
	// Next is the cursor for the following page, or zero if this is the
	// last one.
	Next Cursor
}

// Retention limits, in days.
const (
	DefaultRetentionDays = 365
	MinRetentionDays     = 1
	MaxRetentionDays     = 3650
)
