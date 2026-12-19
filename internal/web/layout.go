package web

import (
	"strings"

	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

// Pages/Shared/_Layout.cshtml
func (x *Ctx) renderLayout(w *hw, v *view, body string) error {
	a := x.S.assets
	w.raw("<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n    <meta charset=\"utf-8\" />\n    <meta name=\"viewport\" content=\"width=device-width, initial-scale=1.0\" />\n    <title>")
	w.enc(v.title)
	w.raw(` - torrentruler</title>
    <script>
        // Applied before first paint so there's no flash of the wrong theme.
        (function () {
            var stored = null;
            try { stored = localStorage.getItem('torrentruler-theme'); } catch (e) {}
            var theme = stored || 'dark';
            if (theme !== 'auto') {
                document.documentElement.setAttribute('data-bs-theme', theme);
            }
        })();
    </script>
    <link rel="icon" type="image/svg+xml" href="` + a.url("~/img/icon.svg") + `" />
    <link rel="icon" href="` + a.url("~/favicon.ico") + `" sizes="any" />
    <meta name="theme-color" content="#09090b" media="(prefers-color-scheme: dark)" />
    <meta name="theme-color" content="#ffffff" media="(prefers-color-scheme: light)" />
    <link rel="stylesheet" href="` + a.url("~/lib/tabler-icons/dist/tabler-icons.min.css") + `" />
    <!-- TRIAL: Tabler (Bootstrap-based) in place of stock Bootstrap -- see wwwroot/lib/tabler -->
    <link rel="stylesheet" href="` + a.url("~/lib/tabler/dist/css/tabler.min.css") + `" />
    <link rel="stylesheet" href="` + a.url("~/css/site.css") + `" />
    <link rel="stylesheet" href="` + a.url("~/css/theme.css") + `" />
    <link rel="preload" href="` + a.url("~/fonts/geist.woff2") + `" as="font" type="font/woff2" crossorigin />
</head>
<body>
    <header>
        <nav class="navbar navbar-expand-lg border-bottom qf-navbar">
            <div class="container-fluid">
                <a class="qf-logo-link" title="torrentruler" href="/">
                    <img src="` + a.url("~/img/icon.svg") + `" alt="" class="qf-logo" />
                    <span class="qf-brand ms-2">torrentruler</span>
                </a>
                <button class="navbar-toggler" type="button" data-bs-toggle="offcanvas" data-bs-target="#qfNav"
                        aria-controls="qfNav" aria-label="Toggle navigation">
                    <span class="navbar-toggler-icon"></span>
                </button>
                <div class="offcanvas offcanvas-end offcanvas-lg" tabindex="-1" id="qfNav" aria-labelledby="qfNavLabel">
                    <div class="offcanvas-header d-lg-none">
                        <h5 class="offcanvas-title" id="qfNavLabel">torrentruler</h5>
                        <button type="button" class="btn-close" data-bs-dismiss="offcanvas" aria-label="Close"></button>
                    </div>
                    <div class="offcanvas-body d-flex flex-column flex-lg-row">
`)
	authed := x.User.IsAuthenticated()
	if authed {
		current := x.page
		isActive := func(prefix string) bool {
			return current == prefix || strings.HasPrefix(current, prefix+"/")
		}
		w.raw("                            <ul class=\"navbar-nav me-auto\">\n")
		nav := func(prefix, href, icon, label string) {
			w.raw("                                <li class=\"nav-item\">\n                                    ")
			attrs := []attr{}
			if isActive(prefix) {
				attrs = append(attrs, sa("class", "nav-link qf-ico-btn active"), da("aria-current", "page"))
			} else {
				attrs = append(attrs, sa("class", "nav-link qf-ico-btn "))
			}
			attrs = append(attrs, da("href", href))
			w.writeStart("a", attrs, false)
			w.raw("\n                                        <i class=\"ti " + icon + "\" aria-hidden=\"true\"></i>" + label + "\n                                    </a>\n                                </li>\n")
		}
		nav("/Index", "/", "ti-dashboard", "Dashboard")
		nav("/Rules", "/Rules", "ti-checklist", "Rules")
		nav("/Instances", "/Instances", "ti-plug-connected", "Instances")
		nav("/History", "/History", "ti-history", "History")
		nav("/Sandbox", "/Sandbox", "ti-terminal-2", "SQL")
		nav("/Settings", "/Settings", "ti-settings", "Settings")
		w.raw(`                            </ul>
                            <ul class="navbar-nav">
                                <li class="nav-item dropdown qf-theme-menu">
                                    <button type="button" class="btn btn-link nav-link dropdown-toggle qf-ico-btn" id="qfThemeButton"
                                            data-bs-toggle="dropdown" aria-expanded="false">
                                        <i class="ti ti-moon-stars" aria-hidden="true" id="qfThemeIcon"></i><span>Theme: <span id="qfThemeLabel">Dark</span></span>
                                    </button>
                                    <ul class="dropdown-menu dropdown-menu-end" aria-labelledby="qfThemeButton">
                                        <li><button type="button" class="dropdown-item qf-ico-btn" data-theme-choice="light" data-theme-icon="sun"><i class="ti ti-sun" aria-hidden="true"></i>Light<i class="ti ti-check qf-theme-check" aria-hidden="true"></i></button></li>
                                        <li><button type="button" class="dropdown-item qf-ico-btn" data-theme-choice="dark" data-theme-icon="moon-stars"><i class="ti ti-moon-stars" aria-hidden="true"></i>Dark<i class="ti ti-check qf-theme-check" aria-hidden="true"></i></button></li>
                                        <li><button type="button" class="dropdown-item qf-ico-btn" data-theme-choice="auto" data-theme-icon="circle-half"><i class="ti ti-circle-half" aria-hidden="true"></i>Match system<i class="ti ti-check qf-theme-check" aria-hidden="true"></i></button></li>
                                    </ul>
                                </li>
                                <li class="nav-item">
                                    <a class="nav-link qf-ico-btn" href="/Account/ChangePassword">
                                        <i class="ti ti-key" aria-hidden="true"></i>Change password
                                    </a>
                                </li>
                                <li class="nav-item">
                                    <form method="post" action="/Logout">
                                        <button type="submit" class="btn btn-link nav-link qf-ico-btn">
                                            <i class="ti ti-logout" aria-hidden="true"></i>Log out
                                        </button>
                                    </form>
                                </li>
                            </ul>
`)
	}
	w.raw(`                    </div>
                </div>
            </div>
        </nav>
`)
	if authed {
		if err := x.renderGlobalModeBanner(w); err != nil {
			return err
		}
	}
	w.raw("    </header>\n    <div class=\"container-fluid qf-content\">\n        ")
	w.raw("<main")
	w.raw(` role="main"`)
	if v.formPage {
		w.raw(` class="qf-form-container"`)
	}
	w.raw(">\n            ")
	w.raw(body)
	w.raw("\n        </main>\n    </div>\n\n    ")
	x.renderToastHost(w)
	w.raw("\n    ")
	renderConfirmModal(w)
	w.raw(`

    <script src="` + a.url("~/lib/jquery/dist/jquery.min.js") + `"></script>
    <script src="` + a.url("~/lib/tabler/dist/js/tabler.min.js") + `"></script>
    <script>
        (function () {
            var buttons = document.querySelectorAll('[data-theme-choice]');
            var label = document.getElementById('qfThemeLabel');
            var icon = document.getElementById('qfThemeIcon');
            function apply(theme) {
                if (theme === 'auto') {
                    document.documentElement.removeAttribute('data-bs-theme');
                } else {
                    document.documentElement.setAttribute('data-bs-theme', theme);
                }
                try { localStorage.setItem('torrentruler-theme', theme); } catch (e) {}
                buttons.forEach(function (b) {
                    var on = b.getAttribute('data-theme-choice') === theme;
                    b.classList.toggle('active', on);
                    b.setAttribute('aria-current', on ? 'true' : 'false');
                    if (on && label) label.textContent = b.textContent.trim();
                    if (on && icon) icon.className = 'ti ti-' + b.getAttribute('data-theme-icon');
                });
            }
            buttons.forEach(function (b) {
                b.addEventListener('click', function () { apply(b.getAttribute('data-theme-choice')); });
            });
            var stored = null;
            try { stored = localStorage.getItem('torrentruler-theme'); } catch (e) {}
            apply(stored || 'dark');
        })();
    </script>
    <script src="` + a.url("~/lib/htmx/htmx.min.js") + `"></script>
    <script src="` + a.url("~/lib/alpinejs/alpine.min.js") + `" defer></script>
    <script src="` + a.url("~/js/site.js") + `"></script>

    `)
	w.raw(v.scripts)
	w.raw("\n</body>\n</html>\n")
	return nil
}

// Pages/Shared/Components/GlobalModeBanner (the view component).
func (x *Ctx) renderGlobalModeBanner(w *hw) error {
	s, err := x.S.Store.SettingsOrNil(x.Ctx)
	if err != nil {
		return err
	}
	if s == nil || !(s.GlobalKillSwitch || s.GlobalDryRun) {
		return nil
	}
	kill, dry := s.GlobalKillSwitch, s.GlobalDryRun
	w.raw(`<div class="qf-global-banner `)
	if kill {
		w.raw("qf-global-banner-danger")
	} else {
		w.raw("qf-global-banner-warning")
	}
	w.raw("\" role=\"status\">\n    <i class=\"ti ")
	if kill {
		w.raw("ti-hand-stop")
	} else {
		w.raw("ti-flask")
	}
	w.raw(" flex-shrink-0\" aria-hidden=\"true\"></i>\n    <span>\n")
	if kill {
		w.raw("            <strong>Kill switch is ON:</strong> no rules run.") // <text> ends the line without its newline
	}
	if dry {
		w.raw("            <strong>")
		if kill {
			w.raw(" Global dry run is ON too.")
		} else {
			w.raw("Global dry run is ON:")
		}
		w.raw("</strong>\n")
		if !kill {
			w.raw("rules preview their actions, nothing is applied.")
		}
	}
	w.raw("    </span>\n    <a class=\"ms-auto text-nowrap\" href=\"/Settings\">Change in Settings</a>\n</div>\n")
	return nil
}

// Pages/Shared/_ToastHost.cshtml
func (x *Ctx) renderToastHost(w *hw) {
	queued := takeToasts(x.tempData())
	w.raw("<div class=\"qf-toast-stack\" id=\"qfToastStack\" role=\"status\" aria-live=\"polite\"></div>\n")
	if len(queued) > 0 {
		w.raw("    <script type=\"application/json\" id=\"qfQueuedToasts\">")
		w.raw(toastsJSON(queued))
		w.raw("</script>\n")
	}
	w.raw("<form id=\"qfUndoForm\" method=\"post\" hidden>")
	w.raw(x.antiforgeryInput())
	w.raw("</form>\n")
}

// antiforgeryInput is IHtmlGenerator.GenerateAntiforgery.
func (x *Ctx) antiforgeryInput() string {
	return `<input name="__RequestVerificationToken" type="hidden" value="` + HtmlEncode(x.afRequestToken()) + `" />`
}

// Pages/Shared/_ConfirmModal.cshtml
func renderConfirmModal(w *hw) {
	w.raw(`<div class="modal fade" id="qfConfirm" tabindex="-1" aria-labelledby="qfConfirmTitle" aria-hidden="true">
    <div class="modal-dialog modal-dialog-centered">
        <div class="modal-content">
            <div class="modal-header">
                <h2 class="modal-title h5" id="qfConfirmTitle">Are you sure?</h2>
                <button type="button" class="btn-close" data-bs-dismiss="modal" aria-label="Close"></button>
            </div>
            <div class="modal-body" id="qfConfirmBody"></div>
            <div class="modal-footer">
                <button type="button" class="btn btn-outline-secondary" data-bs-dismiss="modal">Cancel</button>
                <button type="button" class="btn btn-danger qf-ico-btn" id="qfConfirmOk"><i class="ti ti-check" aria-hidden="true"></i><span id="qfConfirmOkLabel">Confirm</span></button>
            </div>
        </div>
    </div>
</div>
`)
}

// ---- toasts (Toasts.cs) ----

type toast struct {
	kind, message string
	undoURL       *string
}

const toastsKey = "qf.toasts"

func toastsJSON(ts []toast) string {
	w := jsonx.NewWriter(false)
	w.StartArray()
	for _, t := range ts {
		w.StartObject()
		w.Key("kind")
		w.Str(t.kind)
		w.Key("message")
		w.Str(t.message)
		w.Key("undoUrl")
		if t.undoURL == nil {
			w.Null()
		} else {
			w.Str(*t.undoURL)
		}
		w.EndObject()
	}
	w.EndArray()
	return w.String()
}

// peekToasts is Toasts.Peek.
func peekToasts(td *TempData) []toast {
	s, ok := td.Peek(toastsKey)
	if !ok {
		return nil
	}
	return parseToasts(s)
}

// takeToasts is Toasts.Take.
func takeToasts(td *TempData) []toast {
	ts := peekToasts(td)
	td.Remove(toastsKey)
	return ts
}

// addToast is Toasts.Add.
func (x *Ctx) addToast(kind, message string, undoURL *string) {
	td := x.tempData()
	ts := append(peekToasts(td), toast{kind, message, undoURL})
	td.Set(toastsKey, toastsJSON(ts))
}

// parseToasts deserializes the stored list (case-insensitive property names, as Web options).
func parseToasts(s string) []toast {
	e, err := jsonx.ParseElement([]byte(s))
	if err != nil || e.Kind != jsonx.KindArray {
		return nil
	}
	var out []toast
	for _, it := range e.Items {
		if it.Kind != jsonx.KindObject {
			continue
		}
		var t toast
		for _, m := range it.Members {
			switch strings.ToLower(m.Name) {
			case "kind":
				t.kind = m.Value.Str
			case "message":
				t.message = m.Value.Str
			case "undourl":
				if m.Value.Kind == jsonx.KindString {
					u := m.Value.Str
					t.undoURL = &u
				} else {
					t.undoURL = nil
				}
			}
		}
		out = append(out, t)
	}
	return out
}

// triggerToast is Toasts.Trigger: adds to the HX-Trigger header's "qf-toast" list.
func (x *Ctx) triggerToast(kind, message string) {
	h := x.W.Header()
	existing := strings.Join(h["HX-Trigger"], ",")
	var list []toast
	other := []jsonx.Member{}
	if strings.TrimSpace(existing) != "" {
		if e, err := jsonx.ParseElement([]byte(existing)); err == nil && e.Kind == jsonx.KindObject {
			for _, m := range e.Members {
				if m.Name == "qf-toast" && m.Value.Kind == jsonx.KindArray {
					for _, it := range m.Value.Items {
						var t toast
						for _, mm := range it.Members {
							switch mm.Name {
							case "kind":
								t.kind = mm.Value.Str
							case "message":
								t.message = mm.Value.Str
							}
						}
						list = append(list, t)
					}
					continue
				}
				other = append(other, m)
			}
		}
	}
	list = append(list, toast{kind: kind, message: message})
	w := jsonx.NewWriter(false)
	w.StartObject()
	for _, m := range other {
		w.Key(m.Name)
		w.Element(m.Value)
	}
	w.Key("qf-toast")
	w.RawNumber(toastsJSON(list))
	w.EndObject()
	h["HX-Trigger"] = []string{w.String()}
}
