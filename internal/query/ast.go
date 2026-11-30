package query

import (
	"net/netip"
)

// Filter is a parsed filter. A nil Expr matches every record.
type Filter struct {
	Expr Expr
}

// Expr is a node of the filter AST: *And, *Or, *Not, or *Cmp.
type Expr interface {
	exprNode()
}

// And matches when every term matches. It has at least two terms, none of
// which is an *And.
type And struct {
	Terms []Expr
}

// Or matches when any term matches. It has at least two terms, none of which
// is an *Or.
type Or struct {
	Terms []Expr
}

// Not matches when X doesn't.
type Not struct {
	X Expr
	// Span covers the not keyword (position only; not serialized).
	Span Span
}

// Cmp compares a field with one or more values.
type Cmp struct {
	Field  string // catalog name, lowercase
	Op     Op
	Values []Value

	// Positions in the source text (zero when the filter came from JSON).
	FieldSpan Span
	OpSpan    Span
}

func (*And) exprNode() {}
func (*Or) exprNode()  {}
func (*Not) exprNode() {}
func (*Cmp) exprNode() {}

// Op is a comparison operator.
type Op string

// Operators.
const (
	OpEq          Op = "="
	OpNe          Op = "!="
	OpGt          Op = ">"
	OpLt          Op = "<"
	OpGe          Op = ">="
	OpLe          Op = "<="
	OpIn          Op = "in"
	OpNotIn       Op = "not in"
	OpContains    Op = "contains"
	OpNotContains Op = "not contains"
	OpWithin      Op = "within"
	OpNotWithin   Op = "not within"
)

var allOps = []Op{OpEq, OpNe, OpGt, OpLt, OpGe, OpLe, OpIn, OpNotIn, OpContains, OpNotContains, OpWithin, OpNotWithin}

// negated reports whether op is the negation of a positive operator, and
// returns that operator.
func (op Op) negated() (Op, bool) {
	switch op {
	case OpNe:
		return OpEq, true
	case OpNotIn:
		return OpIn, true
	case OpNotContains:
		return OpContains, true
	case OpNotWithin:
		return OpWithin, true
	}
	return op, false
}

// ordering reports whether op is one of > < >= <=.
func (op Op) ordering() bool {
	return op == OpGt || op == OpLt || op == OpGe || op == OpLe
}

// takesList reports whether op takes a parenthesized list.
func (op Op) takesList() bool {
	return op == OpIn || op == OpNotIn
}

func validOp(op Op) bool {
	for _, o := range allOps {
		if o == op {
			return true
		}
	}
	return false
}

// Kind is the kind of a Value.
type Kind string

// Value kinds. The parser produces only KindBare, KindQuoted, and KindNone;
// checking turns bare and quoted values into one of the typed kinds.
const (
	// KindBare and KindQuoted are unchecked values as written: Str holds
	// the text.
	KindBare   Kind = "bare"
	KindQuoted Kind = "quoted"

	// KindNum is a number in Num: a port, AS number, ifIndex, VLAN, count,
	// protocol number, or TCP flag bit set.
	KindNum Kind = "num"
	// KindIP is an address in Addr (IPv4 addresses are never IPv4-mapped).
	KindIP Kind = "ip"
	// KindCIDR is a network in Prefix, masked.
	KindCIDR Kind = "cidr"
	// KindMAC is a MAC address in Num (48 bits).
	KindMAC Kind = "mac"
	// KindEnum is one of a field's fixed values in Str, lowercase.
	KindEnum Kind = "enum"
	// KindName is a reference-data name in Str (an AS name, country,
	// service, protocol, or an interface name that matches several
	// interfaces). It is resolved again every time the filter runs.
	KindName Kind = "name"
	// KindText is the search text of contains in Str.
	KindText Kind = "text"
	// KindNone is the none keyword: no value.
	KindNone Kind = "none"
	// KindDevice, KindIface, and KindLabel reference entities by ID (ID,
	// Iface); Str holds their name when the filter was checked.
	KindDevice Kind = "device"
	KindIface  Kind = "iface"
	KindLabel  Kind = "label"
)

// Value is one value of a comparison.
type Value struct {
	Kind   Kind
	Num    uint64
	Addr   netip.Addr
	Prefix netip.Prefix
	Str    string
	ID     uint32
	Iface  IfaceRef

	// Span is the value's position in the source text (not serialized).
	Span Span
}

// IfaceRef identifies an interface: a device and the interface's ifIndex on
// it.
type IfaceRef struct {
	Device  uint32 `json:"device"`
	IfIndex uint32 `json:"index"`
}

// typed reports whether v has been checked.
func (v Value) typed() bool {
	return v.Kind != KindBare && v.Kind != KindQuoted
}

// walk calls fn for every comparison in e, in order.
func walk(e Expr, fn func(*Cmp)) {
	switch e := e.(type) {
	case *And:
		for _, t := range e.Terms {
			walk(t, fn)
		}
	case *Or:
		for _, t := range e.Terms {
			walk(t, fn)
		}
	case *Not:
		walk(e.X, fn)
	case *Cmp:
		fn(e)
	}
}

// normalize flattens nested And/Or nodes of the same kind and removes
// single-term groups, so that every filter has one AST shape.
func normalize(e Expr) Expr {
	switch e := e.(type) {
	case *And:
		terms := flatten(e.Terms, func(x Expr) []Expr {
			if a, ok := x.(*And); ok {
				return a.Terms
			}
			return nil
		})
		switch len(terms) {
		case 0:
			return nil
		case 1:
			return terms[0]
		}
		return &And{Terms: terms}
	case *Or:
		terms := flatten(e.Terms, func(x Expr) []Expr {
			if o, ok := x.(*Or); ok {
				return o.Terms
			}
			return nil
		})
		switch len(terms) {
		case 0:
			return nil
		case 1:
			return terms[0]
		}
		return &Or{Terms: terms}
	case *Not:
		x := normalize(e.X)
		if x == nil {
			return nil
		}
		return &Not{X: x, Span: e.Span}
	}
	return e
}

func flatten(terms []Expr, children func(Expr) []Expr) []Expr {
	var out []Expr
	for _, t := range terms {
		t = normalize(t)
		if t == nil {
			continue
		}
		if c := children(t); c != nil {
			out = append(out, c...)
		} else {
			out = append(out, t)
		}
	}
	return out
}
