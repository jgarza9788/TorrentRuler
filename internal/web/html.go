package web

import (
	"bytes"
	"sort"
	"strings"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// hw writes Razor output: raw markup as written in the .cshtml, and @-expressions HTML-encoded.
type hw struct {
	b *bytes.Buffer
	x *Ctx
}

func (w *hw) raw(s string) { w.b.WriteString(s) }
func (w *hw) enc(s string) { w.b.WriteString(HtmlEncode(s)) }

// attr is one attribute of a tag-helper element.
type attr struct {
	name      string
	value     string
	minimized bool // written as just the name
	html      bool // value is already HTML (written as is)
}

// sa is a static attribute as written in the markup (its value is used as is).
func sa(name, value string) attr { return attr{name: name, value: value, html: true} }

// da is an attribute whose value comes from an expression (HTML-encoded on output).
func da(name, value string) attr { return attr{name: name, value: value} }

// ma is a minimized attribute (no value).
func ma(name string) attr { return attr{name: name, minimized: true} }

// tagOut is a TagHelperOutput: the element name, its attributes in order, and the content
// slots tag helpers fill.
type tagOut struct {
	tag         string
	attrs       []attr
	selfClosing bool
	preContent  string
	content     *string // nil: the element's own child content
	postContent string
	postElement string
}

func (t *tagOut) find(name string) int {
	for i, a := range t.attrs {
		if dotnet.EqualsIgnoreCase(a.name, name) {
			return i
		}
	}
	return -1
}

func (t *tagOut) has(name string) bool { return t.find(name) >= 0 }

// set is TagHelperAttributeList.SetAttribute: replaces the first match in place (dropping the
// others), or appends.
func (t *tagOut) set(a attr) {
	i := t.find(a.name)
	if i < 0 {
		t.attrs = append(t.attrs, a)
		return
	}
	t.attrs[i] = a
	for j := len(t.attrs) - 1; j > i; j-- {
		if dotnet.EqualsIgnoreCase(t.attrs[j].name, a.name) {
			t.attrs = append(t.attrs[:j], t.attrs[j+1:]...)
		}
	}
}

func (t *tagOut) remove(name string) {
	for j := len(t.attrs) - 1; j >= 0; j-- {
		if dotnet.EqualsIgnoreCase(t.attrs[j].name, name) {
			t.attrs = append(t.attrs[:j], t.attrs[j+1:]...)
		}
	}
}

// mergeBuilder is TagHelperOutputExtensions.MergeAttributes(tagBuilder): the builder's attributes
// in its (sorted) order are appended when missing; a class is combined with a space.
func (t *tagOut) mergeBuilder(b *tagBuilder) {
	for _, k := range b.keys() {
		v := b.attrs[strings.ToLower(k)]
		i := t.find(v.name)
		if i < 0 {
			t.attrs = append(t.attrs, attr{name: v.name, value: v.value})
			continue
		}
		if dotnet.EqualsIgnoreCase(v.name, "class") {
			old := t.attrs[i]
			left := old.value
			if !old.html {
				left = HtmlEncode(left)
			}
			t.attrs[i] = attr{name: old.name, value: left + " " + HtmlEncode(v.value), html: true}
		}
	}
}

// writeStart writes the start tag.
func (w *hw) writeStart(tag string, attrs []attr, selfClosing bool) {
	w.raw("<" + tag)
	for _, a := range attrs {
		w.raw(" " + a.name)
		if a.minimized {
			continue
		}
		w.raw(`="`)
		if a.html {
			w.raw(a.value)
		} else {
			w.enc(a.value)
		}
		w.raw(`"`)
	}
	if selfClosing {
		w.raw(" />")
	} else {
		w.raw(">")
	}
}

// el writes a tag-helper element; body writes the child content when t.content is nil.
func (w *hw) el(t *tagOut, body func()) {
	w.writeStart(t.tag, t.attrs, t.selfClosing)
	if !t.selfClosing {
		w.raw(t.preContent)
		if t.content != nil {
			w.raw(*t.content)
		} else if body != nil {
			body()
		}
		w.raw(t.postContent)
		w.raw("</" + t.tag + ">")
	}
	w.raw(t.postElement)
}

// tagBuilder is Mvc.Rendering.TagBuilder: attributes kept sorted ignoring case.
type tagBuilder struct {
	tag      string
	attrs    map[string]attr // key: lower-cased name
	inner    string          // HTML
	hasInner bool
}

func newTagBuilder(tag string) *tagBuilder { return &tagBuilder{tag: tag, attrs: map[string]attr{}} }

func (b *tagBuilder) keys() []string {
	ks := make([]string, 0, len(b.attrs))
	for k := range b.attrs {
		ks = append(ks, k)
	}
	sort.Slice(ks, func(i, j int) bool { return compareOrdinalIgnoreCase(ks[i], ks[j]) < 0 })
	return ks
}

// compareOrdinalIgnoreCase is StringComparer.OrdinalIgnoreCase.Compare for the ASCII names used.
func compareOrdinalIgnoreCase(a, b string) int {
	return strings.Compare(upperInv(a), upperInv(b))
}

func (b *tagBuilder) get(name string) (string, bool) {
	a, ok := b.attrs[strings.ToLower(name)]
	return a.value, ok
}

func (b *tagBuilder) merge(name, value string, replace bool) {
	k := strings.ToLower(name)
	if _, ok := b.attrs[k]; ok && !replace {
		return
	}
	b.attrs[k] = attr{name: name, value: value}
}

func (b *tagBuilder) addCSSClass(v string) {
	if old, ok := b.get("class"); ok {
		b.attrs["class"] = attr{name: "class", value: old + " " + v}
		return
	}
	b.attrs["class"] = attr{name: "class", value: v}
}

func (b *tagBuilder) setInnerText(s string) {
	b.inner = HtmlEncode(s)
	b.hasInner = true
}

func (b *tagBuilder) appendInnerHTML(s string) {
	b.inner += s
	b.hasInner = true
}

// render writes the builder as a normal element.
func (b *tagBuilder) render() string {
	var buf bytes.Buffer
	w := &hw{b: &buf}
	w.raw("<" + b.tag)
	for _, k := range b.keys() {
		a := b.attrs[k]
		w.raw(" " + a.name + `="`)
		w.enc(a.value)
		w.raw(`"`)
	}
	w.raw(">")
	w.raw(b.inner)
	w.raw("</" + b.tag + ">")
	return buf.String()
}

// renderSelfClosing writes the builder as "<tag ... />".
func (b *tagBuilder) renderSelfClosing() string {
	var buf bytes.Buffer
	w := &hw{b: &buf}
	w.raw("<" + b.tag)
	for _, k := range b.keys() {
		a := b.attrs[k]
		w.raw(" " + a.name + `="`)
		w.enc(a.value)
		w.raw(`"`)
	}
	w.raw(" />")
	return buf.String()
}

// sanitizedID is TagBuilder.CreateSanitizedId with "_".
func sanitizedID(name string) string {
	if name == "" {
		return ""
	}
	ok := func(c rune) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == ':' || c == '_'
	}
	r := []rune(name)
	var b strings.Builder
	first := r[0]
	if !(first >= 'a' && first <= 'z' || first >= 'A' && first <= 'Z') {
		first = 'z'
	}
	b.WriteRune(first)
	for _, c := range r[1:] {
		if ok(c) {
			b.WriteRune(c)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}
