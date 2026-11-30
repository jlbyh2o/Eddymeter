package query

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
)

// JSONVersion is the version of the AST JSON format.
const JSONVersion = 1

// The JSON form of a filter, used for saved views and the query API:
//
//	{"v":1,"expr":{"and":[
//	  {"cmp":{"field":"internal.subnet","op":"=","values":[{"label":12,"text":"Accounting"}]}},
//	  {"not":{"cmp":{"field":"dst.port","op":"in","values":[{"num":53}]}}}
//	]}}
//
// Values are objects with one of these keys: num, ip, cidr, mac, enum, name
// (reference data, resolved again on every run), text (search text of
// contains), none (true), or an entity reference device, label (an ID), or
// iface ({"device":ID,"index":ifIndex}) with "text" holding the entity's
// name when the filter was saved. A filter that matches everything has no
// expr.

type jsonFilter struct {
	V    int             `json:"v"`
	Expr json.RawMessage `json:"expr,omitempty"`
}

type jsonExpr struct {
	And []json.RawMessage `json:"and,omitempty"`
	Or  []json.RawMessage `json:"or,omitempty"`
	Not json.RawMessage   `json:"not,omitempty"`
	Cmp *jsonCmp          `json:"cmp,omitempty"`
}

type jsonCmp struct {
	Field  string      `json:"field"`
	Op     Op          `json:"op"`
	Values []jsonValue `json:"values"`
}

type jsonValue struct {
	Num    *uint64   `json:"num,omitempty"`
	IP     string    `json:"ip,omitempty"`
	CIDR   string    `json:"cidr,omitempty"`
	MAC    string    `json:"mac,omitempty"`
	Enum   string    `json:"enum,omitempty"`
	Name   string    `json:"name,omitempty"`
	None   bool      `json:"none,omitempty"`
	Device *uint32   `json:"device,omitempty"`
	Label  *uint32   `json:"label,omitempty"`
	Iface  *IfaceRef `json:"iface,omitempty"`
	Text   *string   `json:"text,omitempty"`
}

// MarshalJSON encodes a checked filter. Unchecked values (from Parse
// without Engine.Check) can't be encoded.
func (f *Filter) MarshalJSON() ([]byte, error) {
	out := jsonFilter{V: JSONVersion}
	if f != nil && f.Expr != nil {
		raw, err := marshalExpr(f.Expr)
		if err != nil {
			return nil, err
		}
		out.Expr = raw
	}
	return json.Marshal(out)
}

func marshalExpr(e Expr) (json.RawMessage, error) {
	var je jsonExpr
	switch e := e.(type) {
	case *And:
		terms, err := marshalTerms(e.Terms)
		if err != nil {
			return nil, err
		}
		je.And = terms
	case *Or:
		terms, err := marshalTerms(e.Terms)
		if err != nil {
			return nil, err
		}
		je.Or = terms
	case *Not:
		x, err := marshalExpr(e.X)
		if err != nil {
			return nil, err
		}
		je.Not = x
	case *Cmp:
		jc := &jsonCmp{Field: e.Field, Op: e.Op, Values: make([]jsonValue, len(e.Values))}
		for i, v := range e.Values {
			jv, err := marshalValue(v)
			if err != nil {
				return nil, err
			}
			jc.Values[i] = jv
		}
		je.Cmp = jc
	default:
		return nil, fmt.Errorf("query: can't encode %T", e)
	}
	return json.Marshal(je)
}

func marshalTerms(terms []Expr) ([]json.RawMessage, error) {
	out := make([]json.RawMessage, len(terms))
	for i, t := range terms {
		raw, err := marshalExpr(t)
		if err != nil {
			return nil, err
		}
		out[i] = raw
	}
	return out, nil
}

func marshalValue(v Value) (jsonValue, error) {
	var jv jsonValue
	switch v.Kind {
	case KindNum:
		n := v.Num
		jv.Num = &n
	case KindIP:
		jv.IP = v.Addr.Unmap().String()
	case KindCIDR:
		jv.CIDR = v.Prefix.String()
	case KindMAC:
		jv.MAC = formatMAC(v.Num)
	case KindEnum:
		jv.Enum = v.Str
	case KindName:
		jv.Name = v.Str
	case KindText:
		s := v.Str
		jv.Text = &s
	case KindNone:
		jv.None = true
	case KindDevice:
		id, s := v.ID, v.Str
		jv.Device, jv.Text = &id, &s
	case KindLabel:
		id, s := v.ID, v.Str
		jv.Label, jv.Text = &id, &s
	case KindIface:
		ref, s := v.Iface, v.Str
		jv.Iface, jv.Text = &ref, &s
	default:
		return jv, fmt.Errorf("query: can't encode an unchecked %s value", v.Kind)
	}
	return jv, nil
}

// UnmarshalJSON decodes a filter. The result is structurally valid but not
// checked: pass it to Engine.Check before compiling.
func (f *Filter) UnmarshalJSON(data []byte) error {
	var jf jsonFilter
	if err := strictUnmarshal(data, &jf); err != nil {
		return fmt.Errorf("query: decode filter: %w", err)
	}
	if jf.V != JSONVersion {
		return fmt.Errorf("query: unsupported filter version %d", jf.V)
	}
	f.Expr = nil
	if len(jf.Expr) == 0 || bytes.Equal(bytes.TrimSpace(jf.Expr), []byte("null")) {
		return nil
	}
	e, err := unmarshalExpr(jf.Expr, 0)
	if err != nil {
		return fmt.Errorf("query: decode filter: %w", err)
	}
	f.Expr = normalize(e)
	return nil
}

func strictUnmarshal(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("trailing data")
	}
	return nil
}

func unmarshalExpr(data json.RawMessage, depth int) (Expr, error) {
	if depth > MaxDepth {
		return nil, fmt.Errorf("nested more than %d levels deep", MaxDepth)
	}
	var je jsonExpr
	if err := strictUnmarshal(data, &je); err != nil {
		return nil, err
	}
	n := 0
	for _, set := range []bool{je.And != nil, je.Or != nil, je.Not != nil, je.Cmp != nil} {
		if set {
			n++
		}
	}
	if n != 1 {
		return nil, errors.New("an expression needs exactly one of and, or, not, cmp")
	}
	switch {
	case je.And != nil || je.Or != nil:
		raw := je.And
		if je.Or != nil {
			raw = je.Or
		}
		if len(raw) == 0 {
			return nil, errors.New("and/or needs at least one term")
		}
		terms := make([]Expr, len(raw))
		for i, r := range raw {
			t, err := unmarshalExpr(r, depth+1)
			if err != nil {
				return nil, err
			}
			terms[i] = t
		}
		if je.And != nil {
			return &And{Terms: terms}, nil
		}
		return &Or{Terms: terms}, nil
	case je.Not != nil:
		x, err := unmarshalExpr(je.Not, depth+1)
		if err != nil {
			return nil, err
		}
		return &Not{X: x}, nil
	}
	c := &Cmp{Field: je.Cmp.Field, Op: je.Cmp.Op, Values: make([]Value, len(je.Cmp.Values))}
	if !validOp(c.Op) {
		return nil, fmt.Errorf("unknown operator %q", c.Op)
	}
	if len(c.Values) > MaxListValues {
		return nil, fmt.Errorf("more than %d values", MaxListValues)
	}
	for i, jv := range je.Cmp.Values {
		v, err := unmarshalValue(jv)
		if err != nil {
			return nil, err
		}
		c.Values[i] = v
	}
	return c, nil
}

func unmarshalValue(jv jsonValue) (Value, error) {
	var vals []Value
	add := func(v Value) { vals = append(vals, v) }
	text := ""
	if jv.Text != nil {
		text = *jv.Text
	}
	if jv.Num != nil {
		add(Value{Kind: KindNum, Num: *jv.Num})
	}
	if jv.IP != "" {
		a, err := netip.ParseAddr(jv.IP)
		if err != nil {
			return Value{}, fmt.Errorf("bad ip %q", jv.IP)
		}
		add(Value{Kind: KindIP, Addr: a.Unmap()})
	}
	if jv.CIDR != "" {
		p, err := netip.ParsePrefix(jv.CIDR)
		if err != nil {
			return Value{}, fmt.Errorf("bad cidr %q", jv.CIDR)
		}
		add(Value{Kind: KindCIDR, Prefix: maskPrefix(p)})
	}
	if jv.MAC != "" {
		v, p := checkMAC(Value{Str: jv.MAC})
		if len(p) > 0 {
			return Value{}, fmt.Errorf("bad mac %q", jv.MAC)
		}
		add(v)
	}
	if jv.Enum != "" {
		add(Value{Kind: KindEnum, Str: jv.Enum})
	}
	if jv.Name != "" {
		add(Value{Kind: KindName, Str: jv.Name})
	}
	if jv.None {
		add(Value{Kind: KindNone})
	}
	if jv.Device != nil {
		add(Value{Kind: KindDevice, ID: *jv.Device, Str: text})
	}
	if jv.Label != nil {
		add(Value{Kind: KindLabel, ID: *jv.Label, Str: text})
	}
	if jv.Iface != nil {
		add(Value{Kind: KindIface, Iface: *jv.Iface, Str: text})
	}
	entity := jv.Device != nil || jv.Label != nil || jv.Iface != nil
	if jv.Text != nil && !entity {
		add(Value{Kind: KindText, Str: text})
	}
	if len(vals) != 1 {
		return Value{}, errors.New("a value needs exactly one kind")
	}
	return vals[0], nil
}
