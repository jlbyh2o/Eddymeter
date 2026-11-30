package query

import (
	"strings"
)

// The builder model is how the filter builder shows a filter: a list of
// items that are all ANDed together. Each item is a chip (one comparison), an
// OR group of chips, or a read-only text chip holding a sub-expression the
// builder can't show as chips, such as an and inside an or.
//
// Every filter has a builder form, and the items' Text joined with " and "
// parses back to the same filter, so the builder and text mode can edit one
// filter without losing anything. The only rewrites are the safe ones: not
// folded into a chip's operator (not a = 1 is the chip a != 1) and canonical
// spelling of names and values.

// Builder item kinds.
const (
	ItemChip = "chip"
	ItemOr   = "or"
	ItemText = "text"
)

// BuilderItem is one item of the builder model.
type BuilderItem struct {
	// Kind is ItemChip, ItemOr, or ItemText.
	Kind string `json:"kind"`
	// Chip is set for ItemChip.
	Chip *Chip `json:"chip,omitempty"`
	// Chips are the chips of an ItemOr, at least two.
	Chips []Chip `json:"chips,omitempty"`
	// Text is the item's canonical text, parenthesized as needed to be
	// ANDed with other items.
	Text string `json:"text"`
}

// Chip is one comparison in the builder: a field, an operator, and values.
type Chip struct {
	Field string `json:"field"`
	// FieldLabel is the field's builder label, such as "Source address".
	FieldLabel string `json:"field_label"`
	Op         Op     `json:"op"`
	// OpLabel is the operator in words, such as "is not one of".
	OpLabel string      `json:"op_label"`
	Values  []ChipValue `json:"values"`
	// Text is the chip's canonical text, such as `dst.port in (80, 443)`.
	Text string `json:"text"`
}

// ChipValue is one value of a chip.
type ChipValue struct {
	// Text is the value as written in the filter, such as `"Guest WiFi"`.
	Text string `json:"text"`
	// Label is the value for display, such as `Guest WiFi` or
	// `AS13335 Cloudflare`.
	Label string `json:"label"`
}

// OpLabels are the builder's words for each operator.
var OpLabels = map[Op]string{
	OpEq:          "is",
	OpNe:          "is not",
	OpIn:          "is one of",
	OpNotIn:       "is not one of",
	OpContains:    "contains",
	OpNotContains: "doesn't contain",
	OpWithin:      "is within",
	OpNotWithin:   "is not within",
	OpGt:          "is greater than",
	OpLt:          "is less than",
	OpGe:          "is at least",
	OpLe:          "is at most",
}

// negate returns the negated form of a positive operator.
func negate(op Op) (Op, bool) {
	switch op {
	case OpEq:
		return OpNe, true
	case OpIn:
		return OpNotIn, true
	case OpContains:
		return OpNotContains, true
	case OpWithin:
		return OpNotWithin, true
	}
	return op, false
}

// Builder returns the builder model of a checked filter. A filter that
// matches everything has no items. Values are labeled with friendly names
// where the engine's sources know them (AS names).
func (e *Engine) Builder(f *Filter) []BuilderItem {
	if f == nil || f.Expr == nil {
		return []BuilderItem{}
	}
	terms := []Expr{f.Expr}
	if a, ok := f.Expr.(*And); ok {
		terms = a.Terms
	}
	items := make([]BuilderItem, 0, len(terms))
	for _, t := range terms {
		items = append(items, e.builderItem(t))
	}
	return items
}

func (e *Engine) builderItem(t Expr) BuilderItem {
	if c, ok := e.chipOf(t); ok {
		return BuilderItem{Kind: ItemChip, Chip: &c, Text: c.Text}
	}
	if o, ok := t.(*Or); ok {
		chips := make([]Chip, 0, len(o.Terms))
		for _, x := range o.Terms {
			c, ok := e.chipOf(x)
			if !ok {
				chips = nil
				break
			}
			chips = append(chips, c)
		}
		if chips != nil {
			texts := make([]string, len(chips))
			for i, c := range chips {
				texts[i] = c.Text
			}
			return BuilderItem{Kind: ItemOr, Chips: chips, Text: "(" + strings.Join(texts, " or ") + ")"}
		}
	}
	return BuilderItem{Kind: ItemText, Text: renderItem(t)}
}

// renderItem renders an expression as one term of an and.
func renderItem(e Expr) string {
	var b strings.Builder
	renderExpr(&b, e, ctxAnd)
	return b.String()
}

// chipOf returns the chip for a comparison, or for not applied to a
// comparison whose operator has a negated form.
func (e *Engine) chipOf(x Expr) (Chip, bool) {
	var c *Cmp
	switch x := x.(type) {
	case *Cmp:
		c = x
	case *Not:
		inner, ok := x.X.(*Cmp)
		if !ok {
			return Chip{}, false
		}
		op, ok := negate(inner.Op)
		if !ok {
			return Chip{}, false
		}
		folded := *inner
		folded.Op = op
		c = &folded
	default:
		return Chip{}, false
	}
	f, ok := fieldsByName[c.Field]
	if !ok {
		return Chip{}, false
	}
	chip := Chip{
		Field:      c.Field,
		FieldLabel: f.Label,
		Op:         c.Op,
		OpLabel:    OpLabels[c.Op],
		Values:     make([]ChipValue, len(c.Values)),
	}
	for i, v := range c.Values {
		chip.Values[i] = ChipValue{Text: renderValue(f, v), Label: e.valueLabel(f, v)}
	}
	var b strings.Builder
	renderCmp(&b, c)
	chip.Text = b.String()
	return chip, true
}

// valueLabel returns a value for display: its text without quotes, with the
// AS name after an AS number.
func (e *Engine) valueLabel(f *Field, v Value) string {
	if v.Kind == KindNum && f.Type == TypeASN && e.src.ASNames != nil {
		asn := uint32(v.Num) //nolint:gosec // Checked AS numbers fit 32 bits.
		if name := e.src.ASNames.ASName(asn); name != "" {
			return "AS" + renderNum(f, v.Num) + " " + name
		}
		return "AS" + renderNum(f, v.Num)
	}
	switch v.Kind {
	case KindName, KindText, KindQuoted, KindDevice, KindLabel, KindIface:
		if v.Str != "" {
			return v.Str
		}
	}
	return renderValue(f, v)
}

// ValueText returns the canonical text of one value of a field, as it would
// be written in a filter (quoted if needed). It is "" for an unknown field.
func ValueText(field string, v Value) string {
	f, ok := fieldsByName[strings.ToLower(field)]
	if !ok {
		return ""
	}
	return renderValue(f, v)
}

// QuoteValue writes a name as a filter value: bare when possible, quoted
// otherwise.
func QuoteValue(s string) string {
	return quoteIfNeeded(s)
}
