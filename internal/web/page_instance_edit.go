package web

import (
	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

// ---- SourceTypeGuide ----

// sourceFieldGuide is SourceFieldGuide: the instance form's help text for one source type.
type sourceFieldGuide struct {
	label, baseURLPlaceholder, baseURL, username, password, apiKey, extraConfig, extraConfigPlaceholder string
}

const (
	restHistoryExtraConfig = "Optional overrides for a differently-shaped deployment: historyPath, resultsPath, fieldMap."
	bestEffortExtraConfig  = "This source has no single stable API, so the shipped defaults are a starting point. " +
		"Override historyPath, resultsPath or fieldMap here if yours differs -- no code change needed."
)

// sourceTypeGuide is SourceTypeGuide.ForType, in its insertion order.
var sourceTypeGuide = []struct {
	t domain.SourceType
	g sourceFieldGuide
}{
	{domain.Qbittorrent, sourceFieldGuide{
		label:              "qBittorrent",
		baseURLPlaceholder: "http://192.168.1.10:8080",
		baseURL:            "The qBittorrent WebUI address.",
		username:           "WebUI username. Leave blank if you have bypassed authentication for torrentruler's address.",
		password:           "WebUI password.",
		apiKey:             "Not used by qBittorrent -- it logs in with the username and password above.",
		extraConfig:        "Not used by qBittorrent.",
	}},
	{domain.Plex, sourceFieldGuide{
		label:              "Plex",
		baseURLPlaceholder: "http://192.168.1.10:32400",
		baseURL:            "Your Plex Media Server address.",
		username:           "Not used by Plex.",
		password:           "Not used by Plex.",
		apiKey:             "Your Plex token, sent as the X-Plex-Token header.",
		extraConfig:        "Not used by Plex.",
	}},
	{domain.Jellyfin, sourceFieldGuide{
		label:              "Jellyfin",
		baseURLPlaceholder: "http://192.168.1.10:8096",
		baseURL:            "Your Jellyfin server address.",
		username:           "Not used by Jellyfin.",
		password:           "Not used by Jellyfin.",
		apiKey:             "An API key from Jellyfin's Dashboard -> API Keys, sent as Authorization: MediaBrowser Token.",
		extraConfig:        "Not used by Jellyfin.",
	}},
	{domain.Tautulli, sourceFieldGuide{
		label:                  "Tautulli",
		baseURLPlaceholder:     "http://192.168.1.10:8181",
		baseURL:                "Your Tautulli address.",
		username:               "Not used by Tautulli.",
		password:               "Not used by Tautulli.",
		apiKey:                 "Tautulli's Settings -> Web Interface -> API key, sent as the apikey query parameter.",
		extraConfig:            restHistoryExtraConfig,
		extraConfigPlaceholder: `{"fieldMap": {"title": "full_title"}}`,
	}},
	{domain.Jellystat, sourceFieldGuide{
		label:                  "Jellystat",
		baseURLPlaceholder:     "http://192.168.1.10:3000",
		baseURL:                "Your Jellystat address.",
		username:               "Not used by Jellystat.",
		password:               "Not used by Jellystat.",
		apiKey:                 "Your Jellystat API key, sent as the x-api-token header.",
		extraConfig:            bestEffortExtraConfig,
		extraConfigPlaceholder: `{"historyPath": "/api/getHistory"}`,
	}},
	{domain.Jellyglance, sourceFieldGuide{
		label:                  "Jellyglance",
		baseURLPlaceholder:     "http://192.168.1.10:3000",
		baseURL:                "Your Jellyglance address.",
		username:               "Not used by Jellyglance.",
		password:               "Not used by Jellyglance.",
		apiKey:                 "Your Jellyglance API key, sent as the X-Api-Key header.",
		extraConfig:            bestEffortExtraConfig,
		extraConfigPlaceholder: `{"historyPath": "/api/history"}`,
	}},
}

// guideFor is SourceTypeGuide.For (every defined type has an entry).
func guideFor(t domain.SourceType) *sourceFieldGuide {
	for i := range sourceTypeGuide {
		if sourceTypeGuide[i].t == t {
			return &sourceTypeGuide[i].g
		}
	}
	panic("no guide for source type " + t.String())
}

// sourceGuideJSON is EditModel.SourceGuideJson: the guides keyed by enum name, camelCase.
func sourceGuideJSON() string {
	w := jsonx.NewWriter(false)
	w.StartObject()
	for _, e := range sourceTypeGuide {
		w.Key(e.t.String())
		w.StartObject()
		for _, p := range [][2]string{{"label", e.g.label}, {"baseUrlPlaceholder", e.g.baseURLPlaceholder}, {"baseUrl", e.g.baseURL},
			{"username", e.g.username}, {"password", e.g.password}, {"apiKey", e.g.apiKey}, {"extraConfig", e.g.extraConfig},
			{"extraConfigPlaceholder", e.g.extraConfigPlaceholder}} {
			w.Key(p[0])
			w.Str(p[1])
		}
		w.EndObject()
	}
	w.EndObject()
	return w.String()
}

// ---- Instances/Edit ----

var (
	ieID      = &field{name: "Id", typ: ftNullInt}
	ieName    = &field{name: "Name", typ: ftString, validators: []validator{{kind: vRequired}, {kind: vRegex, pattern: domain.NamePattern, message: domain.NameValidationMessage}}}
	ieType    = &field{name: "SourceType", typ: ftEnum, enumNames: domain.SourceTypeNames, validators: []validator{{kind: vRequired}}}
	ieBaseURL = &field{name: "BaseUrl", display: "Base URL", typ: ftString, validators: []validator{{kind: vRequired}}}
	ieUser    = &field{name: "Username", typ: ftNullString}
	iePass    = &field{name: "Password", typ: ftNullString}
	ieAPIKey  = &field{name: "ApiKey", display: "API key / token", typ: ftNullString}
	ieEnabled = &field{name: "Enabled", typ: ftBool}
	ieTimeout = &field{name: "TimeoutSeconds", display: "Timeout (seconds)", typ: ftInt, validators: []validator{{kind: vRange, min: 1, max: 600}}}
	ieVerify  = &field{name: "VerifySsl", display: "Verify SSL certificate", typ: ftBool}
	ieExtra   = &field{name: "ExtraConfigJson", display: "Extra config (JSON)", typ: ftNullString}
	ieHasPass = &field{name: "HasExistingPassword", typ: ftBool}
	ieHasKey  = &field{name: "HasExistingApiKey", typ: ftBool}
	ieFields  = []*field{ieID, ieName, ieType, ieBaseURL, ieUser, iePass, ieAPIKey, ieEnabled, ieTimeout, ieVerify, ieExtra, ieHasPass, ieHasKey}
)

// instanceInput is EditModel.InputModel; strings are nil when model binding set them to null.
type instanceInput struct {
	id                          *int
	name                        *string
	sourceType                  domain.SourceType
	baseURL                     *string
	username, password, apiKey  *string
	enabled                     bool
	timeoutSeconds              int
	verifySsl                   bool
	extraConfigJSON             *string
	hasExistingPassword, hasKey bool
}

type instanceEditState struct{ in instanceInput }

func newInstanceInput() instanceInput {
	return instanceInput{name: sp(""), sourceType: domain.Qbittorrent, baseURL: sp(""), enabled: true, timeoutSeconds: 30, verifySsl: true}
}

func (in *instanceInput) value(f *field) any {
	switch f {
	case ieID:
		if in.id == nil {
			return nil
		}
		return int64(*in.id)
	case ieName:
		return strAny(in.name)
	case ieType:
		return int64(in.sourceType)
	case ieBaseURL:
		return strAny(in.baseURL)
	case ieUser:
		return strAny(in.username)
	case iePass:
		return strAny(in.password)
	case ieAPIKey:
		return strAny(in.apiKey)
	case ieEnabled:
		return in.enabled
	case ieTimeout:
		return int64(in.timeoutSeconds)
	case ieVerify:
		return in.verifySsl
	case ieExtra:
		return strAny(in.extraConfigJSON)
	case ieHasPass:
		return in.hasExistingPassword
	case ieHasKey:
		return in.hasKey
	}
	return nil
}

func (st *instanceEditState) ref(f *field) fieldRef {
	return fieldRef{name: "Input." + f.name, f: f, value: st.in.value(f), group: ieFields}
}

func (st *instanceEditState) isNew() bool { return st.in.id == nil }

func (st *instanceEditState) bindInput(x *Ctx) {
	in := &st.in
	props := []propBinding{
		{f: ieID, get: func() any { return in.value(ieID) }, set: func(v boundValue) {
			if v.isNil {
				in.id = nil
			} else {
				i := int(v.i)
				in.id = &i
			}
		}},
		{f: ieName, get: func() any { return in.value(ieName) }, set: setStr(&in.name)},
		{f: ieType, get: func() any { return in.value(ieType) }, set: func(v boundValue) { in.sourceType = domain.SourceType(v.i) }},
		{f: ieBaseURL, get: func() any { return in.value(ieBaseURL) }, set: setStr(&in.baseURL)},
		{f: ieUser, get: func() any { return in.value(ieUser) }, set: setStr(&in.username)},
		{f: iePass, get: func() any { return in.value(iePass) }, set: setStr(&in.password)},
		{f: ieAPIKey, get: func() any { return in.value(ieAPIKey) }, set: setStr(&in.apiKey)},
		{f: ieEnabled, get: func() any { return in.enabled }, set: func(v boundValue) { in.enabled = v.b }},
		{f: ieTimeout, get: func() any { return int64(in.timeoutSeconds) }, set: func(v boundValue) { in.timeoutSeconds = int(v.i) }},
		{f: ieVerify, get: func() any { return in.verifySsl }, set: func(v boundValue) { in.verifySsl = v.b }},
		{f: ieExtra, get: func() any { return in.value(ieExtra) }, set: setStr(&in.extraConfigJSON)},
		{f: ieHasPass, get: func() any { return in.hasExistingPassword }, set: func(v boundValue) { in.hasExistingPassword = v.b }},
		{f: ieHasKey, get: func() any { return in.hasKey }, set: func(v boundValue) { in.hasKey = v.b }},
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
		route: "/Instances/Edit", segs: []string{"Instances", "Edit"}, idParam: true,
		newState: func(x *Ctx) any {
			st := &instanceEditState{in: newInstanceInput()}
			if x.R.Method != "GET" && x.R.Method != "HEAD" {
				st.bindInput(x)
			}
			return st
		},
		handlers: []handlerDef{
			{method: "GET", fn: instanceEditGet},
			{method: "POST", fn: instanceEditPost},
			{method: "POST", name: "TestConnection", fn: instanceEditTestConnection},
		},
	})
	pageRenderers["/Instances/Edit"] = renderInstanceEdit
}

func instanceEditGet(x *Ctx, sti any) error {
	st := sti.(*instanceEditState)
	id := x.newBinder().bindParamNullInt("id")
	if id != nil {
		i, err := x.S.Store.InstanceByID(x.Ctx, *id)
		if err != nil {
			return err
		}
		if i == nil {
			return x.notFound()
		}
		iid := i.ID
		st.in = instanceInput{id: &iid, name: sp(i.Name), sourceType: i.SourceType, baseURL: sp(i.BaseURL), username: i.Username,
			enabled: i.Enabled, timeoutSeconds: i.TimeoutSeconds, verifySsl: i.VerifySsl, extraConfigJSON: i.ExtraConfigJSON,
			hasExistingPassword: i.PasswordProtected != nil, hasKey: i.ApiKeyProtected != nil}
	}
	return x.renderPage(pageByRoute("/Instances/Edit"), st)
}

func nullIfWhite(s *string) *string {
	if s == nil || domain.IsNullOrWhiteSpace(*s) {
		return nil
	}
	return s
}

func isNullOrEmpty(s *string) bool { return s == nil || *s == "" }

func instanceEditPost(x *Ctx, sti any) error {
	st := sti.(*instanceEditState)
	in := &st.in
	if in.extraConfigJSON != nil && !domain.IsNullOrWhiteSpace(*in.extraConfigJSON) {
		if _, err := jsonx.ParseElement([]byte(*in.extraConfigJSON)); err != nil {
			x.ms.AddError("Input.ExtraConfigJson", "Must be valid JSON, or left blank.")
		}
	}
	p := pageByRoute("/Instances/Edit")
	if !x.ms.IsValid() {
		return x.renderPage(p, st)
	}
	now := dotnet.TruncateTicks(dotnet.UtcNow())
	var inst *domain.Instance
	var orig domain.Instance
	if in.id != nil {
		existing, err := x.S.Store.InstanceByID(x.Ctx, *in.id)
		if err != nil {
			return err
		}
		if existing == nil {
			return x.notFound()
		}
		inst = existing
		orig = *existing
	} else {
		inst = &domain.Instance{CreatedAt: now}
	}
	inst.Name = strOrEmpty(in.name)
	inst.SourceType = in.sourceType
	inst.BaseURL = strOrEmpty(in.baseURL)
	inst.Username = nullIfWhite(in.username)
	inst.Enabled = in.enabled
	inst.TimeoutSeconds = in.timeoutSeconds
	inst.VerifySsl = in.verifySsl
	inst.ExtraConfigJSON = nullIfWhite(in.extraConfigJSON)
	inst.UpdatedAt = now
	if !isNullOrEmpty(in.password) {
		v, err := x.S.Svc.Protector.Protect(*in.password)
		if err != nil {
			return err
		}
		inst.PasswordProtected = &v
	}
	if !isNullOrEmpty(in.apiKey) {
		v, err := x.S.Svc.Protector.Protect(*in.apiKey)
		if err != nil {
			return err
		}
		inst.ApiKeyProtected = &v
	}
	w := x.S.Store.Begin()
	if in.id != nil {
		w.UpdateInstance(&orig, inst)
	} else {
		w.InsertInstance(inst)
	}
	if err := w.Save(x.Ctx); err != nil {
		if !dotnet.IsA(err, "DbUpdateException") {
			return err
		}
		x.ms.AddError("Input.Name", "An instance with this name already exists.")
		return x.renderPage(p, st)
	}
	x.addToast("success", "Saved instance \""+strOrEmpty(in.name)+"\".", nil)
	return x.redirect(x.pageURL("/Instances/Index", ""))
}

func instanceEditTestConnection(x *Ctx, sti any) error {
	in := &sti.(*instanceEditState).in
	password, apiKey := in.password, in.apiKey
	if in.id != nil && (isNullOrEmpty(password) || isNullOrEmpty(apiKey)) {
		stored, err := x.S.Store.InstanceByID(x.Ctx, *in.id)
		if err != nil {
			return err
		}
		if stored != nil {
			err := func() error {
				if isNullOrEmpty(password) && stored.PasswordProtected != nil {
					v, err := x.S.Svc.Protector.Unprotect(*stored.PasswordProtected)
					if err != nil {
						return err
					}
					password = &v
				}
				if isNullOrEmpty(apiKey) && stored.ApiKeyProtected != nil {
					v, err := x.S.Svc.Protector.Unprotect(*stored.ApiKeyProtected)
					if err != nil {
						return err
					}
					apiKey = &v
				}
				return nil
			}()
			if err != nil {
				if !dotnet.IsA(err, "CryptographicException") {
					return err
				}
				m := "Stored credentials could not be decrypted (the data-protection key ring may be missing). " +
					"Re-enter the password / API key and test again."
				return x.partial(func(w *hw) { w.connectionTestResult(domain.ConnectionTestResult{Message: &m}) })
			}
		}
	}
	conn := &domain.SourceConnectionInfo{SourceType: in.sourceType, BaseURL: strOrEmpty(in.baseURL),
		APIKey: nullIfWhite(apiKey), Username: nullIfWhite(in.username), TimeoutSeconds: in.timeoutSeconds,
		VerifySSL: in.verifySsl, ExtraConfigJSON: nullIfWhite(in.extraConfigJSON), InstanceName: "(unsaved)"}
	if in.id != nil {
		conn.InstanceID = *in.id
	}
	if in.name != nil && !domain.IsNullOrWhiteSpace(*in.name) {
		conn.InstanceName = *in.name
	}
	if !isNullOrEmpty(password) {
		conn.Password = password
	}
	a, err := x.S.Svc.Adapters.Resolve(in.sourceType)
	if err != nil {
		return err
	}
	r := a.TestConnection(x.Ctx, conn)
	return x.partial(func(w *hw) { w.connectionTestResult(r) })
}

// Pages/Instances/Edit.cshtml
func renderInstanceEdit(x *Ctx, w *hw, sti any, v *view) {
	st := sti.(*instanceEditState)
	in := &st.in
	if st.isNew() {
		v.title = "Add instance"
	} else {
		v.title = "Edit instance"
	}
	v.formPage = true
	g := guideFor(in.sourceType)
	w.raw("\n<div id=\"qf-instance-guide-data\" data-source-guide=\"")
	w.enc(sourceGuideJSON())
	w.raw("\" hidden></div>\n" +
		"<script>\n" +
		"    (function () {\n" +
		"        window.qfSourceGuide = JSON.parse(document.getElementById('qf-instance-guide-data').dataset.sourceGuide);\n" +
		"    })();\n" +
		"</script>\n" +
		"\n" +
		"<div class=\"qf-card\" style=\"max-width: 640px; margin: 0 auto;\">\n" +
		"    <div class=\"qf-card-header\">\n" +
		"        <h2>")
	if st.isNew() {
		w.raw("Add instance")
	} else {
		w.enc("Edit instance: " + strOrEmpty(in.name))
	}
	w.raw("</h2>\n" +
		"    </div>\n" +
		"    <div class=\"qf-card-body\">\n" +
		"        ")
	props := make([]string, 0, len(ieFields)+1)
	for _, f := range ieFields {
		props = append(props, "Input."+f.name)
	}
	props = append(props, "Input")
	w.validationSummary([]attr{sa("class", "text-danger mb-3")}, false, props)
	w.raw("\n\n        ")
	xdata := "{ sourceType: '" + HtmlEncode(in.sourceType.String()) + "', get guide() { return window.qfSourceGuide[this.sourceType]; } }"
	w.form([]attr{sa("method", "post"), sa("x-data", xdata)}, "", func() {
		w.raw("\n            ")
		w.input(st.ref(ieID), []attr{sa("type", "hidden")})
		w.raw("\n\n            <div class=\"row g-3\">\n                <div class=\"col-md-6\">\n                    ")
		w.label(st.ref(ieName), []attr{sa("class", "form-label")}, "")
		w.raw("\n                    ")
		w.input(st.ref(ieName), []attr{sa("class", "form-control")})
		w.raw("\n                </div>\n                <div class=\"col-md-6\">\n                    ")
		w.label(st.ref(ieType), []attr{sa("class", "form-label")}, "")
		w.raw("\n                    ")
		w.selectFor(st.ref(ieType), []attr{sa("class", "form-select"), sa("x-model", "sourceType")}, func(selected func(string) bool) {
			w.raw("\n")
			for _, e := range sourceTypeGuide {
				val := e.t.String()
				w.raw("                            ")
				attrs := []attr{da("value", val)}
				if selected(val) {
					attrs = append(attrs, sa("selected", "selected"))
				}
				w.writeStart("option", attrs, false)
				w.enc(e.g.label)
				w.raw("</option>\n")
			}
			w.raw("                    ")
		})
		w.raw("\n                </div>\n                <div class=\"col-12\">\n                    ")
		w.label(st.ref(ieBaseURL), []attr{sa("class", "form-label")}, "")
		w.raw("\n                    ")
		w.input(st.ref(ieBaseURL), []attr{sa("class", "form-control"), da("placeholder", g.baseURLPlaceholder), sa(":placeholder", "guide.baseUrlPlaceholder")})
		w.raw("\n                    <div class=\"form-text\" x-text=\"guide.baseUrl\">")
		w.enc(g.baseURL)
		w.raw("</div>\n                </div>\n\n                <div class=\"col-md-6\">\n                    ")
		w.label(st.ref(ieUser), []attr{sa("class", "form-label")}, "")
		w.raw("\n                    ")
		w.input(st.ref(ieUser), []attr{sa("class", "form-control"), sa("autocomplete", "off")})
		w.raw("\n                    <div class=\"form-text\" x-text=\"guide.username\">")
		w.enc(g.username)
		w.raw("</div>\n                </div>\n                <div class=\"col-md-6\">\n                    ")
		keep := func(b bool) string {
			if b {
				return "Leave blank to keep existing"
			}
			return ""
		}
		w.label(st.ref(iePass), []attr{sa("class", "form-label")}, "")
		w.raw("\n                    ")
		w.input(st.ref(iePass), []attr{sa("type", "password"), sa("class", "form-control"), sa("autocomplete", "new-password"), da("placeholder", keep(in.hasExistingPassword))})
		w.raw("\n                    <div class=\"form-text\" x-text=\"guide.password\">")
		w.enc(g.password)
		w.raw("</div>\n                </div>\n                <div class=\"col-12\">\n                    ")
		w.label(st.ref(ieAPIKey), []attr{sa("class", "form-label")}, "")
		w.raw("\n                    ")
		w.input(st.ref(ieAPIKey), []attr{sa("type", "password"), sa("class", "form-control"), sa("autocomplete", "new-password"), da("placeholder", keep(in.hasKey))})
		w.raw("\n                    <div class=\"form-text\" x-text=\"guide.apiKey\">")
		w.enc(g.apiKey)
		w.raw("</div>\n                </div>\n\n                <div class=\"col-md-4\">\n                    ")
		w.label(st.ref(ieTimeout), []attr{sa("class", "form-label")}, "")
		w.raw("\n                    ")
		w.input(st.ref(ieTimeout), []attr{sa("type", "number"), sa("class", "form-control")})
		w.raw("\n                </div>\n")
		for _, f := range []*field{ieVerify, ieEnabled} {
			w.raw("                <div class=\"col-md-4 d-flex align-items-end\">\n                    <div class=\"form-check\">\n                        ")
			w.input(st.ref(f), []attr{sa("class", "form-check-input")})
			w.raw("\n                        ")
			w.label(st.ref(f), []attr{sa("class", "form-check-label")}, "")
			w.raw("\n                    </div>\n                </div>\n")
		}
		w.raw("\n                <div class=\"col-12\">\n                    ")
		w.label(st.ref(ieExtra), []attr{sa("class", "form-label")}, "")
		w.raw("\n                    ")
		w.textarea(st.ref(ieExtra), []attr{sa("class", "form-control qf-muted-mono"), sa("rows", "3"), da("placeholder", g.extraConfigPlaceholder), sa(":placeholder", "guide.extraConfigPlaceholder")})
		w.raw("\n                    <div class=\"form-text\" x-text=\"guide.extraConfig\">")
		w.enc(g.extraConfig)
		w.raw("</div>\n                </div>\n            </div>\n\n" +
			"            <div class=\"mt-4 d-flex gap-2 align-items-center\">\n" +
			"                <button type=\"submit\" class=\"btn btn-primary qf-ico-btn\"><i class=\"ti ti-device-floppy\" aria-hidden=\"true\"></i>Save</button>\n" +
			"                <a class=\"btn btn-outline-secondary\" href=\"" + HtmlEncode(x.pageURL("/Instances/Index", "")) + "\">Cancel</a>\n" +
			"                <button type=\"button\" class=\"btn btn-outline-secondary ms-auto qf-ico-btn\"\n" +
			"                        hx-post=\"?handler=TestConnection\" hx-include=\"closest form\"\n" +
			"                        hx-target=\"#edit-conn-test-result\" hx-swap=\"innerHTML\"\n" +
			"                        hx-indicator=\"#edit-conn-test-spinner\"><i class=\"ti ti-refresh\" aria-hidden=\"true\"></i>Test connection</button>\n" +
			"                <span id=\"edit-conn-test-spinner\" class=\"htmx-indicator small text-secondary qf-ico-btn\">\n" +
			"                    <span class=\"spinner-border spinner-border-sm\" role=\"status\" aria-hidden=\"true\"></span>testing&hellip;\n" +
			"                </span>\n" +
			"            </div>\n" +
			"            <div id=\"edit-conn-test-result\" class=\"mt-2\"></div>\n" +
			"            <div class=\"form-text\">Tests the values entered above (leave the password / API key blank to reuse the saved one).</div>\n" +
			"        ")
	})
	w.raw("\n    </div>\n</div>\n")
}
