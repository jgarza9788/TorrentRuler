package web

import (
	"sort"
	"strings"

	"github.com/jgarza9788/torrentruler/internal/configport"
	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/logx"
	"github.com/jgarza9788/torrentruler/internal/sources"
)

// ---- Settings/Index ----

var (
	setLevel  = &field{name: "ParallelismLevel", display: "Parallelism level", typ: ftEnum, enumNames: domain.ParallelismLevelNames}
	setDry    = &field{name: "GlobalDryRun", display: "Global dry-run (preview only, apply no actions anywhere)", typ: ftBool}
	setKill   = &field{name: "GlobalKillSwitch", display: "Global kill switch (stop all rules from running)", typ: ftBool}
	setTheme  = &field{name: "Theme", typ: ftString}
	setLog    = &field{name: "LogLevel", display: "Log level", typ: ftString}
	setTZ     = &field{name: "TimeZoneId", display: "Timezone", typ: ftString}
	setFields = []*field{setLevel, setDry, setKill, setTheme, setLog, setTZ}
)

// settingsInput is IndexModel.SettingsInput; strings are nil when binding set them to null.
type settingsInput struct {
	level           domain.ParallelismLevel
	dryRun, kill    bool
	theme, logLevel *string
	timeZoneID      *string
}

type settingsState struct {
	in             settingsInput
	mappings       []*domain.PathMappingRule
	importError    *string
	preview        *configport.ImportPreview
	previewContent string
	previewFormat  configport.Format
	previewKind    string
	diagnostics    string
}

func (in *settingsInput) value(f *field) any {
	switch f {
	case setLevel:
		return int64(in.level)
	case setDry:
		return in.dryRun
	case setKill:
		return in.kill
	case setTheme:
		return strAny(in.theme)
	case setLog:
		return strAny(in.logLevel)
	case setTZ:
		return strAny(in.timeZoneID)
	}
	return nil
}

func (st *settingsState) ref(f *field) fieldRef {
	return fieldRef{name: "Input." + f.name, f: f, value: st.in.value(f), group: setFields}
}

func (st *settingsState) bindInput(x *Ctx) {
	in := &st.in
	props := []propBinding{
		{f: setLevel, get: func() any { return in.value(setLevel) }, set: func(v boundValue) { in.level = domain.ParallelismLevel(v.i) }},
		{f: setDry, get: func() any { return in.dryRun }, set: func(v boundValue) { in.dryRun = v.b }},
		{f: setKill, get: func() any { return in.kill }, set: func(v boundValue) { in.kill = v.b }},
		{f: setTheme, get: func() any { return in.value(setTheme) }, set: setStr(&in.theme)},
		{f: setLog, get: func() any { return in.value(setLog) }, set: setStr(&in.logLevel)},
		{f: setTZ, get: func() any { return in.value(setTZ) }, set: setStr(&in.timeZoneID)},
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
		route: "/Settings/Index", segs: []string{"Settings", "Index"},
		newState: func(x *Ctx) any {
			st := &settingsState{in: settingsInput{level: domain.ParallelismMedium, theme: sp("system"), logLevel: sp("Information"), timeZoneID: sp("UTC")}, previewKind: "config"}
			if x.R.Method != "GET" && x.R.Method != "HEAD" {
				st.bindInput(x)
			}
			return st
		},
		handlers: []handlerDef{
			{method: "GET", fn: settingsGet},
			{method: "POST", name: "SaveSettings", fn: settingsSave},
			{method: "POST", name: "TogglePathMapping", fn: settingsToggleMapping},
			{method: "POST", name: "DeletePathMapping", fn: settingsDeleteMapping},
			{method: "GET", name: "ExportConfig", fn: settingsExportConfig},
			{method: "GET", name: "ExportRules", fn: settingsExportRules},
			{method: "POST", name: "PreviewImport", fn: settingsPreviewImport},
			{method: "POST", name: "ImportConfig", fn: settingsImport},
		},
	})
	pageRenderers["/Settings/Index"] = renderSettings
}

// parallelismLabel is IndexModel.ParallelismOptions' label.
func parallelismLabel(l domain.ParallelismLevel) string {
	name := l.String()
	if l == domain.ParallelismVeryHigh {
		name = "Very high"
	}
	return name + " (" + itoa(sources.WorkerCount(l)) + " requests per host)"
}

func onOff(b bool) string {
	if b {
		return "ON"
	}
	return "off"
}

// load is IndexModel.LoadAsync.
func (st *settingsState) load(x *Ctx) error {
	s, err := x.S.Store.Settings(x.Ctx)
	if err != nil {
		return err
	}
	st.in = settingsInput{level: s.ParallelismLevel, dryRun: s.GlobalDryRun, kill: s.GlobalKillSwitch,
		theme: sp(s.Theme), logLevel: sp(s.LogLevel), timeZoneID: sp(s.TimeZoneID)}
	if st.mappings, err = x.S.Store.PathMappingsByID(x.Ctx); err != nil {
		return err
	}
	counts := make([]int, 5)
	for i, f := range []func() (int, error){
		func() (int, error) { return x.S.Store.CountInstances(x.Ctx, false) },
		func() (int, error) { return x.S.Store.CountInstances(x.Ctx, true) },
		func() (int, error) { return x.S.Store.CountRules(x.Ctx, false) },
		func() (int, error) { return x.S.Store.CountRules(x.Ctx, true) },
		func() (int, error) { return x.S.Store.CountStoragePaths(x.Ctx) },
	} {
		if counts[i], err = f(); err != nil {
			return err
		}
	}
	bi := getBuildInfo()
	built := "unknown"
	if bi.buildTimeUTC != nil {
		built = bi.buildTimeUTC.Format("2006-01-02 15:04:05Z")
	}
	st.diagnostics = strings.Join([]string{
		"torrentruler diagnostics",
		"Branch: " + bi.gitBranch,
		"Commit: " + bi.gitCommit,
		"Built (UTC): " + built,
		"Runtime: " + bi.runtimeVersion,
		"Environment: " + x.S.EnvironmentName,
		"OS: " + osDescription(),
		"Instances: " + itoa(counts[1]) + " of " + itoa(counts[0]) + " enabled",
		"Rules: " + itoa(counts[3]) + " of " + itoa(counts[2]) + " enabled",
		"Storage paths: " + itoa(counts[4]),
		"Path mappings: " + itoa(len(st.mappings)),
		"Parallelism: " + s.ParallelismLevel.String() + ", log level: " + s.LogLevel + ", time zone: " + s.TimeZoneID,
		"Global dry run: " + onOff(s.GlobalDryRun) + ", kill switch: " + onOff(s.GlobalKillSwitch),
	}, "\n")
	return nil
}

func settingsGet(x *Ctx, sti any) error {
	st := sti.(*settingsState)
	if err := st.load(x); err != nil {
		return err
	}
	return x.renderPage(pageByRoute("/Settings/Index"), st)
}

func settingsSave(x *Ctx, sti any) error {
	st := sti.(*settingsState)
	p := pageByRoute("/Settings/Index")
	if !x.ms.IsValid() {
		if err := st.load(x); err != nil {
			return err
		}
		return x.renderPage(p, st)
	}
	s, err := x.S.Store.Settings(x.Ctx)
	if err != nil {
		return err
	}
	orig := s
	in := &st.in
	s.ParallelismLevel = in.level
	s.GlobalDryRun = in.dryRun
	s.GlobalKillSwitch = in.kill
	s.Theme = strOrEmpty(in.theme)
	s.LogLevel = strOrEmpty(in.logLevel)
	s.TimeZoneID = strOrEmpty(in.timeZoneID)
	w := x.S.Store.Begin()
	w.UpdateSettings(&orig, &s)
	if err := w.Save(x.Ctx); err != nil {
		return err
	}
	// Apply the new log level to the running logging config immediately (no restart).
	logx.ApplyMinLevel(logx.MapLevel(&s.LogLevel))
	x.addToast("success", "Settings saved.", nil)
	if err := st.load(x); err != nil {
		return err
	}
	return x.renderPage(p, st)
}

func settingsToggleMapping(x *Ctx, _ any) error {
	id := x.newBinder().bindParamInt("id")
	m, err := x.S.Store.PathMappingByID(x.Ctx, id)
	if err != nil {
		return err
	}
	if m != nil {
		orig := *m
		m.Enabled = !m.Enabled
		w := x.S.Store.Begin()
		w.UpdatePathMapping(&orig, m)
		if err := w.Save(x.Ctx); err != nil {
			return err
		}
	}
	return x.redirectToSelf()
}

func settingsDeleteMapping(x *Ctx, _ any) error {
	id := x.newBinder().bindParamInt("id")
	m, err := x.S.Store.PathMappingByID(x.Ctx, id)
	if err != nil {
		return err
	}
	if m != nil {
		w := x.S.Store.Begin()
		w.DeletePathMapping(m)
		if err := w.Save(x.Ctx); err != nil {
			return err
		}
		x.addToast("success", "Deleted path mapping \""+m.SourcePrefix+"\".", nil)
	}
	return x.redirectToSelf()
}

// bindParamFormat binds a ConfigFormat handler parameter (Json when unbound).
func (b *binder) bindParamFormat(name string) configport.Format {
	f := &field{name: name, display: name, typ: ftEnum, enumNames: []string{"Json", "Yaml"}}
	key := b.modelName(name)
	v := b.bindSimple(key, f)
	if !v.set {
		if _, ok := b.vp.values(key); !ok {
			b.ms.AddError(key, "The "+name+" field is required.")
		}
		return configport.JSON
	}
	if v.i == 1 {
		return configport.YAML
	}
	return configport.JSON
}

// fileDownload is File(bytes, "application/octet-stream", name): a FileContentResult without
// range processing.
func (x *Ctx) fileDownload(content, name string) error {
	h := x.W.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", "attachment; filename="+name+"; filename*=UTF-8''"+name)
	x.body.WriteString(content)
	return nil
}

func formatExt(f configport.Format) string {
	if f == configport.JSON {
		return "json"
	}
	return "yaml"
}

func settingsExportConfig(x *Ctx, _ any) error {
	f := x.newBinder().bindParamFormat("format")
	content, err := x.S.Svc.Config.ExportConfig(x.Ctx, f)
	if err != nil {
		return err
	}
	return x.fileDownload(content, "torrentruler-config."+formatExt(f))
}

func settingsExportRules(x *Ctx, _ any) error {
	f := x.newBinder().bindParamFormat("format")
	content, err := x.S.Svc.Config.ExportRules(x.Ctx, f)
	if err != nil {
		return err
	}
	return x.fileDownload(content, "torrentruler-rules."+formatExt(f))
}

// formFile is the IFormFile handler parameter: the first posted file with that name (case
// ignored) that has content or a file name.
func (x *Ctx) formFile(name string) *formFile {
	x.loadForm()
	for i := range x.files {
		f := &x.files[i]
		if (len(f.data) != 0 || f.fileName != "") && dotnet.EqualsIgnoreCase(f.name, name) {
			return f
		}
	}
	return nil
}

// readAllText is new StreamReader(stream).ReadToEnd(): UTF-8 unless a byte order mark says
// otherwise.
func readAllText(b []byte) string {
	enc, n, _ := dotnet.DetectBOM(b)
	return enc.Decode(b[n:])
}

func settingsPreviewImport(x *Ctx, sti any) error {
	st := sti.(*settingsState)
	b := x.newBinder()
	file := x.formFile("importFile")
	format := b.bindParamFormat("importFormat")
	kind := b.bindParamString("importKind")
	if err := st.load(x); err != nil {
		return err
	}
	p := pageByRoute("/Settings/Index")
	if file == nil || len(file.data) == 0 {
		st.importError = sp("Choose a file to import.")
		return x.renderPage(p, st)
	}
	st.previewContent = readAllText(file.data)
	st.previewFormat = format
	st.previewKind = "config"
	if kind != nil && *kind == "rules" {
		st.previewKind = "rules"
	}
	pv, err := x.S.Svc.Config.PreviewImport(x.Ctx, st.previewContent, st.previewFormat, st.previewKind)
	if err != nil {
		return err
	}
	st.preview = pv
	return x.renderPage(p, st)
}

func settingsImport(x *Ctx, _ any) error {
	b := x.newBinder()
	file := x.formFile("importFile")
	content := b.bindParamString("importContent")
	format := b.bindParamFormat("importFormat")
	kind := b.bindParamString("importKind")
	if isNullOrEmpty(content) && file != nil && len(file.data) > 0 {
		s := readAllText(file.data)
		content = &s
	}
	if isNullOrEmpty(content) {
		x.addToast("error", "Choose a file to import.", nil)
		return x.redirectToSelf()
	}
	if kind != nil && *kind == "rules" {
		if err := x.S.Svc.Config.ImportRules(x.Ctx, *content, format); err != nil {
			x.addToast("error", "Import failed: "+err.Error(), nil)
		} else {
			x.addToast("success", "Rules imported.", nil)
		}
	} else {
		if err := x.S.Svc.Config.ImportConfig(x.Ctx, *content, format); err != nil {
			x.addToast("error", "Import failed: "+err.Error(), nil)
		} else {
			x.addToast("success", "Config imported. Re-enter credentials for any new instances.", nil)
		}
	}
	return x.redirectToSelf()
}

// Pages/Settings/Index.cshtml
func renderSettings(x *Ctx, w *hw, sti any, v *view) {
	st := sti.(*settingsState)
	in := &st.in
	v.title = "Settings"
	trueFalse := func(b bool) string {
		if b {
			return "true"
		}
		return "false"
	}
	onOffUpper := func(b bool) string {
		if b {
			return "ON"
		}
		return "OFF"
	}
	w.raw("\n<div class=\"row g-4\">\n    <div class=\"col-lg-7\">\n        <div class=\"qf-card mb-4\">\n            <div class=\"qf-card-header\">\n                <h2>General</h2>\n            </div>\n            <div class=\"qf-card-body\">\n                ")
	w.postForm("", ` id="settingsForm"`, x.pageURL("/Settings/Index", "SaveSettings"), func() {
		w.raw("\n                    <div class=\"row g-3\">\n                        <div class=\"col-md-6\">\n                            ")
		w.label(st.ref(setLevel), []attr{sa("class", "form-label")}, "")
		w.raw("\n                            ")
		w.selectFor(st.ref(setLevel), []attr{sa("class", "form-select")}, func(selected func(string) bool) {
			w.raw("\n")
			for i := range domain.ParallelismLevelNames {
				l := domain.ParallelismLevel(i)
				val := l.String()
				w.raw("                                    ")
				attrs := []attr{da("value", val)}
				// selected="@(Model.Input.ParallelismLevel == level)": true renders the attribute
				// (and the option tag helper leaves it alone); false drops it, and then the tag
				// helper selects the option from the current values.
				if in.level == l || selected(val) {
					attrs = append(attrs, sa("selected", "selected"))
				}
				w.writeStart("option", attrs, false)
				w.enc(parallelismLabel(l))
				w.raw("</option>\n")
			}
			w.raw("                            ")
		})
		w.raw("\n                        </div>\n                        <div class=\"col-md-6\">\n                            ")
		w.label(st.ref(setTZ), []attr{sa("class", "form-label")}, "")
		w.raw("\n                            ")
		w.input(st.ref(setTZ), []attr{sa("class", "form-control"), sa("placeholder", "UTC")})
		w.raw("\n                            <div class=\"form-text\">Default timezone for new rules, e.g. UTC or America/New_York.</div>\n                        </div>\n                        <div class=\"col-md-6\">\n                            ")
		w.label(st.ref(setTheme), []attr{sa("class", "form-label")}, "")
		w.raw("\n                            ")
		w.selectFor(st.ref(setTheme), []attr{sa("class", "form-select")}, func(selected func(string) bool) {
			w.raw("\n")
			for _, o := range [][2]string{{"system", "Match system"}, {"light", "Light"}, {"dark", "Dark"}} {
				w.raw("                                <option value=\"" + o[0] + "\"")
				if selected(o[0]) {
					w.raw(` selected="selected"`)
				}
				w.raw(">" + o[1] + "</option>\n")
			}
			w.raw("                            ")
		})
		w.raw("\n                        </div>\n                        <div class=\"col-md-6\">\n                            ")
		w.label(st.ref(setLog), []attr{sa("class", "form-label")}, "")
		w.raw("\n                            ")
		w.selectFor(st.ref(setLog), []attr{sa("class", "form-select")}, func(selected func(string) bool) {
			w.raw("\n")
			for _, o := range []string{"Trace", "Debug", "Information", "Warning", "Error", "Critical"} {
				w.raw("                                <option")
				if selected(o) {
					w.raw(` selected="selected"`)
				}
				w.raw(">" + o + "</option>\n")
			}
			w.raw("                            ")
		})
		w.raw("\n                            <div class=\"form-text\">Applied immediately to the <code>/log</code> files and the console stream on save &mdash; no restart.</div>\n" +
			"                        </div>\n                    </div>\n\n                    <div class=\"mt-3\">\n" +
			"                        <button type=\"submit\" class=\"btn btn-primary qf-ico-btn\"><i class=\"ti ti-device-floppy\" aria-hidden=\"true\"></i>Save settings</button>\n" +
			"                    </div>\n                ")
	})
	w.raw("\n            </div>\n        </div>\n\n")
	w.raw("        <div class=\"qf-card qf-danger-zone mb-4\" x-data=\"{ dry: " + trueFalse(in.dryRun) + ", kill: " + trueFalse(in.kill) + " }\">\n" +
		"            <div class=\"qf-card-header\">\n" +
		"                <h2 class=\"text-danger\"><i class=\"ti ti-alert-triangle\" aria-hidden=\"true\"></i> Danger zone</h2>\n" +
		"            </div>\n            <div class=\"qf-card-body\">\n                <div class=\"qf-danger-row\">\n" +
		"                    <div class=\"form-check form-switch mb-0\">\n                        ")
	w.input(st.ref(setDry), []attr{sa("form", "settingsForm"), sa("class", "form-check-input"), sa("role", "switch"), sa("x-model", "dry"), sa("aria-describedby", "dryRunExplain")})
	w.raw("\n                        ")
	w.label(st.ref(setDry), []attr{sa("class", "form-check-label fw-medium")}, "Global dry run")
	w.raw("\n                    </div>\n                    <span class=\"qf-badge\" :class=\"dry ? 'qf-badge-warning' : 'qf-badge-secondary'\" x-text=\"dry ? 'ON' : 'OFF'\">" + onOffUpper(in.dryRun) + "</span>\n" +
		"                    <div class=\"form-text w-100\" id=\"dryRunExplain\">Every rule previews its actions instead of applying them. Runs still happen and are recorded.</div>\n" +
		"                </div>\n                <hr />\n                <div class=\"qf-danger-row\">\n                    <div class=\"form-check form-switch mb-0\">\n                        ")
	// The markup's @@change="..." attribute never reaches the output: Razor drops it from this
	// tag-helper element, so it is left out here too.
	w.input(st.ref(setKill), []attr{sa("form", "settingsForm"), sa("class", "form-check-input"), sa("role", "switch"), sa("x-model", "kill"), sa("aria-describedby", "killExplain")})
	w.raw("\n                        ")
	w.label(st.ref(setKill), []attr{sa("class", "form-check-label fw-medium")}, "Kill switch")
	w.raw("\n                    </div>\n                    <span class=\"qf-badge\" :class=\"kill ? 'qf-badge-danger' : 'qf-badge-secondary'\" x-text=\"kill ? 'ON' : 'OFF'\">" + onOffUpper(in.kill) + "</span>\n" +
		"                    <div class=\"form-text w-100\" id=\"killExplain\">Stops all rules from running, on schedule or by Run now.</div>\n" +
		"                </div>\n                <div class=\"small text-secondary mt-3\">Takes effect when you press <strong>Save settings</strong> above.</div>\n" +
		"            </div>\n        </div>\n\n" +
		"        <div class=\"qf-card\">\n            <div class=\"qf-card-header\">\n                <h2>Path mappings</h2>\n" +
		"                <a class=\"btn btn-sm btn-primary qf-ico-btn text-nowrap\" aria-label=\"Add mapping\" href=\"" + HtmlEncode(x.pageURL("/Settings/EditPathMapping", "")) + "\"><i class=\"ti ti-plus\" aria-hidden=\"true\"></i><span class=\"d-none d-sm-inline\">Add mapping</span></a>\n" +
		"            </div>\n            <div class=\"qf-card-body p-0\">\n")
	toggleAction := func(id int) string { return x.pageURL("/Settings/Index", "TogglePathMapping", rv{"id", itoa(id)}) }
	deleteAction := func(id int) string { return x.pageURL("/Settings/Index", "DeletePathMapping", rv{"id", itoa(id)}) }
	editURL := func(id int) string { return x.pageURL("/Settings/EditPathMapping", "", rv{"id", itoa(id)}) }
	checked := func(b bool) string {
		if b {
			return "checked"
		}
		return ""
	}
	confirm := func(m *domain.PathMappingRule) string {
		return ` data-confirm="Delete path mapping &quot;` + HtmlEncode(m.SourcePrefix) + `&quot; → &quot;` + HtmlEncode(m.CanonicalPrefix) + `&quot;?" data-confirm-ok="Delete"`
	}
	if len(st.mappings) == 0 {
		w.raw("                    ")
		w.emptyState("route", "No path mappings", "Only needed when qBittorrent and your media server mount the same files at different paths (e.g. /downloads vs /media).", sp("Add a mapping"), sp(x.pageURL("/Settings/EditPathMapping", "")))
		w.raw("\n")
	} else {
		w.raw("                    <div class=\"d-none d-md-block qf-table-wrap\">\n                        <table class=\"table table-sm align-middle mb-0\">\n" +
			"                            <thead>\n                            <tr><th>Status</th><th>Source prefix</th><th></th><th>Canonical prefix</th><th class=\"text-end\">Actions</th></tr>\n" +
			"                            </thead>\n                            <tbody>\n")
		for _, m := range st.mappings {
			src, canon := HtmlEncode(m.SourcePrefix), HtmlEncode(m.CanonicalPrefix)
			w.raw("                                <tr>\n                                    <td>\n                                        ")
			w.postForm("", "", toggleAction(m.ID), func() {
				w.raw("\n                                            <div class=\"form-check form-switch qf-toggle-switch\">\n" +
					"                                                <input type=\"checkbox\" class=\"form-check-input\" role=\"switch\"\n" +
					"                                                       " + checked(m.Enabled) + " onchange=\"this.form.submit()\"\n" +
					"                                                       aria-label=\"Toggle " + src + "\" />\n" +
					"                                            </div>\n                                        ")
			})
			w.raw("\n                                    </td>\n" +
				"                                    <td class=\"qf-muted-mono text-truncate\" style=\"max-width: 200px;\" title=\"" + src + "\">" + src + "</td>\n" +
				"                                    <td class=\"text-secondary\">&rarr;</td>\n" +
				"                                    <td class=\"qf-muted-mono text-truncate\" style=\"max-width: 200px;\" title=\"" + canon + "\">" + canon + "</td>\n" +
				"                                    <td class=\"text-end\">\n" +
				"                                        <a class=\"btn btn-sm btn-outline-secondary qf-ico-btn\" href=\"" + HtmlEncode(editURL(m.ID)) + "\"><i class=\"ti ti-pencil\" aria-hidden=\"true\"></i>Edit</a>\n" +
				"                                        ")
			w.postForm("", ` class="d-inline"`+confirm(m), deleteAction(m.ID), func() {
				w.raw("\n                                            <button type=\"submit\" class=\"btn btn-sm btn-outline-danger qf-ico-btn\"><i class=\"ti ti-trash\" aria-hidden=\"true\"></i>Delete</button>\n                                        ")
			})
			w.raw("\n                                    </td>\n                                </tr>\n")
		}
		w.raw("                            </tbody>\n                        </table>\n                    </div>\n                    <div class=\"d-md-none qf-row-card-list\">\n")
		for _, m := range st.mappings {
			src, canon := HtmlEncode(m.SourcePrefix), HtmlEncode(m.CanonicalPrefix)
			w.raw("                        <div class=\"qf-row-card\">\n                            <div class=\"qf-row-card-top\" style=\"padding-right: 0;\">\n                                ")
			w.postForm("", "", toggleAction(m.ID), func() {
				w.raw("\n                                    <div class=\"form-check form-switch qf-toggle-switch\">\n" +
					"                                        <input type=\"checkbox\" class=\"form-check-input\" role=\"switch\"\n" +
					"                                               " + checked(m.Enabled) + " onchange=\"this.form.submit()\"\n" +
					"                                               aria-label=\"Toggle " + src + "\" />\n" +
					"                                    </div>\n                                ")
			})
			w.raw("\n                                <span class=\"qf-row-card-title flex-grow-1 qf-muted-mono\" title=\"" + src + "\">" + src + "</span>\n" +
				"                            </div>\n                            <dl class=\"qf-row-card-meta\">\n" +
				"                                <dt>Canonical</dt><dd class=\"qf-muted-mono\" title=\"" + canon + "\">" + canon + "</dd>\n" +
				"                            </dl>\n                            <div class=\"d-flex gap-2 mt-2\">\n" +
				"                                <a class=\"btn btn-sm btn-outline-secondary qf-ico-btn flex-grow-1\" href=\"" + HtmlEncode(editURL(m.ID)) + "\"><i class=\"ti ti-pencil\" aria-hidden=\"true\"></i>Edit</a>\n" +
				"                                ")
			w.postForm("", ` class="flex-grow-1"`+confirm(m), deleteAction(m.ID), func() {
				w.raw("\n                                    <button type=\"submit\" class=\"btn btn-sm btn-outline-danger qf-ico-btn w-100\"><i class=\"ti ti-trash\" aria-hidden=\"true\"></i>Delete</button>\n                                ")
			})
			w.raw("\n                            </div>\n                        </div>\n")
		}
		w.raw("                    </div>\n")
	}
	w.raw("            </div>\n        </div>\n    </div>\n\n" +
		"    <div class=\"col-lg-5\">\n        <div class=\"qf-card\">\n            <div class=\"qf-card-header\">\n                <h2>Config import / export</h2>\n" +
		"            </div>\n            <div class=\"qf-card-body\">\n")
	if st.importError != nil {
		w.raw("                    <div class=\"alert alert-danger py-2\">" + HtmlEncode(*st.importError) + "</div>\n")
	}
	export := func(handler, format, label string) {
		w.raw("                    <a class=\"btn btn-sm btn-outline-secondary qf-ico-btn\" href=\"" + HtmlEncode(x.pageURL("/Settings/Index", handler, rv{"format", format})) + "\"><i class=\"ti ti-download\" aria-hidden=\"true\"></i>" + label + "</a>\n")
	}
	w.raw("\n                <h3 class=\"h6\">Export</h3>\n                <p class=\"text-secondary small\">Instance credentials are never included in an export.</p>\n                <div class=\"d-flex flex-wrap gap-2 mb-4\">\n")
	export("ExportConfig", "Json", "Config (JSON)")
	export("ExportConfig", "Yaml", "Config (YAML)")
	export("ExportRules", "Json", "Rules (JSON)")
	export("ExportRules", "Yaml", "Rules (YAML)")
	w.raw("                </div>\n\n                <hr>\n\n                <h3 class=\"h6\">Import</h3>\n")
	if pv := st.preview; pv != nil {
		w.raw("                    <div id=\"importPreview\">\n")
		if pv.Error != nil {
			w.raw("                            <div class=\"alert alert-danger py-2 qf-cell-wrap\">" + HtmlEncode(*pv.Error) + "</div>\n" +
				"                            <a class=\"btn btn-sm btn-outline-secondary\" href=\"" + HtmlEncode(x.pageURL("/Settings/Index", "")) + "\">Choose another file</a>\n")
		} else {
			adds, updates, unchanged := 0, 0, 0
			for _, c := range pv.Changes {
				switch c.Kind {
				case configport.ChangeAdd:
					adds++
				case configport.ChangeUpdate:
					updates++
				case configport.ChangeUnchanged:
					unchanged++
				}
			}
			what := "config"
			if st.previewKind == "rules" {
				what = "rules"
			}
			w.raw("                            <p class=\"small mb-2\">\n" +
				"                                This " + what + " file would add <strong>" + itoa(adds) + "</strong> and update <strong>" + itoa(updates) + "</strong> item(s);\n" +
				"                                " + itoa(unchanged) + " unchanged. Nothing has been changed yet.\n" +
				"                            </p>\n" +
				"                            <div class=\"qf-table-wrap qf-import-diff mb-2\">\n" +
				"                                <table class=\"table table-sm align-middle mb-0\">\n" +
				"                                    <thead><tr><th>Item</th><th>Change</th></tr></thead>\n" +
				"                                    <tbody>\n")
			changes := append([]configport.ImportChange(nil), pv.Changes...)
			sort.SliceStable(changes, func(i, j int) bool {
				ui, uj := changes[i].Kind == configport.ChangeUnchanged, changes[j].Kind == configport.ChangeUnchanged
				if ui != uj {
					return !ui
				}
				return strings.Compare(changes[i].Section, changes[j].Section) < 0
			})
			for _, c := range changes {
				if c.Kind == configport.ChangeUnchanged {
					w.raw("                                        <tr class=\"qf-row-muted\">\n")
				} else {
					w.raw("                                        <tr>\n")
				}
				w.raw("                                            <td><span class=\"text-secondary small\">" + HtmlEncode(c.Section) + "</span> <span class=\"fw-medium\">" + HtmlEncode(c.Name) + "</span></td>\n" +
					"                                            <td>\n")
				// "case X: <span>..</span> break;": the markup keeps the space on either side.
				switch c.Kind {
				case configport.ChangeAdd:
					w.raw(" <span class=\"qf-badge qf-badge-success\">add</span> ")
				case configport.ChangeUpdate:
					w.raw(" <span class=\"qf-badge qf-badge-warning\">update</span> <span class=\"small text-secondary\">" + HtmlEncode(strings.Join(c.ChangedFields, ", ")) + "</span> ")
				default:
					w.raw(" <span class=\"small text-secondary\">unchanged</span> ")
				}
				w.raw("                                            </td>\n                                        </tr>\n")
			}
			w.raw("                                    </tbody>\n                                </table>\n                            </div>\n                            ")
			w.postForm("", ` class="d-flex gap-2"`, x.pageURL("/Settings/Index", "ImportConfig"), func() {
				w.raw("\n                                <textarea name=\"importContent\" hidden>" + HtmlEncode(st.previewContent) + "</textarea>\n" +
					"                                <input type=\"hidden\" name=\"importFormat\" value=\"" + HtmlEncode(st.previewFormat.String()) + "\" />\n" +
					"                                <input type=\"hidden\" name=\"importKind\" value=\"" + HtmlEncode(st.previewKind) + "\" />\n" +
					"                                <button type=\"submit\" class=\"btn btn-sm btn-primary qf-ico-btn\"")
				if !pv.HasChanges() {
					w.raw(` disabled="disabled"`)
				}
				w.raw("><i class=\"ti ti-check\" aria-hidden=\"true\"></i>Apply import</button>\n" +
					"                                <a class=\"btn btn-sm btn-outline-secondary\" href=\"" + HtmlEncode(x.pageURL("/Settings/Index", "")) + "\">Cancel</a>\n                            ")
			})
			w.raw("\n")
		}
		w.raw("                    </div>\n")
	} else {
		w.raw("                    ")
		w.postForm("", ` enctype="multipart/form-data"`, x.pageURL("/Settings/Index", "PreviewImport"), func() {
			w.raw("\n                        <div class=\"mb-2\">\n" +
				"                            <label class=\"form-label small mb-1\" for=\"importKind\">What's in the file</label>\n" +
				"                            <select name=\"importKind\" id=\"importKind\" class=\"form-select form-select-sm\">\n" +
				"                                <option value=\"config\">Config (instances, storage paths, settings)</option>\n" +
				"                                <option value=\"rules\">Rules</option>\n" +
				"                            </select>\n                        </div>\n                        <div class=\"mb-2\">\n" +
				"                            <label class=\"form-label small mb-1\" for=\"importFormat\">Format</label>\n" +
				"                            <select name=\"importFormat\" id=\"importFormat\" class=\"form-select form-select-sm\">\n" +
				"                                <option value=\"Json\">JSON</option>\n" +
				"                                <option value=\"Yaml\">YAML</option>\n" +
				"                            </select>\n                        </div>\n                        <div class=\"mb-2\">\n" +
				"                            <label class=\"form-label small mb-1\" for=\"importFile\">File</label>\n" +
				"                            <input type=\"file\" name=\"importFile\" id=\"importFile\" class=\"form-control form-control-sm\" accept=\".json,.yaml,.yml\" />\n" +
				"                        </div>\n" +
				"                        <button type=\"submit\" class=\"btn btn-sm btn-outline-primary qf-ico-btn\"><i class=\"ti ti-eye\" aria-hidden=\"true\"></i>Preview import</button>\n" +
				"                        <div class=\"form-text\">You'll see what would be added or changed before anything is applied.</div>\n                    ")
		})
		w.raw("\n")
	}
	bi := getBuildInfo()
	w.raw("            </div>\n        </div>\n    </div>\n\n" +
		"    <div class=\"col-lg-5\">\n        <div class=\"qf-card\">\n            <div class=\"qf-card-header\">\n                <h2>Info</h2>\n" +
		"                <button type=\"button\" class=\"btn btn-sm btn-outline-secondary qf-ico-btn\" id=\"copyDiagnostics\"\n" +
		"                        data-copy-text=\"" + HtmlEncode(st.diagnostics) + "\"><i class=\"ti ti-clipboard\" aria-hidden=\"true\"></i>Copy diagnostics</button>\n" +
		"            </div>\n            <div class=\"qf-card-body\">\n                <dl class=\"row mb-0 small\">\n" +
		"                    <dt class=\"col-5 text-secondary fw-normal\">Branch</dt>\n" +
		"                    <dd class=\"col-7 qf-muted-mono text-truncate mb-2\" title=\"" + HtmlEncode(bi.gitBranch) + "\">" + HtmlEncode(bi.gitBranch) + "</dd>\n\n" +
		"                    <dt class=\"col-5 text-secondary fw-normal\">Commit</dt>\n" +
		"                    <dd class=\"col-7 qf-muted-mono mb-2\">" + HtmlEncode(bi.gitCommit) + "</dd>\n\n" +
		"                    <dt class=\"col-5 text-secondary fw-normal\">Built</dt>\n" +
		"                    <dd class=\"col-7 mb-2\">\n")
	if bi.buildTimeUTC != nil {
		w.raw("                            ")
		w.relativeTime(*bi.buildTimeUTC)
		w.raw("\n")
	} else {
		w.raw("                            <span>unknown</span>\n")
	}
	w.raw("                    </dd>\n\n" +
		"                    <dt class=\"col-5 text-secondary fw-normal\">Runtime</dt>\n" +
		"                    <dd class=\"col-7 mb-2\">" + HtmlEncode(bi.runtimeVersion) + "</dd>\n\n" +
		"                    <dt class=\"col-5 text-secondary fw-normal\">Environment</dt>\n" +
		"                    <dd class=\"col-7 mb-0\">" + HtmlEncode(x.S.EnvironmentName) + "</dd>\n" +
		"                </dl>\n            </div>\n        </div>\n    </div>\n\n</div>\n\n")
	v.scripts = "\n    <script>\n        // Diagnostics include the browser, which only the browser knows.\n        (function () {\n" +
		"            var b = document.getElementById('copyDiagnostics');\n" +
		"            if (b) b.setAttribute('data-copy-text', b.getAttribute('data-copy-text') + '\\nBrowser: ' + navigator.userAgent);\n" +
		"        })();\n    </script>\n"
}
