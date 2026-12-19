package web

import (
	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// ---- Instances/EditStoragePath ----

var (
	spID       = &field{name: "Id", typ: ftNullInt}
	spName     = &field{name: "Name", typ: ftString, validators: []validator{{kind: vRequired}, {kind: vRegex, pattern: domain.NamePattern, message: domain.NameValidationMessage}}}
	spPath     = &field{name: "Path", display: "Path", typ: ftString, validators: []validator{{kind: vRequired}}}
	spEnabled  = &field{name: "Enabled", typ: ftBool}
	spInterval = &field{name: "FolderSizeScanIntervalMinutes", display: "Folder size scan interval (minutes)", typ: ftInt, validators: []validator{{kind: vRange, min: 5, max: 10080}}}
	spFields   = []*field{spID, spName, spPath, spEnabled, spInterval}
)

// storagePathInput is EditStoragePathModel.InputModel; strings are nil when binding set null.
type storagePathInput struct {
	id         *int
	name, path *string
	enabled    bool
	interval   int
}

type storageEditState struct{ in storagePathInput }

func (in *storagePathInput) value(f *field) any {
	switch f {
	case spID:
		if in.id == nil {
			return nil
		}
		return int64(*in.id)
	case spName:
		return strAny(in.name)
	case spPath:
		return strAny(in.path)
	case spEnabled:
		return in.enabled
	case spInterval:
		return int64(in.interval)
	}
	return nil
}

func (st *storageEditState) ref(f *field) fieldRef {
	return fieldRef{name: "Input." + f.name, f: f, value: st.in.value(f), group: spFields}
}

func (st *storageEditState) isNew() bool { return st.in.id == nil }

func (st *storageEditState) bindInput(x *Ctx) {
	in := &st.in
	props := []propBinding{
		{f: spID, get: func() any { return in.value(spID) }, set: func(v boundValue) {
			if v.isNil {
				in.id = nil
			} else {
				i := int(v.i)
				in.id = &i
			}
		}},
		{f: spName, get: func() any { return in.value(spName) }, set: setStr(&in.name)},
		{f: spPath, get: func() any { return in.value(spPath) }, set: setStr(&in.path)},
		{f: spEnabled, get: func() any { return in.enabled }, set: func(v boundValue) { in.enabled = v.b }},
		{f: spInterval, get: func() any { return int64(in.interval) }, set: func(v boundValue) { in.interval = int(v.i) }},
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
		route: "/Instances/EditStoragePath", segs: []string{"Instances", "EditStoragePath"}, idParam: true,
		newState: func(x *Ctx) any {
			st := &storageEditState{in: storagePathInput{name: sp(""), path: sp(""), enabled: true, interval: 60}}
			if x.R.Method != "GET" && x.R.Method != "HEAD" {
				st.bindInput(x)
			}
			return st
		},
		handlers: []handlerDef{
			{method: "GET", fn: storageEditGet},
			{method: "POST", fn: storageEditPost},
		},
	})
	pageRenderers["/Instances/EditStoragePath"] = renderStorageEdit
}

func storageEditGet(x *Ctx, sti any) error {
	st := sti.(*storageEditState)
	if id := x.newBinder().bindParamNullInt("id"); id != nil {
		p, err := x.S.Store.StoragePathByID(x.Ctx, *id)
		if err != nil {
			return err
		}
		if p == nil {
			return x.notFound()
		}
		pid := p.ID
		st.in = storagePathInput{id: &pid, name: sp(p.Name), path: sp(p.Path), enabled: p.Enabled, interval: p.FolderSizeScanIntervalMinutes}
	}
	return x.renderPage(pageByRoute("/Instances/EditStoragePath"), st)
}

func storageEditPost(x *Ctx, sti any) error {
	st := sti.(*storageEditState)
	in := &st.in
	pg := pageByRoute("/Instances/EditStoragePath")
	if !x.ms.IsValid() {
		return x.renderPage(pg, st)
	}
	now := dotnet.TruncateTicks(dotnet.UtcNow())
	var p *domain.StoragePathConfig
	var orig domain.StoragePathConfig
	if in.id != nil {
		existing, err := x.S.Store.StoragePathByID(x.Ctx, *in.id)
		if err != nil {
			return err
		}
		if existing == nil {
			return x.notFound()
		}
		p = existing
		orig = *existing
	} else {
		p = &domain.StoragePathConfig{CreatedAt: now}
	}
	p.Name = strOrEmpty(in.name)
	p.Path = strOrEmpty(in.path)
	p.Enabled = in.enabled
	p.FolderSizeScanIntervalMinutes = in.interval
	p.UpdatedAt = now
	w := x.S.Store.Begin()
	if in.id != nil {
		w.UpdateStoragePath(&orig, p)
	} else {
		w.InsertStoragePath(p)
	}
	if err := w.Save(x.Ctx); err != nil {
		if !dotnet.IsA(err, "DbUpdateException") {
			return err
		}
		x.ms.AddError("Input.Name", "A storage path with this name already exists.")
		return x.renderPage(pg, st)
	}
	x.addToast("success", "Saved storage path \""+strOrEmpty(in.name)+"\".", nil)
	return x.redirect(x.pageURL("/Instances/Index", ""))
}

// Pages/Instances/EditStoragePath.cshtml
func renderStorageEdit(x *Ctx, w *hw, sti any, v *view) {
	st := sti.(*storageEditState)
	if st.isNew() {
		v.title = "Add storage path"
	} else {
		v.title = "Edit storage path"
	}
	v.formPage = true
	w.raw("\n<div class=\"qf-card\" style=\"max-width: 560px;\">\n    <div class=\"qf-card-header\">\n        <h2>")
	if st.isNew() {
		w.raw("Add storage path")
	} else {
		w.enc("Edit storage path: " + strOrEmpty(st.in.name))
	}
	w.raw("</h2>\n    </div>\n    <div class=\"qf-card-body\">\n        ")
	props := make([]string, 0, len(spFields)+1)
	for _, f := range spFields {
		props = append(props, "Input."+f.name)
	}
	props = append(props, "Input")
	w.validationSummary([]attr{sa("class", "text-danger mb-3")}, false, props)
	w.raw("\n\n        ")
	w.form([]attr{sa("method", "post")}, "", func() {
		w.raw("\n            ")
		w.input(st.ref(spID), []attr{sa("type", "hidden")})
		w.raw("\n\n            <div class=\"row g-3\">\n                <div class=\"col-md-5\">\n                    ")
		w.label(st.ref(spName), []attr{sa("class", "form-label")}, "")
		w.raw("\n                    ")
		w.input(st.ref(spName), []attr{sa("class", "form-control"), sa("placeholder", "downloads")})
		w.raw("\n                    <div class=\"form-text\">Referenced in rules as <code>storage.{name}\u200b.used_percent</code>, etc.</div>\n" +
			"                </div>\n                <div class=\"col-md-7\">\n                    ")
		w.label(st.ref(spPath), []attr{sa("class", "form-label")}, "")
		w.raw("\n                    ")
		w.input(st.ref(spPath), []attr{sa("class", "form-control qf-muted-mono"), sa("placeholder", "/downloads")})
		w.raw("\n                </div>\n                <div class=\"col-md-6\">\n                    ")
		w.label(st.ref(spInterval), []attr{sa("class", "form-label")}, "")
		w.raw("\n                    ")
		w.input(st.ref(spInterval), []attr{sa("type", "number"), sa("class", "form-control")})
		w.raw("\n                </div>\n                <div class=\"col-md-6 d-flex align-items-end\">\n                    <div class=\"form-check\">\n                        ")
		w.input(st.ref(spEnabled), []attr{sa("class", "form-check-input")})
		w.raw("\n                        ")
		w.label(st.ref(spEnabled), []attr{sa("class", "form-check-label")}, "")
		w.raw("\n                    </div>\n                </div>\n            </div>\n\n" +
			"            <div class=\"mt-4 d-flex gap-2\">\n" +
			"                <button type=\"submit\" class=\"btn btn-primary qf-ico-btn\"><i class=\"ti ti-device-floppy\" aria-hidden=\"true\"></i>Save</button>\n" +
			"                <a class=\"btn btn-outline-secondary\" href=\"" + HtmlEncode(x.pageURL("/Instances/Index", "")) + "\">Cancel</a>\n" +
			"            </div>\n        ")
	})
	w.raw("\n    </div>\n</div>\n")
}
