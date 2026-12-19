package web

import (
	"bytes"
	"net/http"
	"strings"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// pageDef is one Razor page: its route and handlers.
type pageDef struct {
	route         string   // the page name, "/Rules/Index"
	segs          []string // literal URL segments of the template
	idParam       bool     // template ends with "{id:int?}"
	anonymous     bool
	noAntiforgery bool // [IgnoreAntiforgeryToken]
	handlers      []handlerDef
	// bind binds the page's [BindProperty] properties (supportsGet tells whether this is a GET
	// request whose properties without SupportsGet are skipped) and returns the page state.
	newState func(x *Ctx) any
}

type handlerDef struct {
	method string // "GET" / "POST"
	name   string // handler name, "" for the default
	fn     func(x *Ctx, st any) error
}

var pages []*pageDef

func registerPage(p *pageDef) { pages = append(pages, p) }

// matchPage is the page route table: "/X/Index" also answers at "/X", and "{id:int?}" takes an
// optional int segment.
func matchPage(segs []string) (*pageDef, map[string]string) {
	for _, p := range pages {
		if vals, ok := p.match(segs); ok {
			return p, vals
		}
	}
	return nil, nil
}

func (p *pageDef) match(segs []string) (map[string]string, bool) {
	vals := map[string]string{"page": p.route}
	lit := p.segs
	try := func(lit []string) bool {
		n := len(lit)
		if len(segs) < n {
			return false
		}
		for i := 0; i < n; i++ {
			if !dotnet.EqualsIgnoreCase(segs[i], lit[i]) {
				return false
			}
		}
		rest := segs[n:]
		switch {
		case len(rest) == 0:
			return true
		case len(rest) == 1 && p.idParam:
			if _, ok := dotnet.ParseInt32(rest[0]); !ok {
				return false
			}
			vals["id"] = rest[0]
			return true
		}
		return false
	}
	if try(lit) {
		return vals, true
	}
	if len(lit) > 0 && lit[len(lit)-1] == "Index" && !p.idParam && try(lit[:len(lit)-1]) {
		return vals, true
	}
	return nil, false
}

// pageResult is what a handler produced, executed after the handler returns.
type pageResult interface{ execute(x *Ctx) error }

// runPage is the PageActionInvoker: antiforgery, handler selection, binding, the handler, then
// the result.
func (s *Server) runPage(x *Ctx, p *pageDef) error {
	m := x.R.Method
	if !p.noAntiforgery && !(m == "GET" || m == "HEAD" || m == "TRACE" || m == "OPTIONS") {
		if err := x.validateAntiforgery(); err != nil {
			x.status = 400
			return nil
		}
	}
	h := selectHandler(x, p)
	err := s.safely(x, func(x *Ctx) error {
		x.tempData() // SaveTempDataFilter.OnResourceExecuting
		st := p.newState(x)
		if h == nil {
			if m == "OPTIONS" {
				return nil // HandleOptionsRequestsPageFilter: 200 OK
			}
			return x.renderPage(p, st)
		}
		return h.fn(x, st)
	})
	if err != nil {
		// SaveTempDataFilter.OnResourceExecuted: an unhandled exception stops TempData saving
		// for the rest of the request (the error page's view starts the response first).
		x.tdUnhandled = true
	}
	return err
}

// selectHandler is DefaultPageHandlerMethodSelector.
func selectHandler(x *Ctx, p *pageDef) *handlerDef {
	name := ""
	hasName := false
	if v := x.queryValues("handler"); len(v) > 0 {
		name, hasName = v[0], true
	}
	pick := func(method string) []*handlerDef {
		var out []*handlerDef
		for i := range p.handlers {
			h := &p.handlers[i]
			if !dotnet.EqualsIgnoreCase(h.method, method) {
				continue
			}
			if h.name != "" && !(hasName && dotnet.EqualsIgnoreCase(h.name, name)) {
				continue
			}
			out = append(out, h)
		}
		return out
	}
	cands := pick(x.R.Method)
	if len(cands) == 0 && x.R.Method == "HEAD" {
		cands = pick("GET")
	}
	for _, h := range cands {
		if h.name != "" {
			return h
		}
	}
	if len(cands) > 0 {
		return cands[0]
	}
	return nil
}

// ---- rendering ----

// view is the state of one view rendering: ViewData and the body/sections.
type view struct {
	title    string
	formPage bool
	layout   bool
	scripts  string // @section Scripts
}

// pageRenderer renders a page's body (and fills v); set on each pageDef by its file.
var pageRenderers = map[string]func(x *Ctx, w *hw, st any, v *view){}

// renderPage is PageResult: the page, inside the layout unless it opts out.
func (x *Ctx) renderPage(p *pageDef, st any) error {
	var body bytes.Buffer
	w := &hw{b: &body, x: x}
	v := &view{layout: true}
	pageRenderers[p.route](x, w, st, v)
	x.W.Header().Set("Content-Type", "text/html; charset=utf-8")
	if !v.layout {
		x.body.Write(body.Bytes())
		return nil
	}
	lw := &hw{b: &x.body, x: x}
	return x.renderLayout(lw, v, body.String())
}

// redirect is a RedirectToPage / LocalRedirect / Redirect result (302).
func (x *Ctx) redirect(url string) error {
	x.redirectTo(url)
	return nil
}

func (x *Ctx) notFound() error {
	x.status = 404
	return nil
}

func (x *Ctx) badRequest() error {
	x.status = 400
	return nil
}

// content is a ContentResult.
func (x *Ctx) content(s, contentType string) error {
	x.W.Header().Set("Content-Type", contentType)
	x.body.WriteString(s)
	return nil
}

// partial is a PartialViewResult.
func (x *Ctx) partial(render func(w *hw)) error {
	x.W.Header().Set("Content-Type", "text/html; charset=utf-8")
	w := &hw{b: &x.body, x: x}
	render(w)
	return nil
}

// isHtmx reports an htmx request (HX-Request: true).
func (x *Ctx) isHtmx() bool {
	return strings.EqualFold(x.R.Header.Get("HX-Request"), "true")
}

var _ = http.MethodGet
