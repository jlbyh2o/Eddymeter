package query

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// SQL is a compiled filter.
type SQL struct {
	// Where is a boolean ClickHouse expression over the flows table, for a
	// WHERE clause. It is "1" for a filter that matches everything.
	Where string
	// Params holds the values of the query parameters Where uses
	// ({p1:UInt16}), in ClickHouse's text format. Pass them as query
	// parameters (clickhouse.WithParameters); never splice them into SQL.
	Params map[string]string
	// FieldsUsed and NeedsRaw are as in Result.
	FieldsUsed []string
	NeedsRaw   bool
	// Notices are the filter's non-error problems, without positions.
	Notices []Problem
}

// Compile checks f and compiles it to SQL. If f has errors, the error is a
// *ProblemsError listing them.
func (e *Engine) Compile(ctx context.Context, f *Filter) (*SQL, error) {
	s := e.session(ctx)
	checked, problems := s.checkFilter(f)
	if s.err != nil {
		return nil, s.err
	}
	if HasErrors(problems) {
		return nil, &ProblemsError{Problems: problems}
	}
	c := &compiler{s: s, params: map[string]string{}}
	where := "1"
	if checked.Expr != nil {
		where = c.expr(checked.Expr)
	}
	if s.err != nil {
		return nil, s.err
	}
	res := newResult(checked, nil)
	out := &SQL{Where: where, Params: c.params, FieldsUsed: res.FieldsUsed, NeedsRaw: res.NeedsRaw}
	for _, p := range problems {
		p.Start, p.End, p.Fixes = 0, 0, nil
		out.Notices = append(out.Notices, p)
	}
	return out, nil
}

type compiler struct {
	s      *session
	params map[string]string
}

// param adds a query parameter and returns its placeholder.
func (c *compiler) param(typ, value string) string {
	name := "p" + strconv.Itoa(len(c.params)+1)
	c.params[name] = value
	return "{" + name + ":" + typ + "}"
}

func (c *compiler) expr(e Expr) string {
	switch e := e.(type) {
	case *And:
		return c.join(e.Terms, " AND ")
	case *Or:
		return c.join(e.Terms, " OR ")
	case *Not:
		return "NOT " + c.expr(e.X)
	case *Cmp:
		return c.cmp(e)
	}
	return "0"
}

func (c *compiler) join(terms []Expr, sep string) string {
	parts := make([]string, len(terms))
	for i, t := range terms {
		parts[i] = c.expr(t)
	}
	return "(" + strings.Join(parts, sep) + ")"
}

func (c *compiler) cmp(cmp *Cmp) string {
	f := fieldsByName[cmp.Field]
	op, neg := cmp.Op.negated()
	var cond string
	if f.EitherSide {
		parts := make([]string, len(f.sides))
		for i, side := range f.sides {
			parts[i] = c.positive(fieldsByName[side], op, cmp.Values)
		}
		cond = "(" + strings.Join(parts, " OR ") + ")"
	} else {
		cond = c.positive(f, op, cmp.Values)
	}
	if neg {
		return "NOT " + cond
	}
	return cond
}

// positive compiles a comparison with a positive operator.
func (c *compiler) positive(f *Field, op Op, values []Value) string {
	col := fieldSQL[f.Name]
	switch {
	case op.ordering():
		scalars, _ := c.scalars(f, values)
		if len(scalars) != 1 {
			return "0"
		}
		return fmt.Sprintf("(%s %s %s)", col.expr, op, c.param(col.typ, scalars[0]))
	case op == OpContains:
		if f.Type == TypeFlags {
			ph := c.param("UInt8", strconv.FormatUint(values[0].Num, 10))
			return fmt.Sprintf("(bitAnd(%s, %s) = %s)", col.expr, ph, ph)
		}
		return "(" + nameContains(f, col.expr, c.param("String", escapeString(values[0].Str))) + ")"
	case op == OpWithin:
		return c.within(col.expr, values)
	}
	// = and in.
	scalars, pairs := c.scalars(f, values)
	var parts []string
	switch len(scalars) {
	case 0:
	case 1:
		parts = append(parts, fmt.Sprintf("%s = %s", col.expr, c.param(col.typ, scalars[0])))
	default:
		parts = append(parts, fmt.Sprintf("%s IN %s", col.expr, c.param("Array("+col.typ+")", arrayLiteral(col.typ, scalars))))
	}
	if len(pairs) > 0 {
		lit := make([]string, len(pairs))
		for i, p := range pairs {
			lit[i] = fmt.Sprintf("(%d,%d)", p.Device, p.IfIndex)
		}
		parts = append(parts, fmt.Sprintf("(device_id, %s) IN %s", col.expr,
			c.param("Array(Tuple(UInt32, UInt32))", "["+strings.Join(lit, ",")+"]")))
	}
	switch len(parts) {
	case 0:
		return "0"
	case 1:
		return "(" + parts[0] + ")"
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

// scalars converts values to parameter text for the field's column, and
// interface references to (device, ifIndex) pairs. Names are resolved again
// here, so a filter always uses current reference data.
func (c *compiler) scalars(f *Field, values []Value) ([]string, []IfaceRef) {
	var out []string
	var pairs []IfaceRef
	seen := map[string]bool{}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	num := func(n uint64) { add(strconv.FormatUint(n, 10)) }
	for _, v := range values {
		switch v.Kind {
		case KindNone:
			switch f.Type {
			case TypeAddr:
				add("::")
			case TypeCountry:
				add("")
			default:
				num(0)
			}
		case KindNum, KindMAC:
			num(v.Num)
		case KindIP:
			add(ipv6Text(v.Addr))
		case KindEnum:
			add(v.Str)
		case KindDevice, KindLabel:
			num(uint64(v.ID))
		case KindIface:
			pairs = append(pairs, v.Iface)
		case KindName:
			switch f.Type {
			case TypePort:
				for _, p := range c.s.servicePorts(v.Str) {
					num(uint64(p))
				}
			case TypeASN:
				nums, _ := c.s.asNames(v.Str)
				for _, n := range nums {
					num(uint64(n))
				}
			case TypeCountry:
				if code, _, ok := c.s.src.Countries.LookupCountry(v.Str); ok {
					add(code)
				}
			case TypeProto:
				if n, ok := c.s.protocol(v.Str); ok {
					num(uint64(n))
				}
			case TypeIface:
				for _, i := range c.s.resolveIface(v.Str) {
					pairs = append(pairs, IfaceRef{i.Device, i.IfIndex})
				}
			}
		}
	}
	return out, pairs
}

// within compiles address range matches: an address, a network, or every
// network of a subnet label. Networks become ranges on the IPv6 column so
// indexes can help.
func (c *compiler) within(expr string, values []Value) string {
	var prefixes []netip.Prefix
	for _, v := range values {
		switch v.Kind {
		case KindIP:
			prefixes = append(prefixes, netip.PrefixFrom(v.Addr, v.Addr.BitLen()))
		case KindCIDR:
			prefixes = append(prefixes, v.Prefix)
		case KindLabel:
			if l, ok := c.s.label(v.ID); ok {
				prefixes = append(prefixes, l.Prefixes...)
			}
		}
	}
	var parts []string
	seen := map[netip.Prefix]bool{}
	for _, p := range prefixes {
		p = maskPrefix(p)
		if !p.IsValid() || seen[p] {
			continue
		}
		seen[p] = true
		lo, hi := prefixRange(p)
		if lo == hi {
			parts = append(parts, fmt.Sprintf("%s = %s", expr, c.param("IPv6", lo)))
			continue
		}
		parts = append(parts, fmt.Sprintf("%s BETWEEN %s AND %s", expr, c.param("IPv6", lo), c.param("IPv6", hi)))
	}
	switch len(parts) {
	case 0:
		return "0"
	case 1:
		return "(" + parts[0] + ")"
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

// prefixRange returns the first and last addresses of p as IPv6 text
// (IPv4 IPv4-mapped).
func prefixRange(p netip.Prefix) (lo, hi string) {
	a := p.Addr()
	bits := p.Bits()
	if a.Is4() {
		bits += 96
	}
	b := a.As16()
	first, last := b, b
	for i := range 16 {
		for bit := range 8 {
			if i*8+bit >= bits {
				mask := byte(0x80 >> bit)
				first[i] &^= mask
				last[i] |= mask
			}
		}
	}
	return netip.AddrFrom16(first).String(), netip.AddrFrom16(last).String()
}

// ipv6Text writes an address as stored in IPv6 columns.
func ipv6Text(a netip.Addr) string {
	return netip.AddrFrom16(a.As16()).String()
}

// escapeString escapes a String parameter value: ClickHouse reads parameter
// values in its escaped text format, where backslash starts an escape.
func escapeString(s string) string {
	return strings.ReplaceAll(s, `\`, `\\`)
}

// arrayLiteral writes values as a ClickHouse array literal for an
// Array(typ) parameter.
func arrayLiteral(typ string, values []string) string {
	quoted := slices.Clone(values)
	if typ == "String" || typ == "IPv6" {
		for i, v := range quoted {
			quoted[i] = "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
		}
	}
	return "[" + strings.Join(quoted, ",") + "]"
}
