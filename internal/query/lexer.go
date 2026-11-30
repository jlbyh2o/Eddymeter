package query

import (
	"strings"
	"unicode/utf8"
)

type tokenKind uint8

const (
	tokEOF     tokenKind = iota
	tokWord              // bare word: field name or unquoted value
	tokString            // quoted string; text is the unescaped content
	tokKeyword           // and, or, not, in, contains, within, none (text is lowercase)
	tokOp                // = != > < >= <=
	tokLParen            // (
	tokRParen            // )
	tokComma             // ,
	tokError             // a lexical error; problem holds it
)

type token struct {
	kind tokenKind
	text string
	span Span
	// problem is set for tokError.
	problem Problem
}

// Keywords of the language. They are case-insensitive.
const (
	kwAnd      = "and"
	kwOr       = "or"
	kwNot      = "not"
	kwIn       = "in"
	kwContains = "contains"
	kwWithin   = "within"
	kwNone     = "none"
)

var keywords = map[string]bool{
	kwAnd: true, kwOr: true, kwNot: true, kwIn: true, kwContains: true, kwWithin: true, kwNone: true,
}

// isKeyword reports whether s is a keyword in any letter case.
func isKeyword(s string) bool {
	return keywords[strings.ToLower(s)]
}

// isBareChar reports whether c may appear in a bare word.
func isBareChar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	switch c {
	case '_', '.', ':', '/', '+', '-':
		return true
	}
	return false
}

// canBeBare reports whether s can be written without quotes and still be
// read back as the same value.
func canBeBare(s string) bool {
	if s == "" || isKeyword(s) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isBareChar(s[i]) {
			return false
		}
	}
	return true
}

// quote writes s as a quoted string.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return b.String()
}

// quoteIfNeeded writes s bare when possible and quoted otherwise.
func quoteIfNeeded(s string) string {
	if canBeBare(s) {
		return s
	}
	return quote(s)
}

// lex splits text into tokens. Lexical errors become tokError tokens at the
// position where they occur, so the parser reports problems in text order.
// The last token is always tokEOF or tokError.
func lex(text string) []token {
	var toks []token
	i := 0
	for i < len(text) {
		c := text[i]
		start := i
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
			continue
		case c == '(':
			toks = append(toks, token{kind: tokLParen, text: "(", span: Span{i, i + 1}})
			i++
		case c == ')':
			toks = append(toks, token{kind: tokRParen, text: ")", span: Span{i, i + 1}})
			i++
		case c == ',':
			toks = append(toks, token{kind: tokComma, text: ",", span: Span{i, i + 1}})
			i++
		case c == '"' || c == '\'':
			tok := lexString(text, i)
			toks = append(toks, tok)
			if tok.kind == tokError {
				return toks
			}
			i = tok.span.End
		case c == '=' || c == '!' || c == '<' || c == '>' || c == '&' || c == '|':
			tok := lexOperator(text, i)
			toks = append(toks, tok)
			if tok.kind == tokError {
				return toks
			}
			i = tok.span.End
		case isBareChar(c):
			for i < len(text) && isBareChar(text[i]) {
				i++
			}
			word := text[start:i]
			if isKeyword(word) {
				toks = append(toks, token{kind: tokKeyword, text: strings.ToLower(word), span: Span{start, i}})
			} else {
				toks = append(toks, token{kind: tokWord, text: word, span: Span{start, i}})
			}
		default:
			r, size := utf8.DecodeRuneInString(text[i:])
			sp := Span{i, i + size}
			p := errorAt(CodeUnexpectedChar, sp, "Unexpected character %s.", describeRune(r))
			if r > utf8.RuneSelf || r == '#' || r == '@' || r == '*' || r == '$' || r == '%' || r == '?' {
				p = p.withHint("To use it in a name, put the name in quotes.")
			}
			return append(toks, token{kind: tokError, span: sp, problem: p})
		}
	}
	return append(toks, token{kind: tokEOF, span: Span{len(text), len(text)}})
}

func describeRune(r rune) string {
	if r == utf8.RuneError {
		return "(invalid UTF-8)"
	}
	if r < ' ' || r == 0x7f {
		return "(control character)"
	}
	return "`" + string(r) + "`"
}

// lexString reads a quoted string starting at text[start].
func lexString(text string, start int) token {
	q := text[start]
	var b strings.Builder
	i := start + 1
	for i < len(text) {
		c := text[i]
		if c == q {
			return token{kind: tokString, text: b.String(), span: Span{start, i + 1}}
		}
		switch c {
		case '\n', '\r':
			i = len(text) // reported below as never closed
		case '\\':
			if i+1 >= len(text) {
				i = len(text)
				continue
			}
			n := text[i+1]
			if n != '"' && n != '\'' && n != '\\' {
				r, size := utf8.DecodeRuneInString(text[i+1:])
				sp := Span{i, i + 1 + size}
				p := errorAt(CodeBadEscape, sp, "`\\%c` isn't a valid escape. Use `\\\"`, `\\'`, or `\\\\`.", r)
				return token{kind: tokError, span: sp, problem: p}
			}
			b.WriteByte(n)
			i += 2
		default:
			b.WriteByte(c)
			i++
		}
	}
	sp := Span{start, len(text)}
	p := errorAt(CodeUnterminatedString, sp, "This quote is never closed.").
		withFix(Span{len(text), len(text)}, string(q))
	if nl := strings.IndexAny(text[start:], "\n\r"); nl >= 0 {
		sp.End = start + nl
		p.End = sp.End
		p.Fixes = nil
		p = p.withFix(Span{sp.End, sp.End}, string(q))
	}
	return token{kind: tokError, span: sp, problem: p}
}

// lexOperator reads a comparison operator, or reports a symbolic alias
// (==, &&, ||, !, <>) the language doesn't accept.
func lexOperator(text string, i int) token {
	two := ""
	if i+1 < len(text) {
		two = text[i : i+2]
	}
	symbol := func(sym, word string) token {
		sp := Span{i, i + len(sym)}
		p := errorAt(CodeSymbolOperator, sp, "Use `%s` instead of `%s`.", word, sym).withFix(sp, word)
		return token{kind: tokError, span: sp, problem: p}
	}
	switch two {
	case "!=", ">=", "<=":
		return token{kind: tokOp, text: two, span: Span{i, i + 2}}
	case "==":
		return symbol("==", "=")
	case "&&":
		return symbol("&&", "and")
	case "||":
		return symbol("||", "or")
	case "<>":
		return symbol("<>", "!=")
	}
	switch c := text[i]; c {
	case '=', '<', '>':
		return token{kind: tokOp, text: string(c), span: Span{i, i + 1}}
	case '!':
		return symbol("!", "not")
	default: // a single & or |
		sp := Span{i, i + 1}
		word := "and"
		if c == '|' {
			word = "or"
		}
		p := errorAt(CodeUnexpectedChar, sp, "Unexpected character `%c`.", c).
			withHint("Use `%s` to combine conditions.", word)
		return token{kind: tokError, span: sp, problem: p}
	}
}
