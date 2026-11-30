package query

import (
	"strings"
	"unicode/utf8"
)

// Limits that protect the parser and ClickHouse from pathological input.
const (
	MaxTextLength  = 4096 // bytes of filter text
	MaxComparisons = 200
	MaxDepth       = 32 // nesting of parentheses and not
	MaxListValues  = 1000
)

// Parse parses filter text into an unchecked AST. Values are as written
// (KindBare, KindQuoted, or KindNone); Engine.Check types them and resolves
// names. Parsing stops at the first syntax error, which is returned as the
// only problem. Empty text (or only whitespace) is a valid filter with a nil
// Expr.
func Parse(text string) (*Filter, []Problem) {
	f, p := parse(text)
	if p != nil {
		return nil, toUTF16(text, []Problem{*p})
	}
	return f, nil
}

// parse is Parse with byte offsets in the problem.
func parse(text string) (*Filter, *Problem) {
	if len(text) > MaxTextLength {
		start := MaxTextLength
		for start > 0 && !utf8.RuneStart(text[start]) {
			start--
		}
		p := errorAt(CodeTooComplex, Span{start, len(text)},
			"This filter is too long: %d bytes; the limit is %d.", len(text), MaxTextLength)
		return nil, &p
	}
	if !utf8.ValidString(text) {
		i := 0
		for i < len(text) {
			r, size := utf8.DecodeRuneInString(text[i:])
			if r == utf8.RuneError && size <= 1 {
				break
			}
			i += size
		}
		p := errorAt(CodeUnexpectedChar, Span{i, i + 1}, "Unexpected character (invalid UTF-8).")
		return nil, &p
	}
	ps := &parser{text: text, toks: lex(text)}
	f, err := ps.parseFilter()
	if err != nil {
		return nil, err
	}
	return f, nil
}

type parser struct {
	text  string
	toks  []token
	pos   int
	depth int
	cmps  int
}

// syntaxError is a panic payload that carries the first syntax error out of
// the recursive descent.
type syntaxError struct{ p Problem }

func (ps *parser) fail(p Problem) {
	panic(syntaxError{p})
}

func (ps *parser) peek() token {
	return ps.toks[ps.pos]
}

func (ps *parser) next() token {
	t := ps.toks[ps.pos]
	if t.kind == tokError {
		ps.fail(t.problem)
	}
	if t.kind != tokEOF {
		ps.pos++
	}
	return t
}

// at reports whether the next token is the keyword kw.
func (ps *parser) atKeyword(kw string) bool {
	t := ps.peek()
	return t.kind == tokKeyword && t.text == kw
}

func (ps *parser) parseFilter() (f *Filter, perr *Problem) {
	defer func() {
		if r := recover(); r != nil {
			se, ok := r.(syntaxError)
			if !ok {
				panic(r)
			}
			f, perr = nil, &se.p
		}
	}()
	if ps.peek().kind == tokEOF {
		return &Filter{}, nil
	}
	e := ps.parseOr()
	t := ps.peek()
	switch t.kind {
	case tokEOF:
	case tokRParen:
		ps.fail(errorAt(CodeExpected, t.span, "Unexpected `)`: there is no `(` to close."))
	default:
		ps.failJoin(t)
	}
	if ps.cmps > MaxComparisons {
		p := errorAt(CodeTooComplex, Span{0, len(ps.text)},
			"This filter has %d conditions; the limit is %d.", ps.cmps, MaxComparisons)
		return nil, &p
	}
	return &Filter{Expr: normalize(e)}, nil
}

// failJoin reports a token found where `and`, `or`, `)`, or the end was
// expected.
func (ps *parser) failJoin(t token) {
	if t.kind == tokError {
		ps.fail(t.problem)
	}
	if t.kind == tokWord || t.kind == tokString || t.kind == tokLParen {
		p := errorAt(CodeMissingAnd, t.span, "Expected `and` or `or` before %s.", ps.describe(t)).
			withFix(Span{t.span.Start, t.span.Start}, "and ")
		// "name = Google LLC": the stray word is probably the rest of a
		// name with spaces.
		if prev := ps.toks[ps.pos-1]; (prev.kind == tokWord || prev.kind == tokString) && t.kind != tokLParen {
			after := ps.toks[ps.pos+1]
			opKeyword := after.kind == tokKeyword && (after.text == kwNot || after.text == kwIn ||
				after.text == kwContains || after.text == kwWithin)
			if after.kind != tokOp && !opKeyword {
				joined := ps.text[prev.span.Start:t.span.End]
				if prev.kind == tokWord {
					p = p.withHint("To use a name with spaces, put it in quotes: %s.", quote(joined)).
						withFix(Span{prev.span.Start, t.span.End}, quote(joined))
				}
			}
		}
		ps.fail(p)
	}
	ps.fail(errorAt(CodeExpected, t.span, "Expected `and` or `or` before %s.", ps.describe(t)))
}

func (ps *parser) describe(t token) string {
	switch t.kind {
	case tokEOF:
		return "the end of the filter"
	case tokString:
		return ps.text[t.span.Start:t.span.End]
	}
	return "`" + ps.text[t.span.Start:t.span.End] + "`"
}

func (ps *parser) enter(t token) {
	ps.depth++
	if ps.depth > MaxDepth {
		ps.fail(errorAt(CodeTooComplex, t.span, "This filter is nested more than %d levels deep.", MaxDepth))
	}
}

func (ps *parser) parseOr() Expr {
	terms := []Expr{ps.parseAnd()}
	for ps.atKeyword(kwOr) {
		ps.next()
		terms = append(terms, ps.parseAnd())
	}
	if len(terms) == 1 {
		return terms[0]
	}
	return &Or{Terms: terms}
}

func (ps *parser) parseAnd() Expr {
	terms := []Expr{ps.parseUnary()}
	for ps.atKeyword(kwAnd) {
		ps.next()
		terms = append(terms, ps.parseUnary())
	}
	if len(terms) == 1 {
		return terms[0]
	}
	return &And{Terms: terms}
}

func (ps *parser) parseUnary() Expr {
	if ps.atKeyword(kwNot) {
		t := ps.next()
		ps.enter(t)
		x := ps.parseUnary()
		ps.depth--
		return &Not{X: x, Span: t.span}
	}
	return ps.parsePrimary()
}

func (ps *parser) parsePrimary() Expr {
	t := ps.peek()
	if t.kind == tokLParen {
		ps.next()
		ps.enter(t)
		e := ps.parseOr()
		ps.depth--
		switch c := ps.peek(); c.kind {
		case tokRParen:
			ps.next()
		case tokEOF:
			ps.fail(errorAt(CodeExpected, c.span, "Expected `)` to close the `(` at column %d.", column(ps.text, t.span.Start)).
				withFix(c.span, ")"))
		default:
			ps.failJoin(c)
		}
		return e
	}
	return ps.parseComparison()
}

// isFieldName reports whether s is syntactically a field name:
// [a-z][a-z0-9_]* segments joined by dots, in any letter case.
func isFieldName(s string) bool {
	for seg := range strings.SplitSeq(s, ".") {
		if seg == "" {
			return false
		}
		for i := 0; i < len(seg); i++ {
			c := seg[i] | 0x20 // ASCII lowercase
			letter := c >= 'a' && c <= 'z'
			if i == 0 && !letter {
				return false
			}
			digit := seg[i] >= '0' && seg[i] <= '9'
			if !letter && !digit && seg[i] != '_' {
				return false
			}
		}
	}
	return true
}

func (ps *parser) parseComparison() Expr {
	t := ps.next()
	switch {
	case t.kind == tokWord && isFieldName(t.text):
	case t.kind == tokEOF:
		ps.fail(errorAt(CodeExpected, t.span, "Expected a condition, such as `src.port = 443`."))
	case t.kind == tokKeyword:
		ps.fail(errorAt(CodeExpected, t.span, "Expected a condition before `%s`.", t.text))
	case t.kind == tokRParen:
		ps.fail(errorAt(CodeExpected, t.span, "Expected a condition before `)`."))
	case t.kind == tokWord || t.kind == tokString:
		ps.fail(errorAt(CodeExpected, t.span, "Expected a field name, not %s.", ps.describe(t)).
			withHint("A condition starts with a field, as in `addr = 192.0.2.1`."))
	default:
		ps.fail(errorAt(CodeExpected, t.span, "Expected a field name before %s.", ps.describe(t)))
	}
	ps.cmps++
	cmp := &Cmp{Field: strings.ToLower(t.text), FieldSpan: t.span}

	op := ps.peek()
	switch {
	case op.kind == tokOp:
		ps.next()
		cmp.Op, cmp.OpSpan = Op(op.text), op.span
		if ps.peek().kind == tokLParen {
			ps.failListNeedsIn(cmp, op)
		}
		cmp.Values = []Value{ps.parseValue(op)}
	case op.kind == tokKeyword && op.text == kwNot:
		ps.next()
		kw := ps.peek()
		if kw.kind != tokKeyword || (kw.text != kwIn && kw.text != kwContains && kw.text != kwWithin) {
			ps.fail(errorAt(CodeExpected, kw.span, "Expected `in`, `contains`, or `within` after `not`.").
				withHint("To negate a whole condition, put `not` before it: `not %s = …`.", cmp.Field))
		}
		ps.next()
		cmp.OpSpan = Span{op.span.Start, kw.span.End}
		ps.parseKeywordOp(cmp, kw, true)
	case op.kind == tokKeyword && (op.text == kwIn || op.text == kwContains || op.text == kwWithin):
		ps.next()
		cmp.OpSpan = op.span
		ps.parseKeywordOp(cmp, op, false)
	default:
		if op.kind == tokError {
			ps.next() // reports it
		}
		ps.fail(errorAt(CodeExpected, op.span, "Expected an operator after `%s`, such as `=`, `!=`, or `in`.",
			ps.text[t.span.Start:t.span.End]))
	}
	return cmp
}

func (ps *parser) failListNeedsIn(cmp *Cmp, op token) {
	switch Op(op.text) {
	case OpEq, OpNe:
		word := "in"
		if op.text == "!=" {
			word = "not in"
		}
		ps.fail(errorAt(CodeListNeedsIn, op.span, "Use `%s` to compare with a list: `%s %s (…)`.", word, cmp.Field, word).
			withFix(op.span, word).withHint("`%s` takes a single value.", op.text))
	default:
		ps.fail(errorAt(CodeExpected, ps.peek().span, "`%s` takes a single value, not a list.", op.text))
	}
}

func (ps *parser) parseKeywordOp(cmp *Cmp, kw token, negated bool) {
	switch kw.text {
	case kwIn:
		cmp.Op = OpIn
		if negated {
			cmp.Op = OpNotIn
		}
		if ps.peek().kind != tokLParen {
			v := ps.peek()
			p := errorAt(CodeExpected, v.span, "Expected a list in parentheses after `%s`, such as `(80, 443)`.", cmp.Op)
			if v.kind == tokWord || v.kind == tokString {
				p = p.withFix(v.span, "("+ps.text[v.span.Start:v.span.End]+")")
			}
			ps.fail(p)
		}
		cmp.Values = ps.parseList()
	case kwContains:
		cmp.Op = OpContains
		if negated {
			cmp.Op = OpNotContains
		}
		if ps.peek().kind == tokLParen {
			ps.fail(errorAt(CodeExpected, ps.peek().span, "`contains` takes a single value, not a list."))
		}
		cmp.Values = []Value{ps.parseValue(kw)}
	case kwWithin:
		cmp.Op = OpWithin
		if negated {
			cmp.Op = OpNotWithin
		}
		if ps.peek().kind == tokLParen {
			cmp.Values = ps.parseList()
		} else {
			cmp.Values = []Value{ps.parseValue(kw)}
		}
	}
}

func (ps *parser) parseValue(after token) Value {
	t := ps.peek()
	switch t.kind {
	case tokWord:
		ps.next()
		return Value{Kind: KindBare, Str: t.text, Span: t.span}
	case tokString:
		ps.next()
		return Value{Kind: KindQuoted, Str: t.text, Span: t.span}
	case tokKeyword:
		if t.text == kwNone {
			ps.next()
			return Value{Kind: KindNone, Span: t.span}
		}
		word := ps.text[t.span.Start:t.span.End]
		ps.fail(errorAt(CodeKeywordAsValue, t.span, "`%s` is a keyword. To use it as a name, quote it: %s.", t.text, quote(word)).
			withFix(t.span, quote(word)))
	case tokError:
		ps.next()
	}
	afterText := ps.text[after.span.Start:after.span.End]
	ps.fail(errorAt(CodeExpected, t.span, "Expected a value after `%s`.", afterText))
	return Value{}
}

func (ps *parser) parseList() []Value {
	open := ps.next() // (
	var vals []Value
	for {
		t := ps.peek()
		if t.kind == tokRParen {
			ps.next()
			break
		}
		if t.kind == tokEOF {
			ps.fail(errorAt(CodeExpected, t.span, "Expected `)` to close the list at column %d.", column(ps.text, open.span.Start)).
				withFix(t.span, ")"))
		}
		vals = append(vals, ps.parseValue(open))
		if len(vals) > MaxListValues {
			ps.fail(errorAt(CodeTooComplex, vals[len(vals)-1].Span, "This list has more than %d values.", MaxListValues))
		}
		switch c := ps.peek(); c.kind {
		case tokComma:
			ps.next()
		case tokRParen:
		case tokEOF:
			ps.fail(errorAt(CodeExpected, c.span, "Expected `)` to close the list at column %d.", column(ps.text, open.span.Start)).
				withFix(c.span, ")"))
		case tokError:
			ps.next()
		default:
			ps.fail(errorAt(CodeExpected, c.span, "Expected `,` or `)` before %s.", ps.describe(c)).
				withFix(Span{vals[len(vals)-1].Span.End, c.span.Start}, ", "))
		}
	}
	if len(vals) == 0 {
		ps.fail(errorAt(CodeEmptyList, Span{open.span.Start, ps.toks[ps.pos-1].span.End}, "A list needs at least one value."))
	}
	return vals
}
