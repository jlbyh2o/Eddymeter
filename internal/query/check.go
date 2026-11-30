package query

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// checkFilter types every value of f and resolves names. It returns a new
// AST; f is not modified.
func (s *session) checkFilter(f *Filter) (*Filter, []Problem) {
	if f == nil || f.Expr == nil {
		return &Filter{}, nil
	}
	var problems []Problem
	n := 0
	walk(f.Expr, func(*Cmp) { n++ })
	if n > MaxComparisons {
		problems = append(problems, errorAt(CodeTooComplex, Span{}, "This filter has %d conditions; the limit is %d.", n, MaxComparisons))
	}
	e := s.checkExpr(normalize(f.Expr), &problems, 0)
	return &Filter{Expr: e}, problems
}

func (s *session) checkExpr(e Expr, problems *[]Problem, depth int) Expr {
	if depth > MaxDepth {
		*problems = append(*problems, errorAt(CodeTooComplex, Span{}, "This filter is nested more than %d levels deep.", MaxDepth))
		return e
	}
	switch e := e.(type) {
	case *And:
		out := &And{Terms: make([]Expr, len(e.Terms))}
		for i, t := range e.Terms {
			out.Terms[i] = s.checkExpr(t, problems, depth+1)
		}
		return out
	case *Or:
		out := &Or{Terms: make([]Expr, len(e.Terms))}
		for i, t := range e.Terms {
			out.Terms[i] = s.checkExpr(t, problems, depth+1)
		}
		return out
	case *Not:
		return &Not{X: s.checkExpr(e.X, problems, depth+1), Span: e.Span}
	case *Cmp:
		c, p := s.checkCmp(e)
		*problems = append(*problems, p...)
		return c
	}
	*problems = append(*problems, errorAt(CodeExpected, Span{}, "Unknown expression %T.", e))
	return e
}

func fieldNames() []string {
	names := make([]string, len(catalog))
	for i := range catalog {
		names[i] = catalog[i].Name
	}
	return names
}

func opList(ops []Op) string {
	q := make([]string, len(ops))
	for i, op := range ops {
		q[i] = "`" + string(op) + "`"
	}
	switch len(q) {
	case 1:
		return q[0]
	case 2:
		return q[0] + " or " + q[1]
	}
	return strings.Join(q[:len(q)-1], ", ") + ", or " + q[len(q)-1]
}

// checkCmp checks one comparison and returns a copy with typed values.
func (s *session) checkCmp(c *Cmp) (*Cmp, []Problem) {
	out := *c
	out.Values = slices.Clone(c.Values)
	f, ok := fieldsByName[strings.ToLower(c.Field)]
	if !ok {
		sugg := suggest(c.Field, slices.Values(fieldNames()))
		p := errorAt(CodeUnknownField, c.FieldSpan, "Unknown field `%s`.", c.Field)
		if len(sugg) > 0 {
			q := make([]string, len(sugg))
			for i, n := range sugg {
				q[i] = "`" + n + "`"
			}
			p = p.withHint("%s", didYouMean(q)).withFix(c.FieldSpan, sugg[0])
		}
		return &out, []Problem{p}
	}
	out.Field = f.Name
	if !validOp(c.Op) {
		return &out, []Problem{errorAt(CodeExpected, c.OpSpan, "Unknown operator %q.", c.Op)}
	}
	if !f.allows(c.Op) {
		p := errorAt(CodeOperatorNotAllowed, c.OpSpan, "`%s` can't be used with %s.", c.Op, f.Label)
		if f.EitherSide && c.Op.ordering() {
			p = p.withHint("Use a field for one side, such as `%s`.", f.sides[0])
		} else {
			p = p.withHint("Use %s.", opList(f.Operators))
		}
		return &out, []Problem{p}
	}
	if len(c.Values) == 0 {
		return &out, []Problem{errorAt(CodeEmptyList, c.OpSpan, "A list needs at least one value.")}
	}
	if len(c.Values) > MaxListValues {
		return &out, []Problem{errorAt(CodeTooComplex, c.OpSpan, "This list has more than %d values.", MaxListValues)}
	}
	if len(c.Values) > 1 && !c.Op.takesList() && c.Op != OpWithin && c.Op != OpNotWithin {
		return &out, []Problem{errorAt(CodeListNeedsIn, c.OpSpan, "`%s` takes a single value.", c.Op)}
	}
	var problems []Problem
	for i, v := range c.Values {
		nv, p := s.checkValue(f, &out, v)
		nv.Span = v.Span
		out.Values[i] = nv
		problems = append(problems, p...)
	}
	return &out, problems
}

// acceptedKinds lists the typed value kinds a field accepts with an operator.
func acceptedKinds(f *Field, op Op) []Kind {
	pos, _ := op.negated()
	if pos == OpContains && f.Type != TypeFlags {
		return []Kind{KindText}
	}
	var kinds []Kind
	if f.AcceptsNone && !op.ordering() && pos != OpWithin {
		kinds = append(kinds, KindNone)
	}
	switch f.Type {
	case TypeAddr:
		if pos == OpWithin {
			return append(kinds, KindIP, KindCIDR, KindLabel)
		}
		return append(kinds, KindIP)
	case TypePort, TypeASN, TypeProto:
		return append(kinds, KindNum, KindName)
	case TypeCountry:
		return append(kinds, KindName)
	case TypeLabel:
		return append(kinds, KindLabel)
	case TypeDevice:
		return append(kinds, KindDevice)
	case TypeIface:
		return append(kinds, KindNum, KindIface, KindName)
	case TypeEnum:
		return append(kinds, KindEnum)
	case TypeUint, TypeFlags:
		return append(kinds, KindNum)
	case TypeMAC:
		return append(kinds, KindMAC)
	}
	return kinds
}

// checkValue types one value. Typed values (from JSON) are validated by
// writing them as text and checking that text, so both paths share the same
// rules.
func (s *session) checkValue(f *Field, c *Cmp, v Value) (Value, []Problem) {
	if v.Kind == KindNone {
		if slices.Contains(acceptedKinds(f, c.Op), KindNone) {
			return v, nil
		}
		return v, []Problem{errorAt(CodeBadValue, v.Span, "`none` can't be used with %s `%s`.", f.Label, c.Op)}
	}
	if v.typed() {
		if !slices.Contains(acceptedKinds(f, c.Op), v.Kind) {
			return v, []Problem{errorAt(CodeBadValue, v.Span, "A %s value can't be used with %s `%s`.", v.Kind, f.Label, c.Op)}
		}
		switch v.Kind {
		case KindText:
			if strings.TrimSpace(v.Str) == "" {
				return v, []Problem{errorAt(CodeBadValue, v.Span, "`%s` needs some text to search for.", c.Op)}
			}
			return v, nil
		case KindDevice, KindLabel, KindIface:
			return s.checkEntity(v)
		case KindName:
			v = Value{Kind: KindQuoted, Str: v.Str, Span: v.Span}
		default:
			v = Value{Kind: KindBare, Str: renderValue(f, v), Span: v.Span}
		}
	}

	text := v.Str
	pos, _ := c.Op.negated()
	if pos == OpContains && f.Type != TypeFlags {
		if strings.TrimSpace(text) == "" {
			return v, []Problem{errorAt(CodeBadValue, v.Span, "`%s` needs some text to search for.", c.Op)}
		}
		return Value{Kind: KindText, Str: text}, nil
	}

	switch f.Type {
	case TypeAddr:
		return s.checkAddr(f, c, v)
	case TypePort:
		return s.checkPort(f, c, v)
	case TypeASN:
		return s.checkASN(f, c, v)
	case TypeCountry:
		return s.checkCountry(v)
	case TypeLabel:
		return s.checkLabel(v)
	case TypeDevice:
		return s.checkDevice(v)
	case TypeIface:
		return s.checkIface(f, v)
	case TypeEnum:
		return checkEnum(f, v)
	case TypeProto:
		return s.checkProto(f, v)
	case TypeUint:
		return checkUint(f, v)
	case TypeFlags:
		return checkFlags(f, v)
	case TypeMAC:
		return checkMAC(v)
	}
	return v, []Problem{errorAt(CodeBadValue, v.Span, "Unsupported field type %s.", f.Type)}
}

// checkEntity verifies that a referenced entity still exists and refreshes
// its name. A deleted entity keeps its ID with an empty name, which renders
// as "#deleted …".
func (s *session) checkEntity(v Value) (Value, []Problem) {
	deleted := func(what string, id string) (Value, []Problem) {
		v.Str = ""
		return v, []Problem{errorAt(CodeDeletedEntity, v.Span,
			"%s %s was deleted. Remove this condition or pick another %s.", what, id, strings.ToLower(what))}
	}
	switch v.Kind {
	case KindDevice:
		d, ok := s.device(v.ID)
		if !ok {
			return deleted("Device", fmt.Sprintf("#%d", v.ID))
		}
		v.Str = d.Name
	case KindLabel:
		l, ok := s.label(v.ID)
		if !ok {
			return deleted("Subnet label", fmt.Sprintf("#%d", v.ID))
		}
		v.Str = l.Name
	case KindIface:
		i, ok := s.iface(v.Iface)
		if !ok {
			return deleted("Interface", fmt.Sprintf("%d on device #%d", v.Iface.IfIndex, v.Iface.Device))
		}
		v.Str = s.ifaceDisplay(i)
	}
	return v, nil
}

// stripParenSuffix removes a trailing " (…)" display annotation, as in
// "443 (HTTPS)" or "10.0.20.15 (Accounting)".
func stripParenSuffix(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, ")") {
		if i := strings.LastIndex(s, " ("); i > 0 {
			return strings.TrimSpace(s[:i])
		}
	}
	return s
}

// subnetFieldFor maps an address field to its subnet label field, for hints.
var subnetFieldFor = map[string]string{
	"src.addr":      "src.subnet",
	"dst.addr":      "dst.subnet",
	"addr":          "subnet",
	"internal.host": "internal.subnet",
}

func (s *session) checkAddr(f *Field, c *Cmp, v Value) (Value, []Problem) {
	text := stripParenSuffix(v.Str)
	pos, _ := c.Op.negated()
	var problems []Problem
	natIPv6 := func(a netip.Addr) {
		if f.natAddr && a.Is6() && !a.Is4In6() {
			problems = append(problems, noticeAt(CodeNoNATIPv6, v.Span, "`%s` is never set for IPv6 traffic.", f.Name))
		}
	}
	if a, err := netip.ParseAddr(text); err == nil {
		if a.Zone() != "" {
			return v, []Problem{errorAt(CodeBadValue, v.Span, "`%s` has a zone; zones aren't supported.", text)}
		}
		a = a.Unmap()
		natIPv6(a)
		return Value{Kind: KindIP, Addr: a}, problems
	}
	if p, err := netip.ParsePrefix(text); err == nil {
		if pos != OpWithin {
			word := "within"
			if c.Op == OpNe || c.Op == OpNotIn {
				word = "not within"
			}
			pr := errorAt(CodeCIDRNeedsWithin, v.Span, "`%s` is a network. Use `%s` to match addresses in it.", text, word)
			if c.Op == OpEq || c.Op == OpNe {
				pr = pr.withFix(c.OpSpan, word)
			}
			return v, []Problem{pr}
		}
		norm := maskPrefix(p)
		if norm != unmapPrefix(p) {
			problems = append(problems, noticeAt(CodeCIDRNormalized, v.Span, "`%s` was read as `%s`.", text, norm).
				withFix(v.Span, norm.String()))
		}
		natIPv6(norm.Addr())
		return Value{Kind: KindCIDR, Prefix: norm}, problems
	}
	if l, ok := s.labelByName(v.Str); ok {
		if pos == OpWithin {
			return Value{Kind: KindLabel, ID: l.ID, Str: l.Name}, nil
		}
		hint := fmt.Sprintf("Use `%s within %s`", f.Name, quoteIfNeeded(l.Name))
		if sf, ok := subnetFieldFor[f.Name]; ok {
			hint += fmt.Sprintf(" or `%s = %s`", sf, quoteIfNeeded(l.Name))
		}
		return v, []Problem{errorAt(CodeLabelNeedsWithin, v.Span, "%q is a subnet label.", l.Name).withHint("%s.", hint)}
	}
	if pos == OpWithin {
		if looksNumeric(text) {
			return v, []Problem{errorAt(CodeBadValue, v.Span, "`%s` isn't a valid IP address or network.", text)}
		}
		return v, []Problem{s.unknownLabel(v)}
	}
	return v, []Problem{errorAt(CodeBadValue, v.Span, "`%s` isn't a valid IP address.", text)}
}

// looksNumeric reports whether s looks like an attempt at an address or a
// number rather than a name.
func looksNumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdefABCDEF.:/", r) {
			return false
		}
	}
	return strings.ContainsAny(s, "0123456789")
}

// maskPrefix returns p with host bits cleared and IPv4-mapped addresses as
// IPv4.
func maskPrefix(p netip.Prefix) netip.Prefix {
	return unmapPrefix(p).Masked()
}

func unmapPrefix(p netip.Prefix) netip.Prefix {
	a := p.Addr()
	if a.Is4In6() && p.Bits() >= 96 {
		return netip.PrefixFrom(a.Unmap(), p.Bits()-96)
	}
	return p
}

func (s *session) unknownLabel(v Value) Problem {
	var names []string
	for _, l := range s.loadLabels() {
		names = append(names, l.Name)
	}
	p := errorAt(CodeUnknownName, v.Span, "No subnet label named %q.", v.Str)
	return withSuggestions(p, v.Span, v.Str, names, nil)
}

// withSuggestions adds a "did you mean" hint and a fix for the best match.
// annotate, if set, adds detail to each suggestion in the hint.
func withSuggestions(p Problem, sp Span, input string, candidates []string, annotate func(string) string) Problem {
	sugg := suggest(input, slices.Values(candidates))
	if len(sugg) == 0 {
		return p
	}
	shown := make([]string, len(sugg))
	for i, n := range sugg {
		shown[i] = n
		if annotate != nil {
			if a := annotate(n); a != "" {
				shown[i] = n + " (" + a + ")"
			}
		}
	}
	return p.withHint("%s", didYouMean(shown)).withFix(sp, quoteIfNeeded(sugg[0]))
}

// parseNum parses a decimal number, reporting whether s is one.
func parseNum(s string) (uint64, bool, error) {
	if s == "" {
		return 0, false, nil
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false, nil
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	return n, true, err
}

func outOfRange(f *Field, v Value, what string) Problem {
	return errorAt(CodeOutOfRange, v.Span, "%s must be between 0 and %d.", what, f.maxValue())
}

func (s *session) checkPort(f *Field, c *Cmp, v Value) (Value, []Problem) {
	text := stripParenSuffix(v.Str)
	if n, ok, err := parseNum(text); ok {
		if err != nil || n > f.maxValue() {
			return v, []Problem{outOfRange(f, v, "Port")}
		}
		return Value{Kind: KindNum, Num: n}, nil
	}
	ports := s.servicePorts(v.Str)
	if len(ports) == 0 {
		var names []string
		for n := range serviceAliases {
			names = append(names, n)
		}
		if s.src.Services != nil {
			for n := range s.src.Services.ServiceNames() {
				names = append(names, n)
			}
		}
		slices.Sort(names)
		p := errorAt(CodeUnknownName, v.Span, "Unknown service %q.", v.Str)
		return v, []Problem{withSuggestions(p, v.Span, v.Str, names, nil)}
	}
	if c.Op.ordering() && len(ports) > 1 {
		return v, []Problem{errorAt(CodeBadValue, v.Span, "%q is several ports; use a port number with `%s`.", v.Str, c.Op)}
	}
	return Value{Kind: KindName, Str: strings.ToLower(strings.TrimSpace(v.Str))}, nil
}

var (
	// asNumberRE matches an AS number: 13335 or AS13335.
	asNumberRE = regexp.MustCompile(`^(?i:as)?([0-9]+)$`)
	// asDisplayRE matches the display forms "AS13335 Cloudflare" and
	// "13335 (Cloudflare)".
	asDisplayRE = regexp.MustCompile(`^(?:(?i:as)([0-9]+)\s.*|([0-9]+)\s*\(.*\))$`)
)

func (s *session) checkASN(f *Field, c *Cmp, v Value) (Value, []Problem) {
	text := strings.TrimSpace(v.Str)
	asNumber := func(digits string) (Value, []Problem) {
		n, err := strconv.ParseUint(digits, 10, 64)
		if err != nil || n > f.maxValue() {
			return v, []Problem{outOfRange(f, v, "An AS number")}
		}
		return Value{Kind: KindNum, Num: n}, nil
	}
	if m := asNumberRE.FindStringSubmatch(text); m != nil {
		return asNumber(m[1])
	}
	nums, canonical := s.asNames(text)
	if len(nums) == 0 {
		// A display form, unless it is an AS's actual name (checked above).
		if m := asDisplayRE.FindStringSubmatch(text); m != nil {
			return asNumber(m[1] + m[2])
		}
	}
	if len(nums) == 0 {
		p := errorAt(CodeUnknownName, v.Span, "Unknown AS %q.", v.Str)
		if s.src.ASNames == nil {
			return v, []Problem{p.withHint("AS names aren't available; use an AS number.")}
		}
		var names []string
		seen := map[string]bool{}
		for _, name := range s.src.ASNames.ASNames() {
			if !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
		slices.Sort(names)
		return v, []Problem{withSuggestions(p, v.Span, v.Str, names, func(n string) string {
			if ns := s.src.ASNames.LookupASName(n); len(ns) > 0 {
				return fmt.Sprintf("AS%d", ns[0])
			}
			return ""
		})}
	}
	if c.Op.ordering() {
		return v, []Problem{errorAt(CodeBadValue, v.Span, "Use an AS number with `%s`.", c.Op)}
	}
	var problems []Problem
	if len(nums) > 1 {
		problems = append(problems, noticeAt(CodeNameMatchesMany, v.Span, "%q matches %d ASes: %s.",
			canonical, len(nums), listNumbers("AS", nums, 5)))
	}
	return Value{Kind: KindName, Str: canonical}, problems
}

func listNumbers(prefix string, nums []uint32, limit int) string {
	var parts []string
	for i, n := range nums {
		if i == limit {
			parts = append(parts, fmt.Sprintf("and %d more", len(nums)-limit))
			break
		}
		parts = append(parts, fmt.Sprintf("%s%d", prefix, n))
	}
	return strings.Join(parts, ", ")
}

func (s *session) checkCountry(v Value) (Value, []Problem) {
	countries := s.src.Countries
	if countries == nil {
		countries = EmbeddedCountries()
	}
	if _, canonical, ok := countries.LookupCountry(v.Str); ok {
		return Value{Kind: KindName, Str: canonical}, nil
	}
	p := errorAt(CodeUnknownName, v.Span, "Unknown country %q.", v.Str)
	return v, []Problem{withSuggestions(p, v.Span, v.Str, slices.Collect(countries.CountryNames()), func(n string) string {
		if code, _, ok := countries.LookupCountry(n); ok && !strings.EqualFold(code, n) {
			return code
		}
		return ""
	})}
}

func (s *session) checkLabel(v Value) (Value, []Problem) {
	if l, ok := s.labelByName(v.Str); ok {
		return Value{Kind: KindLabel, ID: l.ID, Str: l.Name}, nil
	}
	return v, []Problem{s.unknownLabel(v)}
}

func (s *session) checkDevice(v Value) (Value, []Problem) {
	if d, ok := s.deviceByName(v.Str); ok {
		return Value{Kind: KindDevice, ID: d.ID, Str: d.Name}, nil
	}
	if a, err := netip.ParseAddr(strings.TrimSpace(v.Str)); err == nil {
		if d, ok := s.deviceByAddr(a); ok {
			return Value{Kind: KindDevice, ID: d.ID, Str: d.Name}, nil
		}
		return v, []Problem{errorAt(CodeUnknownName, v.Span, "No device has the address %s.", a)}
	}
	var names []string
	for _, d := range s.loadDevices() {
		names = append(names, d.Name)
	}
	p := errorAt(CodeUnknownName, v.Span, "No device named %q.", v.Str)
	return v, []Problem{withSuggestions(p, v.Span, v.Str, names, nil)}
}

func (s *session) checkIface(f *Field, v Value) (Value, []Problem) {
	text := strings.TrimSpace(v.Str)
	if n, ok, err := parseNum(text); ok {
		if err != nil || n > f.maxValue() {
			return v, []Problem{outOfRange(f, v, "An ifIndex")}
		}
		return Value{Kind: KindNum, Num: n}, nil
	}
	if strings.EqualFold(text, "router") {
		return Value{Kind: KindNum, Num: 0}, nil
	}
	matches := s.resolveIface(text)
	switch len(matches) {
	case 0:
		seen := map[string]bool{}
		var names []string
		for _, i := range s.loadInterfaces() {
			if !seen[i.Name] {
				seen[i.Name] = true
				names = append(names, i.Name)
			}
		}
		slices.Sort(names)
		p := errorAt(CodeUnknownName, v.Span, "No interface named %q.", v.Str)
		withS := withSuggestions(p, v.Span, v.Str, names, nil)
		if withS.Hint == "" && len(names) > 0 {
			withS = withS.withHint("Interfaces include %s.", strings.Join(names[:min(3, len(names))], ", "))
		}
		return v, []Problem{withS}
	case 1:
		i := matches[0]
		return Value{Kind: KindIface, Iface: IfaceRef{i.Device, i.IfIndex}, Str: s.ifaceDisplay(i)}, nil
	}
	devs := map[uint32]bool{}
	for _, m := range matches {
		devs[m.Device] = true
	}
	if len(devs) == 1 {
		return Value{Kind: KindName, Str: text}, []Problem{
			noticeAt(CodeNameMatchesMany, v.Span, "%q matches %d interfaces.", text, len(matches)),
		}
	}
	return Value{Kind: KindName, Str: text}, []Problem{
		noticeAt(CodeIfaceOnManyDevices, v.Span, "%q exists on %d devices; add `device = …` to pick one.", text, len(devs)),
	}
}

func checkEnum(f *Field, v Value) (Value, []Problem) {
	k := strings.ToLower(strings.TrimSpace(v.Str))
	if slices.Contains(f.Values, k) {
		return Value{Kind: KindEnum, Str: k}, nil
	}
	p := errorAt(CodeBadValue, v.Span, "`%s` isn't a valid value for %s.", v.Str, f.Label).
		withHint("Use %s.", strings.Join(f.Values, ", "))
	if sugg := suggest(v.Str, slices.Values(f.Values)); len(sugg) > 0 {
		p = p.withHint("%s", didYouMean(sugg)).withFix(v.Span, sugg[0])
	}
	return v, []Problem{p}
}

func (s *session) checkProto(f *Field, v Value) (Value, []Problem) {
	text := strings.TrimSpace(v.Str)
	if n, ok, err := parseNum(text); ok {
		if err != nil || n > f.maxValue() {
			return v, []Problem{outOfRange(f, v, "A protocol number")}
		}
		return Value{Kind: KindNum, Num: n}, nil
	}
	if _, ok := s.protocol(text); ok {
		return Value{Kind: KindName, Str: strings.ToLower(text)}, nil
	}
	var names []string
	for n := range protocolAliases {
		names = append(names, n)
	}
	if s.src.Protocols != nil {
		for n := range s.src.Protocols.ProtocolNames() {
			names = append(names, strings.ToLower(n))
		}
	}
	slices.Sort(names)
	p := errorAt(CodeUnknownName, v.Span, "Unknown protocol %q.", v.Str)
	return v, []Problem{withSuggestions(p, v.Span, v.Str, names, nil)}
}

// siMultipliers are the size suffixes counts accept (powers of 1000).
var siMultipliers = []struct {
	suffix byte
	mult   uint64
}{{'T', 1e12}, {'G', 1e9}, {'M', 1e6}, {'k', 1e3}}

func checkUint(f *Field, v Value) (Value, []Problem) {
	text := strings.TrimSpace(v.Str)
	mult := uint64(1)
	if f.counts && text != "" {
		last := text[len(text)-1]
		for _, m := range siMultipliers {
			if last == m.suffix || last == m.suffix^0x20 {
				mult = m.mult
				text = text[:len(text)-1]
				break
			}
		}
	}
	n, ok, err := parseNum(text)
	if !ok {
		hint := "Use a whole number"
		if f.counts {
			hint += ", optionally with k, M, G, or T, such as 500M"
		}
		return v, []Problem{errorAt(CodeBadValue, v.Span, "`%s` isn't a valid number.", v.Str).withHint("%s.", hint)}
	}
	if err != nil || (mult > 1 && n > f.maxValue()/mult) || n*mult > f.maxValue() {
		if f.counts {
			return v, []Problem{errorAt(CodeOutOfRange, v.Span, "`%s` is too large.", v.Str)}
		}
		return v, []Problem{outOfRange(f, v, f.Label)}
	}
	return Value{Kind: KindNum, Num: n * mult}, nil
}

// TCP flag bits, in canonical order.
var tcpFlags = []struct {
	name string
	bit  uint64
}{{"fin", 0x01}, {"syn", 0x02}, {"rst", 0x04}, {"psh", 0x08}, {"ack", 0x10}, {"urg", 0x20}, {"ece", 0x40}, {"cwr", 0x80}}

func checkFlags(f *Field, v Value) (Value, []Problem) {
	text := strings.TrimSpace(v.Str)
	if n, ok, err := parseNum(text); ok {
		if err != nil || n > f.maxValue() {
			return v, []Problem{outOfRange(f, v, "TCP flags")}
		}
		return Value{Kind: KindNum, Num: n}, nil
	}
	var bits uint64
	for part := range strings.SplitSeq(text, "+") {
		if strings.TrimSpace(part) == "" {
			return v, []Problem{errorAt(CodeBadValue, v.Span, "`%s` has an empty flag; join flags with a single +, as in syn+ack.", text)}
		}
		i := slices.IndexFunc(tcpFlags, func(fl struct {
			name string
			bit  uint64
		}) bool {
			return strings.EqualFold(fl.name, strings.TrimSpace(part))
		})
		if i < 0 {
			return v, []Problem{errorAt(CodeBadValue, v.Span, "`%s` isn't a TCP flag.", part).
				withHint("Use fin, syn, rst, psh, ack, urg, ece, or cwr, joined with + for several.")}
		}
		bits |= tcpFlags[i].bit
	}
	return Value{Kind: KindNum, Num: bits}, nil
}

var macRE = regexp.MustCompile(`^(?i:([0-9a-f]{2})[:-]([0-9a-f]{2})[:-]([0-9a-f]{2})[:-]([0-9a-f]{2})[:-]([0-9a-f]{2})[:-]([0-9a-f]{2})|([0-9a-f]{4})\.([0-9a-f]{4})\.([0-9a-f]{4}))$`)

func checkMAC(v Value) (Value, []Problem) {
	text := strings.TrimSpace(v.Str)
	m := macRE.FindStringSubmatch(text)
	if m == nil || (strings.Contains(text, ":") && strings.Contains(text, "-")) {
		return v, []Problem{errorAt(CodeBadValue, v.Span, "`%s` isn't a valid MAC address.", v.Str).
			withHint("Use the form 00:11:22:33:44:55.")}
	}
	hex := strings.Join(m[1:], "")
	n, err := strconv.ParseUint(hex, 16, 64)
	if err != nil {
		return v, []Problem{errorAt(CodeBadValue, v.Span, "`%s` isn't a valid MAC address.", v.Str)}
	}
	return Value{Kind: KindMAC, Num: n}, nil
}
