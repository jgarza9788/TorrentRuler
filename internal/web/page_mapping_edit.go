package web

import (
	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// ---- Settings/EditPathMapping ----

var (
	pmID      = &field{name: "Id", typ: ftNullInt}
	pmSource  = &field{name: "SourcePrefix", display: "Source prefix", typ: ftString, validators: []validator{{kind: vRequired}}}
	pmCanon   = &field{name: "CanonicalPrefix", display: "Canonical prefix", typ: ftString, validators: []validator{{kind: vRequired}}}
	pmEnabled = &field{name: "Enabled", typ: ftBool}
	pmFields  = []*field{pmID, pmSource, pmCanon, pmEnabled}
)

// mappingInput is EditPathMappingModel.InputModel; strings are nil when binding set them null.
type mappingInput struct {
	id            *int
	source, canon *string
	enabled       bool
}

type mappingEditState struct{ in mappingInput }

func (in *mappingInput) value(f *field) any {
	switch f {
	case pmID:
		if in.id == nil {
			return nil
		}
		return int64(*in.id)
	case pmSource:
		return strAny(in.source)
	case pmCanon:
		return strAny(in.canon)
	case pmEnabled:
		return in.enabled
	}
	return nil
}

func (st *mappingEditState) ref(f *field) fieldRef {
	return fieldRef{name: "Input." + f.name, f: f, value: st.in.value(f), group: pmFields}
}

func (st *mappingEditState) bindInput(x *Ctx) {
	in := &st.in
	props := []propBinding{
		{f: pmID, get: func() any { return in.value(pmID) }, set: func(v boundValue) {
			if v.isNil {
				in.id = nil
			} else {
				i := int(v.i)
				in.id = &i
			}
		}},
		{f: pmSource, get: func() any { return in.value(pmSource) }, set: setStr(&in.source)},
		{f: pmCanon, get: func() any { return in.value(pmCanon) }, set: setStr(&in.canon)},
		{f: pmEnabled, get: func() any { return in.enabled }, set: func(v boundValue) { in.enabled = v.b }},
	}
	b := x.newBinder()
	prefix := b.modelName("Input")
	for _, p := range props {
		if v := b.bindSimple(join(prefix, p.f.name), p.f); v.set {
			p.set(v)
		}
	}
	b.validateModel(prefix, props)
}

func init() {
	registerPage(&pageDef{
		route: "/Settings/EditPathMapping", segs: []string{"Settings", "EditPathMapping"}, idParam: true,
		newState: func(x *Ctx) any {
			st := &mappingEditState{in: mappingInput{source: sp(""), canon: sp(""), enabled: true}}
			if x.R.Method != "GET" && x.R.Method != "HEAD" {
				st.bindInput(x)
			}
			return st
		},
		handlers: []handlerDef{
			{method: "GET", fn: mappingEditGet},
			{method: "POST", fn: mappingEditPost},
		},
	})
	pageRenderers["/Settings/EditPathMapping"] = renderMappingEdit
}

func mappingEditGet(x *Ctx, sti any) error {
	st := sti.(*mappingEditState)
	if id := x.newBinder().bindParamNullInt("id"); id != nil {
		m, err := x.S.Store.PathMappingByID(x.Ctx, *id)
		if err != nil {
			return err
		}
		if m == nil {
			return x.notFound()
		}
		mid := m.ID
		st.in = mappingInput{id: &mid, source: sp(m.SourcePrefix), canon: sp(m.CanonicalPrefix), enabled: m.Enabled}
	}
	return x.renderPage(pageByRoute("/Settings/EditPathMapping"), st)
}

func mappingEditPost(x *Ctx, sti any) error {
	st := sti.(*mappingEditState)
	in := &st.in
	if !x.ms.IsValid() {
		return x.renderPage(pageByRoute("/Settings/EditPathMapping"), st)
	}
	var m *domain.PathMappingRule
	var orig domain.PathMappingRule
	if in.id != nil {
		existing, err := x.S.Store.PathMappingByID(x.Ctx, *in.id)
		if err != nil {
			return err
		}
		if existing == nil {
			return x.notFound()
		}
		m = existing
		orig = *existing
	} else {
		m = &domain.PathMappingRule{CreatedAt: dotnet.TruncateTicks(dotnet.UtcNow())}
	}
	m.SourcePrefix = strOrEmpty(in.source)
	m.CanonicalPrefix = strOrEmpty(in.canon)
	m.Enabled = in.enabled
	w := x.S.Store.Begin()
	if in.id != nil {
		w.UpdatePathMapping(&orig, m)
	} else {
		w.InsertPathMapping(m)
	}
	if err := w.Save(x.Ctx); err != nil {
		return err
	}
	x.addToast("success", "Saved path mapping \""+m.SourcePrefix+"\".", nil)
	return x.redirect(x.pageURL("/Settings/Index", ""))
}

// Pages/Settings/EditPathMapping.cshtml
func renderMappingEdit(x *Ctx, w *hw, sti any, v *view) {
	st := sti.(*mappingEditState)
	title := "Edit path mapping"
	if st.in.id == nil {
		title = "Add path mapping"
	}
	v.title = title
	v.formPage = true
	w.raw("\n<div class=\"qf-card\" style=\"max-width: 560px;\">\n    <div class=\"qf-card-header\">\n        <h2>" + title + "</h2>\n    </div>\n    <div class=\"qf-card-body\">\n        ")
	props := make([]string, 0, len(pmFields)+1)
	for _, f := range pmFields {
		props = append(props, "Input."+f.name)
	}
	props = append(props, "Input")
	w.validationSummary([]attr{sa("class", "text-danger mb-3")}, false, props)
	w.raw("\n\n        ")
	w.form([]attr{sa("method", "post")}, "", func() {
		w.raw("\n            ")
		w.input(st.ref(pmID), []attr{sa("type", "hidden")})
		w.raw("\n\n            <div class=\"row g-3\">\n                <div class=\"col-12\">\n                    ")
		w.label(st.ref(pmSource), []attr{sa("class", "form-label")}, "")
		w.raw("\n                    ")
		w.input(st.ref(pmSource), []attr{sa("class", "form-control qf-muted-mono"), sa("placeholder", "/downloads")})
		w.raw("\n                </div>\n                <div class=\"col-12\">\n                    ")
		w.label(st.ref(pmCanon), []attr{sa("class", "form-label")}, "")
		w.raw("\n                    ")
		w.input(st.ref(pmCanon), []attr{sa("class", "form-control qf-muted-mono"), sa("placeholder", "/media/downloads")})
		w.raw("\n                    <div class=\"form-text\">Any path starting with the source prefix is rewritten onto this prefix before comparison, so a qBittorrent mount and a Plex/Jellyfin mount for the same underlying files match.</div>\n" +
			"                </div>\n                <div class=\"col-12\">\n                    <div class=\"form-check\">\n                        ")
		w.input(st.ref(pmEnabled), []attr{sa("class", "form-check-input")})
		w.raw("\n                        ")
		w.label(st.ref(pmEnabled), []attr{sa("class", "form-check-label")}, "")
		w.raw("\n                    </div>\n                </div>\n            </div>\n\n" +
			"            <div class=\"mt-4 d-flex gap-2\">\n" +
			"                <button type=\"submit\" class=\"btn btn-primary qf-ico-btn\"><i class=\"ti ti-device-floppy\" aria-hidden=\"true\"></i>Save</button>\n" +
			"                <a class=\"btn btn-outline-secondary\" href=\"" + HtmlEncode(x.pageURL("/Settings/Index", "")) + "\">Cancel</a>\n" +
			"            </div>\n        ")
	})
	w.raw("\n    </div>\n</div>\n")
}
