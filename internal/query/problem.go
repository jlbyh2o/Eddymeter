package query

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Severity tells whether a problem blocks running a filter.
type Severity string

// Problem severities.
const (
	// SeverityError means the filter can't be run until the problem is fixed.
	SeverityError Severity = "error"
	// SeverityInfo is a notice: the filter runs, but the user should know
	// something about how it was read.
	SeverityInfo Severity = "info"
)

// Problem codes. They are stable identifiers the UI and tests can rely on.
const (
	CodeUnexpectedChar     = "unexpected_char"
	CodeUnterminatedString = "unterminated_string"
	CodeBadEscape          = "bad_escape"
	CodeExpected           = "expected"
	CodeMissingAnd         = "missing_and"
	CodeSymbolOperator     = "symbol_operator"
	CodeKeywordAsValue     = "keyword_as_value"
	CodeUnknownField       = "unknown_field"
	CodeOperatorNotAllowed = "operator_not_allowed"
	CodeListNeedsIn        = "list_needs_in"
	CodeCIDRNeedsWithin    = "cidr_needs_within"
	CodeLabelNeedsWithin   = "label_needs_within"
	CodeBadValue           = "bad_value"
	CodeOutOfRange         = "out_of_range"
	CodeUnknownName        = "unknown_name"
	CodeDeletedEntity      = "deleted_entity"
	CodeTooComplex         = "too_complex"
	CodeEmptyList          = "empty_list"

	// Notices.
	CodeNameMatchesMany    = "name_matches_many"
	CodeIfaceOnManyDevices = "iface_on_many_devices"
	CodeCIDRNormalized     = "cidr_normalized"
	CodeNoNATIPv6          = "no_nat_ipv6"
)

// Problem is an error or a notice about a filter.
//
// Start and End are UTF-16 code unit offsets into the filter text, so a
// browser can underline the range directly. They are both 0 when the problem
// has no position, for example when the filter came from JSON.
type Problem struct {
	Severity Severity `json:"severity"`
	Code     string   `json:"code"`
	Start    int      `json:"start"`
	End      int      `json:"end"`
	Message  string   `json:"message"`
	Hint     string   `json:"hint,omitempty"`
	Fixes    []Fix    `json:"fixes,omitempty"`
}

// Fix is a one-click replacement that resolves a problem: replace the text
// from Start to End (UTF-16 offsets) with Replace.
type Fix struct {
	Start   int    `json:"start"`
	End     int    `json:"end"`
	Replace string `json:"replace"`
}

// String formats the problem for logs and test failures.
func (p Problem) String() string {
	s := fmt.Sprintf("%s %s [%d,%d): %s", p.Severity, p.Code, p.Start, p.End, p.Message)
	if p.Hint != "" {
		s += " " + p.Hint
	}
	return s
}

// HasErrors reports whether any problem is an error.
func HasErrors(problems []Problem) bool {
	for _, p := range problems {
		if p.Severity == SeverityError {
			return true
		}
	}
	return false
}

// ProblemsError is returned by Engine methods that can't proceed because a
// filter has errors.
type ProblemsError struct {
	Problems []Problem
}

func (e *ProblemsError) Error() string {
	var msgs []string
	for _, p := range e.Problems {
		if p.Severity == SeverityError {
			msgs = append(msgs, p.Message)
		}
	}
	return "invalid filter: " + strings.Join(msgs, " ")
}

// Span is a byte range in the filter text. The zero Span means "no
// position".
type Span struct {
	Start, End int
}

// problemAt builds a problem at a byte span. Offsets are converted to UTF-16
// later, by toUTF16.
func problemAt(sev Severity, code string, sp Span, msg string) Problem {
	return Problem{Severity: sev, Code: code, Start: sp.Start, End: sp.End, Message: msg}
}

func errorAt(code string, sp Span, format string, args ...any) Problem {
	return problemAt(SeverityError, code, sp, fmt.Sprintf(format, args...))
}

func noticeAt(code string, sp Span, format string, args ...any) Problem {
	return problemAt(SeverityInfo, code, sp, fmt.Sprintf(format, args...))
}

func (p Problem) withHint(format string, args ...any) Problem {
	p.Hint = fmt.Sprintf(format, args...)
	return p
}

func (p Problem) withFix(sp Span, replace string) Problem {
	p.Fixes = append(p.Fixes, Fix{Start: sp.Start, End: sp.End, Replace: replace})
	return p
}

// toUTF16 converts byte offsets in problems to UTF-16 offsets in text.
func toUTF16(text string, problems []Problem) []Problem {
	if len(problems) == 0 {
		return problems
	}
	conv := func(off int) int {
		if off <= 0 {
			return 0
		}
		off = min(off, len(text))
		n := 0
		for _, r := range text[:off] {
			if r >= 0x10000 && r <= utf8.MaxRune {
				n += 2
			} else {
				n++
			}
		}
		return n
	}
	out := make([]Problem, len(problems))
	for i, p := range problems {
		p.Start, p.End = conv(p.Start), conv(p.End)
		if len(p.Fixes) > 0 {
			fixes := make([]Fix, len(p.Fixes))
			for j, f := range p.Fixes {
				fixes[j] = Fix{Start: conv(f.Start), End: conv(f.End), Replace: f.Replace}
			}
			p.Fixes = fixes
		}
		out[i] = p
	}
	return out
}

// column returns the 1-based character column of a byte offset, for
// messages such as "the ( at column 5".
func column(text string, off int) int {
	return utf8.RuneCountInString(text[:min(off, len(text))]) + 1
}
