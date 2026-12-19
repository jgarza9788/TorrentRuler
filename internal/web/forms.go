package web

import (
	"strconv"
	"strings"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// formContext is ViewContext.FormContext: the fields whose validation attributes were rendered,
// the invariant-culture fields, and the content rendered at the end of the form.
type formContext struct {
	rendered  map[string]bool
	invariant map[string]bool
	endOfForm []string
	canEnd    bool
}

func newFormContext(inForm bool) *formContext {
	return &formContext{rendered: map[string]bool{}, invariant: map[string]bool{}, canEnd: inForm}
}

// fctx returns the current form context.
func (w *hw) fctx() *formContext {
	if w.x.fc == nil {
		w.x.fc = newFormContext(false)
	}
	return w.x.fc
}

// beginForm/endForm bracket a <form> element (RenderAtEndOfFormTagHelper + FormTagHelper).
// endForm returns the PostContent: the antiforgery token for a post form without an explicit
// action, then the end-of-form content (checkbox hidden inputs).
func (w *hw) beginForm() { w.x.fc = newFormContext(true) }

func (w *hw) endForm(antiforgery bool) string {
	fc := w.fctx()
	post := ""
	if antiforgery {
		post = w.x.antiforgeryInput()
	}
	post += strings.Join(fc.endOfForm, "")
	w.x.fc = newFormContext(false)
	return post
}

// form writes a <form> processed by the form tag helpers: attrs as written, an optional generated
// action, and the body.
func (w *hw) form(attrs []attr, action string, body func()) {
	t := &tagOut{tag: "form", attrs: attrs}
	method := ""
	if i := t.find("method"); i >= 0 {
		method = t.attrs[i].value
	}
	af := true
	if i := t.find("action"); i >= 0 {
		if t.attrs[i].value != "" {
			af = false
		} else if strings.EqualFold(orDefault(method, "get"), "get") {
			af = false
		}
	} else {
		if action != "" {
			b := newTagBuilder("form")
			b.merge("action", action, true)
			if method == "" {
				method = "post"
			}
			b.merge("method", method, true)
			t.mergeBuilder(b)
		} else if method == "" {
			method = "get"
		}
		if strings.EqualFold(method, "get") {
			af = false
		}
	}
	w.beginForm()
	w.writeStart("form", t.attrs, false)
	body()
	w.raw(w.endForm(af))
	w.raw("</form>")
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// fieldRef is "asp-for": the full html field name, its metadata and the model value.
type fieldRef struct {
	name  string // "Input.Username"
	f     *field
	value any // string / int64 / bool / nil
	group []*field
}

func (r fieldRef) id() string { return sanitizedID(r.name) }

// formatValue is ViewDataDictionary.FormatValue without a format (invariant culture).
func formatValue(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case *string:
		if t == nil {
			return ""
		}
		return *t
	case int64:
		return strconv.FormatInt(t, 10)
	case int:
		return strconv.Itoa(t)
	case *int:
		if t == nil {
			return ""
		}
		return strconv.Itoa(*t)
	case bool:
		if t {
			return "True"
		}
		return "False"
	}
	return ""
}

// msValue is GetModelStateValue(key, string): the first raw value.
func (x *Ctx) msValue(key string) (string, bool) {
	if x.ms == nil {
		return "", false
	}
	e := x.ms.get(key)
	if e == nil || !e.hasRaw {
		return "", false
	}
	if len(e.raw) == 0 {
		return "", false
	}
	return e.raw[0], true
}

// input renders <input asp-for=...> (InputTagHelper). attrs are the element's other attributes
// in order; inputType is the "type" attribute if written ("" = inferred).
func (w *hw) input(r fieldRef, attrs []attr) {
	t := &tagOut{tag: "input", attrs: attrs, selfClosing: true}
	typ := ""
	if i := t.find("type"); i >= 0 {
		typ = strings.ToLower(t.attrs[i].value)
	} else {
		switch r.f.typ {
		case ftInt, ftNullInt:
			typ = "number"
		case ftBool:
			typ = "checkbox"
		default:
			typ = "text"
		}
		t.set(sa("type", typ))
	}
	x := w.x
	fc := w.fctx()
	b := newTagBuilder("input")
	switch typ {
	case "checkbox":
		hidden := newTagBuilder("input")
		hidden.merge("type", "hidden", false)
		hidden.merge("value", "false", false)
		hidden.merge("name", r.name, false)
		if i := t.find("form"); i >= 0 {
			// InputTagHelper.GenerateCheckBox: the hidden input belongs to the same form.
			hidden.merge("form", t.attrs[i].value, false)
		}
		var h string
		if t.selfClosing {
			h = hidden.renderSelfClosing()
		} else {
			h = hidden.renderStart()
		}
		if fc.canEnd {
			fc.endOfForm = append(fc.endOfForm, h)
		} else {
			t.postElement += h
		}
		checked := false
		if v, ok := r.value.(bool); ok {
			checked = v
		}
		if s, ok := x.msValue(r.name); ok && !isWhiteOnly(s) {
			// GetModelStateValue(name, typeof(bool)): BooleanConverter, which throws for
			// anything but true/false.
			v, ok := parseBoolNet(s)
			if !ok {
				panic(dotnet.NewException("FormatException", s+" is not a valid value for Boolean."))
			}
			checked = v
		}
		b.merge("type", "checkbox", false)
		b.merge("name", r.name, true)
		if checked {
			b.merge("checked", "checked", false)
		}
		b.merge("value", "true", false)
	case "password":
		b.merge("type", "password", false)
		b.merge("name", r.name, true)
	default:
		b.merge("type", typ, false)
		b.merge("name", r.name, true)
		val := formatValue(r.value)
		if typ == "number" || typ == "range" {
			fc.invariant[r.name] = true
		}
		if s, ok := x.msValue(r.name); ok {
			val = s
		}
		if typ != "file" && typ != "image" {
			b.merge("value", val, true)
		}
	}
	if _, ok := b.get("id"); !ok {
		if id := r.id(); id != "" {
			b.merge("id", id, false)
		}
	}
	if x.ms != nil && x.ms.hasErrors(r.name) {
		b.addCSSClass("input-validation-error")
	}
	if !fc.rendered[r.name] {
		fc.rendered[r.name] = true
		r.f.clientAttrs(b, r.group)
	}
	t.mergeBuilder(b)
	if fc.invariant[r.name] {
		t.postElement += `<input name="__Invariant" type="hidden" value="` + HtmlEncode(r.name) + `" />`
	}
	w.el(t, nil)
}

// renderStart writes "<tag ...>" (TagRenderMode.StartTag).
func (b *tagBuilder) renderStart() string {
	s := b.renderSelfClosing()
	return strings.TrimSuffix(s, " />") + ">"
}

// label renders <label asp-for=...> (LabelTagHelper); content is the child content ("" = the
// display name).
func (w *hw) label(r fieldRef, attrs []attr, content string) {
	t := &tagOut{tag: "label", attrs: attrs}
	b := newTagBuilder("label")
	b.merge("for", r.id(), false)
	t.mergeBuilder(b)
	if strings.TrimSpace(content) == "" {
		c := HtmlEncode(r.f.displayName())
		t.content = &c
	} else {
		t.content = &content
	}
	w.el(t, nil)
}

// validationMessage renders <span asp-validation-for=...> (ValidationMessageTagHelper).
func (w *hw) validationMessage(r fieldRef, attrs []attr) {
	t := &tagOut{tag: "span", attrs: attrs}
	b := newTagBuilder("span")
	var msg *string
	if w.x.ms != nil {
		if e := w.x.ms.get(r.name); e != nil && len(e.errors) > 0 {
			m := e.errors[0]
			for _, er := range e.errors {
				if er != "" {
					m = er
					break
				}
			}
			msg = &m
		}
	}
	if msg != nil {
		b.addCSSClass("field-validation-error")
		b.setInnerText(*msg)
	} else {
		b.addCSSClass("field-validation-valid")
	}
	b.merge("data-valmsg-for", r.name, false)
	b.merge("data-valmsg-replace", "true", false)
	t.mergeBuilder(b)
	if b.hasInner {
		c := b.inner
		t.content = &c
	}
	w.el(t, nil)
}

// validationSummary renders <div asp-validation-summary="All|ModelOnly"> (the order of
// ModelState entries follows the page model's properties: props lists the keys in that order).
func (w *hw) validationSummary(attrs []attr, modelOnly bool, props []string) {
	ms := w.x.ms
	if ms == nil {
		ms = &ModelState{}
	}
	if modelOnly {
		e := ms.get("")
		if e == nil || len(e.errors) == 0 {
			return
		}
	}
	var entries []*msEntry
	if modelOnly {
		entries = []*msEntry{ms.get("")}
	} else if len(ms.entries) > 0 {
		seen := map[*msEntry]bool{}
		for _, k := range props {
			if e := ms.get(k); e != nil && !seen[e] {
				entries = append(entries, e)
				seen[e] = true
			}
		}
		if e := ms.get(""); e != nil && !seen[e] {
			entries = append(entries, e)
			seen[e] = true
		}
		for _, e := range ms.ordered() {
			if !seen[e] {
				entries = append(entries, e)
				seen[e] = true
			}
		}
	}
	var ul strings.Builder
	ul.WriteString("<ul>")
	any := false
	for _, e := range entries {
		for _, m := range e.errors {
			if m != "" {
				ul.WriteString("<li>" + HtmlEncode(m) + "</li>\n")
				any = true
			}
		}
	}
	if !any {
		ul.WriteString("<li style=\"display:none\"></li>\n")
	}
	ul.WriteString("</ul>")
	t := &tagOut{tag: "div", attrs: attrs}
	b := newTagBuilder("div")
	if ms.IsValid() {
		b.addCSSClass("validation-summary-valid")
	} else {
		b.addCSSClass("validation-summary-errors")
	}
	if !modelOnly {
		b.merge("data-valmsg-summary", "true", false)
	}
	t.mergeBuilder(b)
	t.postContent = ul.String()
	w.el(t, func() {})
}

// textarea renders <textarea asp-for=...> (TextAreaTagHelper): a newline, then the value.
func (w *hw) textarea(r fieldRef, attrs []attr) {
	t := &tagOut{tag: "textarea", attrs: attrs}
	x := w.x
	fc := w.fctx()
	b := newTagBuilder("textarea")
	if _, ok := b.get("id"); !ok {
		if id := r.id(); id != "" {
			b.merge("id", id, false)
		}
	}
	b.merge("name", r.name, true)
	if x.ms != nil && x.ms.hasErrors(r.name) {
		b.addCSSClass("input-validation-error")
	}
	if !fc.rendered[r.name] {
		fc.rendered[r.name] = true
		r.f.clientAttrs(b, r.group)
	}
	// GenerateTextArea: ModelState's AttemptedValue (all the posted values, comma-joined), else
	// the model's value.
	val := formatValue(r.value)
	if x.ms != nil {
		if e := x.ms.get(r.name); e != nil && e.hasRaw && len(e.raw) > 0 {
			val = e.attempted
		}
	}
	t.mergeBuilder(b)
	c := "\n" + HtmlEncode(val)
	t.content = &c
	w.el(t, nil)
}

// selectFor renders <select asp-for=...> (SelectTagHelper) around body, which writes the
// <option> elements; selected reports whether an option with that value is selected
// (OptionTagHelper against DefaultHtmlGenerator.GetCurrentValues). Only single-valued enum and
// string properties are supported.
func (w *hw) selectFor(r fieldRef, attrs []attr, body func(selected func(value string) bool)) {
	x := w.x
	fc := w.fctx()
	var current []string // compared ignoring case
	var item any
	if s, ok := x.msValue(r.name); ok {
		item = s
	} else {
		item = r.value
	}
	if item != nil {
		names := r.f.enumNames
		isEnum := r.f.typ == ftEnum || r.f.typ == ftNullEnum
		addEnum := func(v int) {
			current = append(current, strconv.Itoa(v))
			if v >= 0 && v < len(names) {
				current = append(current, names[v])
			}
		}
		isName := func(s string) bool {
			for _, n := range names {
				if n == s {
					return true
				}
			}
			return false
		}
		switch v := item.(type) {
		case string:
			if !isEnum || !isName(domain.Trim(v)) {
				current = append(current, v)
			}
			if isEnum && v != "" {
				if n, ok := domain.ParseEnum(v, names, false); ok {
					addEnum(n)
				}
			}
		case int64:
			// The model's enum value: Convert.ToString gives its name (or number).
			text := domain.EnumName(int(v), names)
			if !isName(domain.Trim(text)) {
				current = append(current, text)
			}
			addEnum(int(v))
		}
	}
	selected := func(value string) bool {
		for _, c := range current {
			if dotnet.EqualsIgnoreCase(c, value) {
				return true
			}
		}
		return false
	}
	t := &tagOut{tag: "select", attrs: attrs}
	b := newTagBuilder("select")
	if id := r.id(); id != "" {
		b.merge("id", id, false)
	}
	b.merge("name", r.name, true)
	if x.ms != nil && x.ms.hasErrors(r.name) {
		b.addCSSClass("input-validation-error")
	}
	if !fc.rendered[r.name] {
		fc.rendered[r.name] = true
		r.f.clientAttrs(b, r.group)
	}
	t.mergeBuilder(b)
	w.el(t, func() { body(selected) })
}
