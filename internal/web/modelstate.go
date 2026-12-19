package web

import (
	"fmt"
	"github.com/jgarza9788/torrentruler/internal/dtparse"
	"strconv"
	"strings"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// ---- ModelStateDictionary ----

type msEntry struct {
	key       string
	raw       []string // nil: no value recorded
	hasRaw    bool
	attempted string
	errors    []string
}

// ModelState is the ModelStateDictionary (keys compare ignoring case), in insertion order.
type ModelState struct {
	entries []*msEntry
}

func (m *ModelState) get(key string) *msEntry {
	for _, e := range m.entries {
		if dotnet.EqualsIgnoreCase(e.key, key) {
			return e
		}
	}
	return nil
}

func (m *ModelState) getOrAdd(key string) *msEntry {
	if e := m.get(key); e != nil {
		return e
	}
	e := &msEntry{key: key}
	m.entries = append(m.entries, e)
	return e
}

func (m *ModelState) setValue(key string, raw []string) {
	e := m.getOrAdd(key)
	e.raw, e.hasRaw = raw, true
	e.attempted = strings.Join(raw, ",")
}

// AddError is ModelState.AddModelError(key, message).
func (m *ModelState) AddError(key, msg string) {
	e := m.getOrAdd(key)
	e.errors = append(e.errors, msg)
}

// IsValid reports no errors anywhere.
func (m *ModelState) IsValid() bool {
	for _, e := range m.entries {
		if len(e.errors) > 0 {
			return false
		}
	}
	return true
}

func (m *ModelState) hasErrors(key string) bool {
	e := m.get(key)
	return e != nil && len(e.errors) > 0
}

// invalidUnder reports a binding error at key or below it (ModelStateDictionary validation
// state Invalid), which skips validating that node.
func (m *ModelState) invalidUnder(key string) bool {
	for _, e := range m.entries {
		if len(e.errors) == 0 {
			continue
		}
		if dotnet.EqualsIgnoreCase(e.key, key) || key == "" ||
			len(e.key) > len(key) && dotnet.EqualsIgnoreCase(e.key[:len(key)], key) && (e.key[len(key)] == '.' || e.key[len(key)] == '[') {
			return true
		}
	}
	return false
}

// ---- metadata ----

type fieldType int

const (
	ftString     fieldType = iota // string (non-nullable reference: implicitly required)
	ftNullString                  // string?
	ftInt
	ftNullInt
	ftBool
	ftEnum
	ftNullEnum
	ftNullDateTime
	ftIntArray
	ftStringList // List<string> / string[] (non-nullable reference)
	ftIntList    // List<int>
)

type validatorKind int

const (
	vRequired validatorKind = iota
	vMinLength
	vRange
	vRegex
	vCompare
)

type validator struct {
	kind     validatorKind
	n        int // MinLength
	min, max int // Range
	pattern  string
	other    string // Compare: the other property name
	message  string // ErrorMessage, "" = default
}

// field is the ModelMetadata of one bound property or parameter.
type field struct {
	name       string
	display    string
	typ        fieldType
	enumNames  []string // ftEnum: names in value order (value = index)
	validators []validator
}

func (f *field) displayName() string {
	if f.display != "" {
		return f.display
	}
	return f.name
}

// implicitRequired: a non-nullable value type, or a non-nullable reference type in a nullable
// context, without an explicit [Required].
func (f *field) allValidators() []validator {
	for _, v := range f.validators {
		if v.kind == vRequired {
			return f.validators
		}
	}
	switch f.typ {
	case ftNullString, ftNullInt, ftNullEnum, ftNullDateTime:
		return f.validators
	}
	return append(append([]validator{}, f.validators...), validator{kind: vRequired})
}

func (v validator) errorMessage(f *field, fields []*field) string {
	name := f.displayName()
	switch v.kind {
	case vRequired:
		if v.message != "" {
			return v.message
		}
		return fmt.Sprintf("The %s field is required.", name)
	case vMinLength:
		if v.message != "" {
			return v.message
		}
		return fmt.Sprintf("The field %s must be a string or array type with a minimum length of '%d'.", name, v.n)
	case vRange:
		if v.message != "" {
			return v.message
		}
		return fmt.Sprintf("The field %s must be between %d and %d.", name, v.min, v.max)
	case vRegex:
		if v.message != "" {
			return v.message
		}
		return fmt.Sprintf("The field %s must match the regular expression '%s'.", name, v.pattern)
	case vCompare:
		if v.message != "" {
			return v.message
		}
		other := v.other
		for _, o := range fields {
			if o.name == v.other {
				other = o.displayName()
			}
		}
		return fmt.Sprintf("'%s' and '%s' do not match.", name, other)
	}
	return ""
}

// clientAttrs adds the data-val-* attributes (DataAnnotations client adapters).
func (f *field) clientAttrs(b *tagBuilder, fields []*field) {
	vs := f.allValidators()
	if len(vs) == 0 {
		return
	}
	set := func(k, v string) { b.merge(k, v, false) }
	for _, v := range vs {
		msg := v.errorMessage(f, fields)
		set("data-val", "true")
		switch v.kind {
		case vRequired:
			set("data-val-required", msg)
		case vMinLength:
			set("data-val-minlength", msg)
			set("data-val-minlength-min", strconv.Itoa(v.n))
		case vRange:
			set("data-val-range", msg)
			set("data-val-range-max", strconv.Itoa(v.max))
			set("data-val-range-min", strconv.Itoa(v.min))
		case vRegex:
			set("data-val-regex", msg)
			set("data-val-regex-pattern", v.pattern)
		case vCompare:
			set("data-val-equalto", msg)
			set("data-val-equalto-other", "*."+v.other)
		}
	}
}

// ---- value providers ----

// valueProvider is the composite of the form, route-value and query-string providers.
type valueProvider struct {
	x *Ctx
}

func (p valueProvider) sources() [][]kv {
	var out [][]kv
	if p.x.hasFormContentType() {
		p.x.loadForm()
		out = append(out, p.x.form)
	}
	var route []kv
	for k, v := range p.x.routeVals {
		route = append(route, kv{k, v})
	}
	out = append(out, route, p.x.query)
	return out
}

// containsPrefix is IValueProvider.ContainsPrefix.
func (p valueProvider) containsPrefix(prefix string) bool {
	for _, src := range p.sources() {
		for _, e := range src {
			if prefix == "" {
				return true
			}
			k := e.k
			if dotnet.EqualsIgnoreCase(k, prefix) {
				return true
			}
			if len(k) > len(prefix) && dotnet.EqualsIgnoreCase(k[:len(prefix)], prefix) && (k[len(prefix)] == '.' || k[len(prefix)] == '[') {
				return true
			}
		}
	}
	return false
}

// values is GetValue(key): the values of the first provider that has the key.
func (p valueProvider) values(key string) ([]string, bool) {
	for _, src := range p.sources() {
		var vals []string
		found := false
		for _, e := range src {
			if dotnet.EqualsIgnoreCase(e.k, key) {
				vals = append(vals, e.v)
				found = true
			}
		}
		if found {
			return vals, true
		}
	}
	return nil, false
}

// ---- binding ----

// binder binds one model (a [BindProperty] property or a handler parameter) into ModelState.
type binder struct {
	x  *Ctx
	ms *ModelState
	vp valueProvider
}

func (x *Ctx) newBinder() *binder {
	if x.ms == nil {
		x.ms = &ModelState{}
	}
	return &binder{x: x, ms: x.ms, vp: valueProvider{x: x}}
}

// modelName is ParameterBinder's choice of prefix for a top-level model.
func (b *binder) modelName(name string) string {
	if b.vp.containsPrefix(name) {
		return name
	}
	return ""
}

func join(prefix, name string) string {
	if prefix == "" {
		return name
	}
	if name == "" {
		return prefix
	}
	return prefix + "." + name
}

// boundValue is the result of binding one simple value.
type boundValue struct {
	set   bool   // the model was set (a value was present and converted, or was empty)
	isNil bool   // set to null
	s     string // the first value (strings)
	i     int64
	b     bool
	ints  []int
	strs  []string
}

// bindSimple is SimpleTypeModelBinder for key and f's type.
func (b *binder) bindSimple(key string, f *field) boundValue {
	vals, ok := b.vp.values(key)
	if !ok {
		return boundValue{}
	}
	b.ms.setValue(key, vals)
	first := ""
	if len(vals) > 0 {
		first = vals[0]
	}
	switch f.typ {
	case ftString, ftNullString:
		if isWhiteOnly(first) {
			return boundValue{set: true, isNil: true}
		}
		return boundValue{set: true, s: first}
	}
	if isWhiteOnly(first) {
		if f.typ == ftNullInt || f.typ == ftNullEnum || f.typ == ftNullDateTime {
			return boundValue{set: true, isNil: true}
		}
		b.ms.AddError(key, fmt.Sprintf("The value '%s' is invalid.", b.ms.get(key).attempted))
		return boundValue{}
	}
	bad := func() boundValue {
		b.ms.AddError(key, fmt.Sprintf("The value '%s' is not valid for %s.", b.ms.get(key).attempted, f.displayName()))
		return boundValue{}
	}
	switch f.typ {
	case ftInt, ftNullInt:
		v, ok := int32Converter(first)
		if !ok {
			return bad()
		}
		return boundValue{set: true, i: int64(v)}
	case ftBool:
		v, ok := parseBoolNet(first)
		if !ok {
			return bad()
		}
		return boundValue{set: true, b: v}
	case ftEnum, ftNullEnum:
		v, ok := enumConverter(first, f.enumNames)
		if !ok {
			return bad()
		}
		// EnumTypeModelBinder.CheckModel: the value must be defined.
		if v < 0 || v >= int64(len(f.enumNames)) {
			b.ms.AddError(key, fmt.Sprintf("The value '%s' is invalid.", b.ms.get(key).attempted))
			return boundValue{}
		}
		return boundValue{set: true, i: v}
	case ftNullDateTime:
		// DateTimeConverter: DateTime.Parse(text.Trim(), invariant culture). Any exception the
		// parse throws becomes a model error (SimpleTypeModelBinder catches them all).
		d, err := dtparse.ParseDateTime(strings.TrimFunc(first, func(r rune) bool { return r <= 0xffff && isWhite16(uint16(r)) }), dtparse.None)
		if err != nil {
			return bad()
		}
		return boundValue{set: true, i: d.Ticks}
	}
	return boundValue{}
}

// isWhiteOnly is string.IsNullOrWhiteSpace.
func isWhiteOnly(s string) bool {
	for _, r := range s {
		if !isWhite16(uint16(r)) || r > 0xffff {
			return false
		}
	}
	return true
}

// int32Converter is Int32Converter.ConvertFrom(string): trimmed, "0x"/"&h"/"#" hex, else
// int.Parse(NumberStyles.Integer, invariant).
func int32Converter(s string) (int32, bool) {
	t := strings.TrimFunc(s, func(r rune) bool { return r <= 0xffff && isWhite16(uint16(r)) })
	if strings.HasPrefix(t, "#") {
		return parseHex32(t[1:])
	}
	if len(t) >= 2 && (t[0] == '0' && (t[1] == 'x' || t[1] == 'X') || t[0] == '&' && (t[1] == 'h' || t[1] == 'H')) {
		return parseHex32(t[2:])
	}
	return dotnet.ParseInt32(t)
}

// parseHex32 is Convert.ToInt32(s, 16): two's complement, up to 8 digits.
func parseHex32(s string) (int32, bool) {
	if s == "" || len(s) > 8 {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, false
	}
	return int32(uint32(v)), true
}

// parseBoolNet is BooleanConverter: bool.Parse of the trimmed text.
func parseBoolNet(s string) (bool, bool) {
	t := strings.TrimFunc(s, func(r rune) bool { return r == 0 || r <= 0xffff && isWhite16(uint16(r)) })
	switch {
	case dotnet.EqualsIgnoreCase(t, "true"):
		return true, true
	case dotnet.EqualsIgnoreCase(t, "false"):
		return false, true
	}
	return false, false
}

// enumConverter is EnumConverter.ConvertFrom: Enum.Parse(type, text, ignoreCase: true) (names,
// comma lists and numbers), then IsDefined is not checked.
func enumConverter(s string, names []string) (int64, bool) {
	v, ok := domain.ParseEnum(s, names, true)
	return int64(v), ok
}

// ---- validation ----

// validateField runs f's validators against value (nil for null) at key, unless the key
// already holds a binding error. fields gives the container's other properties for Compare.
func (b *binder) validateField(key string, f *field, value any, fields []*field, container map[string]any) {
	if b.ms.invalidUnder(key) {
		return
	}
	for _, v := range f.allValidators() {
		if !v.isValid(value, container) {
			b.ms.AddError(key, v.errorMessage(f, fields))
		}
	}
	b.ms.getOrAdd(key) // ValidationVisitor marks the node (Valid/Skipped)
}

func (v validator) isValid(value any, container map[string]any) bool {
	switch v.kind {
	case vRequired:
		if value == nil {
			return false
		}
		if s, ok := value.(string); ok {
			return strings.TrimSpace(s) != "" && !isWhiteOnly(s)
		}
		return true
	case vMinLength:
		if value == nil {
			return true
		}
		if t, ok := value.(string); ok {
			return utf16Len(t) >= v.n
		}
		return true
	case vRange:
		if value == nil {
			return true
		}
		if s, ok := value.(string); ok && s == "" {
			return true
		}
		n, ok := value.(int64)
		if !ok {
			return true
		}
		return n >= int64(v.min) && n <= int64(v.max)
	case vRegex:
		// RegularExpressionAttribute: the first match must cover the whole text. The only pattern
		// used is SourceNaming.NamePattern, whose '$' also matches before a final "\n" -- which
		// then leaves the match one character short.
		if value == nil {
			return true
		}
		s := fmt.Sprint(value)
		if s == "" {
			return true
		}
		return domain.IsValidName(s) && !strings.HasSuffix(s, "\n")
	case vCompare:
		other := container[v.other]
		return fmt.Sprint(value) == fmt.Sprint(other) && (value == nil) == (other == nil)
	}
	return true
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xffff {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// msSegments splits a key the way ModelStateDictionary.FindNext does: at '.' (dropped) and
// before '[' (kept with the segment that follows).
func msSegments(key string) []string {
	if key == "" {
		return nil
	}
	var out []string
	start := 0
	for i := 0; i <= len(key); i++ {
		if i == len(key) || key[i] == '.' || key[i] == '[' {
			out = append(out, key[start:i])
			if i < len(key) && key[i] == '[' {
				start = i
			} else {
				start = i + 1
			}
		}
	}
	return out
}

// msLess is ModelStateNode.BinarySearch's order: shorter first, then ordinal ignoring case.
func msLess(a, b string) bool {
	la, lb := dotnet.Len16(a), dotnet.Len16(b)
	if la != lb {
		return la < lb
	}
	return dotnet.CompareOrdinalIgnoreCase(a, b) < 0
}

type msNode struct {
	seg      string
	entry    *msEntry // nil: container node
	children []*msNode
}

func (n *msNode) child(seg string, add bool) *msNode {
	for _, c := range n.children {
		if dotnet.EqualsIgnoreCase(c.seg, seg) && dotnet.Len16(c.seg) == dotnet.Len16(seg) {
			return c
		}
	}
	if !add {
		return nil
	}
	c := &msNode{seg: seg}
	i := 0
	for i < len(n.children) && msLess(n.children[i].seg, seg) {
		i++
	}
	n.children = append(n.children, nil)
	copy(n.children[i+1:], n.children[i:])
	n.children[i] = c
	return c
}

// ordered is the dictionary's enumeration order: the root, then breadth-first over the
// segment tree, children in msLess order. Entries are matched to nodes the way GetOrAddNode
// resolves their keys (the first key added for a node owns it).
func (m *ModelState) ordered() []*msEntry {
	root := &msNode{}
	for _, e := range m.entries {
		n := root
		for _, s := range msSegments(e.key) {
			n = n.child(s, true)
		}
		if n.entry == nil {
			n.entry = e
		}
	}
	var out []*msEntry
	if root.entry != nil {
		out = append(out, root.entry)
	}
	queue := []*msNode{root}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		for _, c := range n.children {
			if len(c.children) > 0 {
				queue = append(queue, c)
			}
			if c.entry != nil {
				out = append(out, c.entry)
			}
		}
	}
	return out
}
