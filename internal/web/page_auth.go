package web

import (
	"strconv"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// propBinding is one property of a bound model: its metadata and accessors.
type propBinding struct {
	f   *field
	get func() any
	set func(v boundValue)
}

// bindModel is ComplexObjectModelBinder for a flat model bound under name (a [BindProperty]):
// binds each property, then validates the model. It returns the prefix used.
func (b *binder) bindModel(name string, props []propBinding) string {
	prefix := b.modelName(name)
	for _, p := range props {
		key := join(prefix, p.f.name)
		if v := b.bindSimple(key, p.f); v.set {
			p.set(v)
		}
	}
	b.validateModel(prefix, props)
	return prefix
}

// validateModel is the ValidationVisitor over the model's properties.
func (b *binder) validateModel(prefix string, props []propBinding) {
	container := map[string]any{}
	var group []*field
	for _, p := range props {
		container[p.f.name] = p.get()
		group = append(group, p.f)
	}
	for _, p := range props {
		b.validateField(join(prefix, p.f.name), p.f, p.get(), group, container)
	}
}

// nstr is a non-nullable string property that model binding can still set to null.
type nstr struct {
	v   string
	nil bool
}

func (s *nstr) get() any {
	if s.nil {
		return nil
	}
	return s.v
}

func (s *nstr) set(v boundValue) {
	if v.isNil {
		s.v, s.nil = "", true
		return
	}
	s.v, s.nil = v.s, false
}

// str is the value as the page code sees it (null reads as "" only where the C# would not throw).
func (s *nstr) str() string { return s.v }

// ---- Login ----

type loginState struct {
	username, password nstr
	returnURL          *string
	fields             []*field
	props              []propBinding
}

var (
	loginUsername  = &field{name: "Username", display: "Username", typ: ftString, validators: []validator{{kind: vRequired}}}
	loginPassword  = &field{name: "Password", display: "Password", typ: ftString, validators: []validator{{kind: vRequired}}}
	returnURLField = &field{name: "ReturnUrl", typ: ftNullString}
)

func newLoginState(x *Ctx) any {
	st := &loginState{}
	st.fields = []*field{loginUsername, loginPassword}
	st.props = []propBinding{
		{f: loginUsername, get: st.username.get, set: st.username.set},
		{f: loginPassword, get: st.password.get, set: st.password.set},
	}
	b := x.newBinder()
	if x.R.Method != "GET" && x.R.Method != "HEAD" {
		b.bindModel("Input", st.props)
	}
	// [BindProperty(SupportsGet = true)] ReturnUrl
	key := b.modelName("ReturnUrl")
	if v := b.bindSimple(key, returnURLField); v.set {
		if v.isNil {
			st.returnURL = nil
		} else {
			s := v.s
			st.returnURL = &s
		}
	}
	return st
}

func init() {
	registerPage(&pageDef{
		route: "/Login", segs: []string{"Login"}, anonymous: true,
		newState: newLoginState,
		handlers: []handlerDef{
			{method: "GET", fn: func(x *Ctx, st any) error {
				if x.User.IsAuthenticated() {
					return x.redirect("/")
				}
				return x.renderPage(pageByRoute("/Login"), st)
			}},
			{method: "POST", fn: loginPost},
		},
	})
	pageRenderers["/Login"] = renderLogin
}

func loginPost(x *Ctx, sti any) error {
	st := sti.(*loginState)
	p := pageByRoute("/Login")
	if !x.ms.IsValid() {
		return x.renderPage(p, st)
	}
	user, err := x.S.Users.ValidateCredentials(x.Ctx, st.username.str(), st.password.str())
	if err != nil {
		return err
	}
	if user == nil {
		x.ms.AddError("", "Invalid username or password.")
		return x.renderPage(p, st)
	}
	if err := x.SignIn(strconv.Itoa(user.ID), user.Username); err != nil {
		return err
	}
	if st.returnURL != nil && *st.returnURL != "" && isLocalURL(*st.returnURL) {
		return x.localRedirect(*st.returnURL)
	}
	return x.redirect("/")
}

// isLocalURL is IUrlHelper.IsLocalUrl.
func isLocalURL(u string) bool {
	if u == "" {
		return false
	}
	r := []rune(u)
	hasControl := func(rs []rune) bool {
		for _, c := range rs {
			if c <= 0x1f || c >= 0x7f && c <= 0x9f {
				return true
			}
		}
		return false
	}
	if r[0] == '/' {
		if len(r) == 1 {
			return true
		}
		if r[1] == '/' || r[1] == '\\' {
			return false
		}
		return !hasControl(r[1:])
	}
	if r[0] == '~' && len(r) > 1 && r[1] == '/' {
		if len(r) == 2 {
			return true
		}
		if r[2] == '/' || r[2] == '\\' {
			return false
		}
		return !hasControl(r[2:])
	}
	return false
}

// localRedirect is LocalRedirectResult: "~/" resolves against the (empty) path base.
func (x *Ctx) localRedirect(u string) error {
	if len(u) >= 2 && u[0] == '~' && u[1] == '/' {
		u = u[1:]
	}
	return x.redirect(u)
}

func pageByRoute(route string) *pageDef {
	for _, p := range pages {
		if p.route == route {
			return p
		}
	}
	return nil
}

// standalone page head shared by Login and Setup.
func (x *Ctx) authHead(w *hw, title string) {
	a := x.S.assets
	w.raw(`<!DOCTYPE html>
<html lang="en" data-bs-theme="dark">
<head>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1.0" />
    <title>` + title + ` - torrentruler</title>
    <link rel="icon" type="image/svg+xml" href="` + a.url("~/img/icon.svg") + `" />
    <link rel="icon" href="` + a.url("~/favicon.ico") + `" sizes="any" />
    <meta name="theme-color" content="#212529" />
    <link rel="stylesheet" href="` + a.url("~/lib/tabler-icons/dist/tabler-icons.min.css") + `" />
    <link rel="stylesheet" href="` + a.url("~/lib/tabler/dist/css/tabler.min.css") + `" />
</head>
<body>
`)
}

func renderLogin(x *Ctx, w *hw, sti any, v *view) {
	st := sti.(*loginState)
	v.layout = false
	v.title = "Log in"
	x.authHead(w, "Log in")
	w.raw("    <div class=\"container\" style=\"max-width: 380px; margin-top: 6rem;\">\n        <h1 class=\"h3 mb-3\">torrentruler</h1>\n\n        ")
	w.validationSummary([]attr{sa("class", "text-danger")}, false, []string{"Input.Username", "Input.Password", "Input", "ReturnUrl"})
	w.raw("\n\n        ")
	user := fieldRef{name: "Input.Username", f: loginUsername, value: st.username.get(), group: st.fields}
	pass := fieldRef{name: "Input.Password", f: loginPassword, value: st.password.get(), group: st.fields}
	var ret any
	if st.returnURL != nil {
		ret = *st.returnURL
	}
	w.form([]attr{sa("method", "post")}, "", func() {
		w.raw("\n            ")
		w.input(fieldRef{name: "ReturnUrl", f: returnURLField, value: ret}, []attr{sa("type", "hidden")})
		w.raw("\n            <div class=\"mb-3\">\n                ")
		w.label(user, []attr{sa("class", "form-label")}, "")
		w.raw("\n                ")
		w.input(user, []attr{sa("class", "form-control"), ma("autofocus"), sa("autocomplete", "username")})
		w.raw("\n            </div>\n            <div class=\"mb-3\">\n                ")
		w.label(pass, []attr{sa("class", "form-label")}, "")
		w.raw("\n                ")
		w.input(pass, []attr{sa("type", "password"), sa("class", "form-control"), sa("autocomplete", "current-password")})
		w.raw("\n            </div>\n            <button type=\"submit\" class=\"btn btn-primary w-100 qf-ico-btn\"><i class=\"ti ti-login\" aria-hidden=\"true\"></i>Log in</button>\n        ")
	})
	w.raw("\n    </div>\n</body>\n</html>\n")
}

// ---- Setup ----

type setupState struct {
	username, password, confirm nstr
	fields                      []*field
	props                       []propBinding
}

var (
	setupUsername = &field{name: "Username", display: "Username", typ: ftString, validators: []validator{{kind: vRequired}}}
	setupPassword = &field{name: "Password", display: "Password", typ: ftString, validators: []validator{{kind: vRequired}, {kind: vMinLength, n: 8, message: "Password must be at least 8 characters."}}}
	setupConfirm  = &field{name: "ConfirmPassword", display: "Confirm password", typ: ftString, validators: []validator{{kind: vRequired}, {kind: vCompare, other: "Password", message: "Passwords do not match."}}}
)

func newSetupState(x *Ctx) any {
	st := &setupState{}
	st.fields = []*field{setupUsername, setupPassword, setupConfirm}
	st.props = []propBinding{
		{f: setupUsername, get: st.username.get, set: st.username.set},
		{f: setupPassword, get: st.password.get, set: st.password.set},
		{f: setupConfirm, get: st.confirm.get, set: st.confirm.set},
	}
	if x.R.Method != "GET" && x.R.Method != "HEAD" {
		x.newBinder().bindModel("Input", st.props)
	}
	return st
}

func init() {
	registerPage(&pageDef{
		route: "/Setup", segs: []string{"Setup"}, anonymous: true,
		newState: newSetupState,
		handlers: []handlerDef{
			{method: "GET", fn: func(x *Ctx, st any) error {
				done, err := x.S.Setup.IsSetupComplete(x.Ctx, x.S.Store)
				if err != nil {
					return err
				}
				if done {
					return x.redirect("/")
				}
				return x.renderPage(pageByRoute("/Setup"), st)
			}},
			{method: "POST", fn: setupPost},
		},
	})
	pageRenderers["/Setup"] = renderSetup
}

func setupPost(x *Ctx, sti any) error {
	st := sti.(*setupState)
	p := pageByRoute("/Setup")
	done, err := x.S.Setup.IsSetupComplete(x.Ctx, x.S.Store)
	if err != nil {
		return err
	}
	if done {
		return x.redirect("/")
	}
	if !x.ms.IsValid() {
		return x.renderPage(p, st)
	}
	user, err := x.S.Users.CreateUser(x.Ctx, st.username.str(), st.password.str())
	if err != nil {
		if dotnet.IsA(err, "ArgumentException") {
			x.ms.AddError("", err.Error())
			return x.renderPage(p, st)
		}
		return err
	}
	settings, err := x.S.Store.Settings(x.Ctx)
	if err != nil {
		return err
	}
	orig := settings
	settings.SetupCompleted = true
	w := x.S.Store.Begin()
	w.UpdateSettings(&orig, &settings)
	if err := w.Save(x.Ctx); err != nil {
		return err
	}
	x.S.Setup.MarkComplete()
	if err := x.SignIn(strconv.Itoa(user.ID), user.Username); err != nil {
		return err
	}
	return x.redirect("/")
}

func renderSetup(x *Ctx, w *hw, sti any, v *view) {
	st := sti.(*setupState)
	v.layout = false
	v.title = "Setup"
	x.authHead(w, "Setup")
	w.raw("    <div class=\"container\" style=\"max-width: 420px; margin-top: 4rem;\">\n        <h1 class=\"h3 mb-3\">Welcome to torrentruler</h1>\n        <p class=\"text-muted\">Create the admin account to get started.</p>\n\n        ")
	w.validationSummary([]attr{sa("class", "text-danger")}, false, []string{"Input.Username", "Input.Password", "Input.ConfirmPassword", "Input"})
	w.raw("\n\n        ")
	refs := []fieldRef{
		{name: "Input.Username", f: setupUsername, value: st.username.get(), group: st.fields},
		{name: "Input.Password", f: setupPassword, value: st.password.get(), group: st.fields},
		{name: "Input.ConfirmPassword", f: setupConfirm, value: st.confirm.get(), group: st.fields},
	}
	inputs := [][]attr{
		{sa("class", "form-control"), ma("autofocus"), sa("autocomplete", "username")},
		{sa("type", "password"), sa("class", "form-control"), sa("autocomplete", "new-password")},
		{sa("type", "password"), sa("class", "form-control"), sa("autocomplete", "new-password")},
	}
	w.form([]attr{sa("method", "post")}, "", func() {
		w.raw("\n")
		for i, r := range refs {
			w.raw("            <div class=\"mb-3\">\n                ")
			w.label(r, []attr{sa("class", "form-label")}, "")
			w.raw("\n                ")
			w.input(r, inputs[i])
			w.raw("\n                ")
			w.validationMessage(r, []attr{sa("class", "text-danger")})
			w.raw("\n            </div>\n")
		}
		w.raw("            <button type=\"submit\" class=\"btn btn-primary w-100 qf-ico-btn\"><i class=\"ti ti-plus\" aria-hidden=\"true\"></i>Create admin account</button>\n        ")
	})
	w.raw("\n    </div>\n</body>\n</html>\n")
}

// ---- Error ----

func init() {
	registerPage(&pageDef{
		route: "/Error", segs: []string{"Error"}, anonymous: true, noAntiforgery: true,
		newState: func(x *Ctx) any { return nil },
		handlers: []handlerDef{
			{method: "GET", fn: func(x *Ctx, st any) error {
				return x.renderPage(pageByRoute("/Error"), x.traceIdentifier())
			}},
		},
	})
	pageRenderers["/Error"] = func(x *Ctx, w *hw, sti any, v *view) {
		v.title = "Error"
		// [ResponseCache(Duration = 0, Location = None, NoStore = true)]
		x.W.Header().Set("Cache-Control", "no-store,no-cache")
		x.W.Header().Set("Pragma", "no-cache")
		w.raw("\n<h1 class=\"text-danger\">Error.</h1>\n<h2 class=\"text-danger\">An error occurred while processing your request.</h2>\n\n")
		if id, _ := sti.(string); id != "" {
			w.raw("    <p>\n        <strong>Request ID:</strong> <code>")
			w.enc(id)
			w.raw("</code>\n    </p>\n")
		}
		w.raw(`
<h3>Development Mode</h3>
<p>
    Swapping to the <strong>Development</strong> environment displays detailed information about the error that occurred.
</p>
<p>
    <strong>The Development environment shouldn't be enabled for deployed applications.</strong>
    It can result in displaying sensitive information from exceptions to end users.
    For local debugging, enable the <strong>Development</strong> environment by setting the <strong>ASPNETCORE_ENVIRONMENT</strong> environment variable to <strong>Development</strong>
    and restarting the app.
</p>
`)
	}
}

// ---- Account/ChangePassword ----

type changePwState struct {
	current, newPw, confirm nstr
	success                 bool
	fields                  []*field
	props                   []propBinding
}

var (
	cpCurrent = &field{name: "CurrentPassword", display: "Current password", typ: ftString, validators: []validator{{kind: vRequired}}}
	cpNew     = &field{name: "NewPassword", display: "New password", typ: ftString, validators: []validator{{kind: vRequired}, {kind: vMinLength, n: 8, message: "Password must be at least 8 characters."}}}
	cpConfirm = &field{name: "ConfirmNewPassword", display: "Confirm new password", typ: ftString, validators: []validator{{kind: vRequired}, {kind: vCompare, other: "NewPassword", message: "Passwords do not match."}}}
)

func (st *changePwState) init() {
	st.fields = []*field{cpCurrent, cpNew, cpConfirm}
	st.props = []propBinding{
		{f: cpCurrent, get: st.current.get, set: st.current.set},
		{f: cpNew, get: st.newPw.get, set: st.newPw.set},
		{f: cpConfirm, get: st.confirm.get, set: st.confirm.set},
	}
}

func init() {
	registerPage(&pageDef{
		route: "/Account/ChangePassword", segs: []string{"Account", "ChangePassword"},
		newState: func(x *Ctx) any {
			st := &changePwState{}
			st.init()
			if x.R.Method != "GET" && x.R.Method != "HEAD" {
				x.newBinder().bindModel("Input", st.props)
			}
			return st
		},
		handlers: []handlerDef{
			{method: "GET", fn: func(x *Ctx, st any) error { return x.renderPage(pageByRoute("/Account/ChangePassword"), st) }},
			{method: "POST", fn: changePwPost},
		},
	})
	pageRenderers["/Account/ChangePassword"] = renderChangePw
}

func changePwPost(x *Ctx, sti any) error {
	st := sti.(*changePwState)
	p := pageByRoute("/Account/ChangePassword")
	if !x.ms.IsValid() {
		return x.renderPage(p, st)
	}
	idStr, _ := x.User.FindFirstValue(claimNameIdentifier)
	id, ok := dotnet.ParseInt32(idStr)
	if !ok {
		return dotnet.NewException("FormatException", "The input string '"+idStr+"' was not in a correct format.")
	}
	err := x.S.Users.ChangePassword(x.Ctx, int(id), st.current.str(), st.newPw.str())
	switch {
	case err == nil:
		st.success = true
		*st = changePwState{success: true}
		st.init()
		x.addToast("success", "Password changed.", nil)
	case dotnet.IsA(err, "InvalidOperationException") || dotnet.IsA(err, "ArgumentException"):
		x.ms.AddError("", err.Error())
	default:
		return err
	}
	return x.renderPage(p, st)
}

func renderChangePw(x *Ctx, w *hw, sti any, v *view) {
	st := sti.(*changePwState)
	v.title = "Change password"
	v.formPage = true
	w.raw("\n<h1 class=\"h3 mb-3\">Change password</h1>\n\n<div class=\"col-md-4\">\n")
	if st.success {
		w.raw("        <div class=\"alert alert-success\">Password changed.</div>\n")
	}
	w.raw("\n    ")
	w.validationSummary([]attr{sa("class", "text-danger")}, false, []string{"Input.CurrentPassword", "Input.NewPassword", "Input.ConfirmNewPassword", "Input"})
	w.raw("\n\n    ")
	refs := []fieldRef{
		{name: "Input.CurrentPassword", f: cpCurrent, value: st.current.get(), group: st.fields},
		{name: "Input.NewPassword", f: cpNew, value: st.newPw.get(), group: st.fields},
		{name: "Input.ConfirmNewPassword", f: cpConfirm, value: st.confirm.get(), group: st.fields},
	}
	ac := []string{"current-password", "new-password", "new-password"}
	w.form([]attr{sa("method", "post")}, "", func() {
		w.raw("\n")
		for i, r := range refs {
			w.raw("        <div class=\"mb-3\">\n            ")
			w.label(r, []attr{sa("class", "form-label")}, "")
			w.raw("\n            ")
			w.input(r, []attr{sa("type", "password"), sa("class", "form-control"), sa("autocomplete", ac[i])})
			w.raw("\n        </div>\n")
		}
		w.raw("        <button type=\"submit\" class=\"btn btn-primary qf-ico-btn\"><i class=\"ti ti-key\" aria-hidden=\"true\"></i>Change password</button>\n    ")
	})
	w.raw("\n</div>\n")
}
