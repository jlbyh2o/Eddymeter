package query

import (
	"context"
	"strings"
	"unicode/utf16"
)

// Completion kinds.
const (
	CompleteField    = "field"
	CompleteOperator = "operator"
	CompleteValue    = "value"
	CompleteKeyword  = "keyword"
)

// Completion is what text mode can insert at the cursor: replace the text
// from Start to End (UTF-16 offsets) with one item's Insert.
type Completion struct {
	Start int              `json:"start"`
	End   int              `json:"end"`
	Kind  string           `json:"kind,omitempty"`
	Items []CompletionItem `json:"items"`
}

// CompletionItem is one completion.
type CompletionItem struct {
	Insert string `json:"insert"`
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
	Kind   string `json:"kind"`
}

// completion states: what the grammar expects next.
type expectState int

const (
	expectField expectState = iota
	expectOp
	expectNegOp     // after "field not"
	expectListOpen  // after "in": a "("
	expectValue     // after =, contains, within, ...
	expectListValue // after "(" or "," in a list
	expectListSep   // after a list value: "," or ")"
	expectJoin      // after a comparison: and, or, ")"
	expectUnknown
)

// Complete returns completions at a cursor position (a UTF-16 offset) in
// filter text: field names at the start of a condition, operators after a
// field, values after an operator, and and/or after a condition. It works
// on incomplete text; it never reports problems.
func (e *Engine) Complete(ctx context.Context, text string, cursor, limit int) (*Completion, error) {
	if len(text) > MaxTextLength {
		return &Completion{Items: []CompletionItem{}}, nil
	}
	pos := byteOffset(text, cursor)
	toks := lex(text[:pos])
	before, last := toks[:len(toks)-1], toks[len(toks)-1] // last is EOF or an error

	// The partial token is the word or string being typed at the cursor.
	start, prefix := pos, ""
	switch {
	case last.kind == tokError && last.problem.Code == CodeUnterminatedString:
		start, prefix = last.span.Start, text[last.span.Start+1:pos]
	case last.kind == tokError:
		return &Completion{Start: cursor, End: cursor, Items: []CompletionItem{}}, nil
	case len(before) > 0 && before[len(before)-1].span.End == pos:
		t := before[len(before)-1]
		switch t.kind {
		case tokWord, tokKeyword, tokString:
			before = before[:len(before)-1]
			start, prefix = t.span.Start, t.text
		}
	}
	end := pos
	if start < pos && (text[start] == '"' || text[start] == '\'') {
		// Replace through the closing quote, if there is one after the
		// cursor.
		if last.kind == tokError {
			if i := strings.IndexByte(text[pos:], text[start]); i >= 0 {
				end = pos + i + 1
			}
		}
	} else {
		for end < len(text) && isBareChar(text[end]) {
			end++
		}
	}

	state, field, op := completionState(before)
	out := &Completion{Start: utf16Len(text[:start]), End: utf16Len(text[:end]), Items: []CompletionItem{}}
	if limit <= 0 {
		limit = DefaultSuggestions
	}
	limit = min(limit, MaxSuggestions)
	switch state {
	case expectField:
		out.Kind = CompleteField
		var cands []candidate
		for _, f := range catalog {
			cands = append(cands, candidate{Suggestion{Insert: f.Name, Label: f.Name, Detail: f.Label}, keysOf(f.Name)})
		}
		for _, s := range rankCandidates(cands, prefix, len(cands)) {
			out.Items = append(out.Items, CompletionItem{Insert: s.Insert, Label: s.Label, Detail: s.Detail, Kind: CompleteField})
		}
	case expectOp, expectNegOp:
		out.Kind = CompleteOperator
		f := fieldsByName[field]
		for _, o := range f.Operators {
			text := string(o)
			if state == expectNegOp {
				pos, ok := o.negated()
				if !ok || o == OpNe {
					continue
				}
				text = string(pos)
			}
			if strings.HasPrefix(text, strings.ToLower(prefix)) {
				out.Items = append(out.Items, CompletionItem{Insert: text, Label: text, Detail: OpLabels[o], Kind: CompleteOperator})
			}
		}
	case expectListOpen:
		out.Kind = CompleteKeyword
		if prefix == "" {
			out.Items = append(out.Items, CompletionItem{Insert: "(", Label: "(", Detail: "start a list", Kind: CompleteKeyword})
		}
	case expectValue, expectListValue:
		out.Kind = CompleteValue
		vals, err := e.Values(ctx, field, op, prefix, limit)
		if err != nil {
			return nil, err
		}
		for _, v := range vals {
			out.Items = append(out.Items, CompletionItem{Insert: v.Insert, Label: v.Label, Detail: v.Detail, Kind: CompleteValue})
		}
	case expectJoin, expectListSep:
		out.Kind = CompleteKeyword
		for _, kw := range []string{kwAnd, kwOr} {
			if strings.HasPrefix(kw, strings.ToLower(prefix)) {
				out.Items = append(out.Items, CompletionItem{Insert: kw, Label: kw, Kind: CompleteKeyword})
			}
		}
	}
	return out, nil
}

// completionState runs the grammar over the tokens before the cursor and
// returns what comes next, with the field and operator of the comparison
// being written.
func completionState(toks []token) (expectState, string, Op) {
	state, field, op := expectField, "", Op("")
	for _, t := range toks {
		switch state {
		case expectField:
			switch {
			case t.kind == tokLParen, t.kind == tokKeyword && t.text == kwNot:
			case t.kind == tokWord:
				f, ok := fieldsByName[strings.ToLower(t.text)]
				if !ok {
					return expectUnknown, "", ""
				}
				field, op, state = f.Name, "", expectOp
			default:
				return expectUnknown, "", ""
			}
		case expectOp, expectNegOp:
			neg := state == expectNegOp
			switch {
			case t.kind == tokOp && !neg:
				op, state = Op(t.text), expectValue
			case t.kind == tokKeyword && t.text == kwNot && !neg:
				state = expectNegOp
			case t.kind == tokKeyword && t.text == kwIn:
				op, state = OpIn, expectListOpen
			case t.kind == tokKeyword && (t.text == kwContains || t.text == kwWithin):
				op, state = Op(t.text), expectValue
			default:
				return expectUnknown, "", ""
			}
			if neg && state != expectNegOp {
				op, _ = negate(op)
			}
		case expectListOpen:
			if t.kind != tokLParen {
				return expectUnknown, "", ""
			}
			state = expectListValue
		case expectValue:
			switch {
			case t.kind == tokLParen:
				state = expectListValue
			case t.kind == tokWord, t.kind == tokString, t.kind == tokKeyword && t.text == kwNone:
				state = expectJoin
			default:
				return expectUnknown, "", ""
			}
		case expectListValue:
			switch {
			case t.kind == tokWord, t.kind == tokString, t.kind == tokKeyword && t.text == kwNone:
				state = expectListSep
			case t.kind == tokRParen:
				state = expectJoin
			default:
				return expectUnknown, "", ""
			}
		case expectListSep:
			switch t.kind {
			case tokComma:
				state = expectListValue
			case tokRParen:
				state = expectJoin
			default:
				return expectUnknown, "", ""
			}
		case expectJoin:
			switch {
			case t.kind == tokRParen:
			case t.kind == tokKeyword && (t.text == kwAnd || t.text == kwOr):
				state, field, op = expectField, "", ""
			default:
				return expectUnknown, "", ""
			}
		default:
			return expectUnknown, "", ""
		}
	}
	return state, field, op
}

// byteOffset converts a UTF-16 offset in text to a byte offset, clamped to
// the text and moved back to a character boundary.
func byteOffset(text string, utf16Off int) int {
	if utf16Off <= 0 {
		return 0
	}
	n := 0
	for i, r := range text {
		if n >= utf16Off {
			return i
		}
		n += utf16.RuneLen(r)
	}
	return len(text)
}

// utf16Len returns the length of s in UTF-16 code units.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}
