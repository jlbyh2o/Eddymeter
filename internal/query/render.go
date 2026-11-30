package query

import (
	"fmt"
	"strconv"
	"strings"
)

// Render writes a filter as canonical text: lowercase keywords and field
// names, single spaces, values in their canonical form, names quoted only
// when needed, and parentheses around every and inside an or. Parsing the
// result gives the same AST. A nil filter or Expr renders as "".
//
// Unchecked values (from Parse) are written as they were typed; checked
// values in canonical form. Entity references are written by the name they
// had when last checked, or as "#deleted …" if the entity no longer exists
// (which doesn't parse, so the user has to fix it).
func Render(f *Filter) string {
	if f == nil || f.Expr == nil {
		return ""
	}
	var b strings.Builder
	renderExpr(&b, f.Expr, ctxTop)
	return b.String()
}

type renderCtx int

const (
	ctxTop renderCtx = iota
	ctxOr
	ctxAnd
	ctxNot
)

func renderExpr(b *strings.Builder, e Expr, parent renderCtx) {
	switch e := e.(type) {
	case *Or:
		paren := parent == ctxAnd || parent == ctxNot
		if paren {
			b.WriteByte('(')
		}
		for i, t := range e.Terms {
			if i > 0 {
				b.WriteString(" or ")
			}
			renderExpr(b, t, ctxOr)
		}
		if paren {
			b.WriteByte(')')
		}
	case *And:
		paren := parent == ctxOr || parent == ctxNot
		if paren {
			b.WriteByte('(')
		}
		for i, t := range e.Terms {
			if i > 0 {
				b.WriteString(" and ")
			}
			renderExpr(b, t, ctxAnd)
		}
		if paren {
			b.WriteByte(')')
		}
	case *Not:
		b.WriteString("not ")
		renderExpr(b, e.X, ctxNot)
	case *Cmp:
		renderCmp(b, e)
	}
}

func renderCmp(b *strings.Builder, c *Cmp) {
	f := fieldsByName[c.Field]
	b.WriteString(c.Field)
	b.WriteByte(' ')
	b.WriteString(string(c.Op))
	b.WriteByte(' ')
	list := c.Op.takesList() || len(c.Values) != 1
	if list {
		b.WriteByte('(')
	}
	for i, v := range c.Values {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(renderValue(f, v))
	}
	if list {
		b.WriteByte(')')
	}
}

// renderValue writes one value. f may be nil for an unknown field.
func renderValue(f *Field, v Value) string {
	switch v.Kind {
	case KindBare:
		return v.Str
	case KindQuoted:
		return quote(v.Str)
	case KindNone:
		return kwNone
	case KindNum:
		return renderNum(f, v.Num)
	case KindIP:
		return v.Addr.Unmap().String()
	case KindCIDR:
		return v.Prefix.String()
	case KindMAC:
		return formatMAC(v.Num)
	case KindEnum:
		return v.Str
	case KindName, KindText:
		return quoteIfNeeded(v.Str)
	case KindDevice:
		if v.Str == "" {
			return fmt.Sprintf("#deleted device %d", v.ID)
		}
		return quoteIfNeeded(v.Str)
	case KindLabel:
		if v.Str == "" {
			return fmt.Sprintf("#deleted label %d", v.ID)
		}
		return quoteIfNeeded(v.Str)
	case KindIface:
		if v.Str == "" {
			return fmt.Sprintf("#deleted interface %d/%d", v.Iface.Device, v.Iface.IfIndex)
		}
		return quoteIfNeeded(v.Str)
	}
	return quote(v.Str)
}

func renderNum(f *Field, n uint64) string {
	if f != nil {
		switch {
		case f.Type == TypeFlags && n != 0:
			var names []string
			for _, fl := range tcpFlags {
				if n&fl.bit != 0 {
					names = append(names, fl.name)
				}
			}
			return strings.Join(names, "+")
		case f.Type == TypeIface && n == 0:
			return "router"
		case f.counts && n != 0:
			for _, m := range siMultipliers {
				if n%m.mult == 0 {
					return strconv.FormatUint(n/m.mult, 10) + string(m.suffix)
				}
			}
		}
	}
	return strconv.FormatUint(n, 10)
}

func formatMAC(n uint64) string {
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x",
		(n>>40)&0xff, (n>>32)&0xff, (n>>24)&0xff, (n>>16)&0xff, (n>>8)&0xff, n&0xff)
}
