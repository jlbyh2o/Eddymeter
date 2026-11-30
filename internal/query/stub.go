package query

import (
	"slices"
	"strings"
)

// WithoutDictionaries rewrites SQL built by this package (a compiled
// filter's Where or a GroupExpr) so that it reads every dictionary for which
// missing returns true as if it were empty: each lookup becomes the
// attribute's default (an empty string or 0). It returns the new SQL and the
// names of the dictionaries it stubbed out, sorted.
//
// This lets reports run before Flowalyzer has created the dictionaries, with
// the meaning an empty dictionary has: without an interface dictionary every
// interface is unassigned (so direction is router or unknown), and without a
// subnet dictionary no address has a label.
func WithoutDictionaries(sql string, missing func(name string) bool) (string, []string) {
	var (
		b       strings.Builder
		stubbed []string
	)
	rest := sql
	for {
		i := strings.Index(rest, "dictGet")
		if i < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:i])
		call := rest[i:]
		open := strings.IndexByte(call, '(')
		end := closingParen(call, open)
		if open < 0 || end < 0 {
			b.WriteString(call)
			break
		}
		typ := call[len("dictGet"):open]
		name, ok := quotedArg(call[open+1:])
		if !ok || !missing(name) {
			b.WriteString(call[:open+1])
			rest = call[open+1:]
			continue
		}
		if !slices.Contains(stubbed, name) {
			stubbed = append(stubbed, name)
		}
		if typ == "String" {
			b.WriteString("''")
		} else {
			b.WriteString("to" + typ + "(0)")
		}
		rest = call[end+1:]
	}
	slices.Sort(stubbed)
	return b.String(), stubbed
}

// quotedArg returns the string literal at the start of s ('name'), after
// spaces.
func quotedArg(s string) (string, bool) {
	s = strings.TrimLeft(s, " ")
	if !strings.HasPrefix(s, "'") {
		return "", false
	}
	end := strings.IndexByte(s[1:], '\'')
	if end < 0 {
		return "", false
	}
	return s[1 : end+1], true
}

// closingParen returns the index of the parenthesis that closes the one at
// open, skipping string literals, or -1.
func closingParen(s string, open int) int {
	if open < 0 {
		return -1
	}
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '\'':
			for i++; i < len(s) && s[i] != '\''; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}
