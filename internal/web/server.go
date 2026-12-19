package web

import (
	"context"
	"fmt"
	"github.com/jgarza9788/torrentruler/internal/sources"
	"net/http"
	"runtime"
	"runtime/debug"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jgarza9788/torrentruler/internal/auth"
	"github.com/jgarza9788/torrentruler/internal/dataprotect"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/logx"
	"github.com/jgarza9788/torrentruler/internal/store"
)

var (
	afLog      = logx.Get("Microsoft.AspNetCore.Antiforgery.DefaultAntiforgery")
	tdLog      = logx.Get("Microsoft.AspNetCore.Mvc.ViewFeatures.CookieTempDataProvider")
	exLog      = logx.Get("Microsoft.AspNetCore.Diagnostics.ExceptionHandlerMiddleware")
	kestrelLog = logx.Get("Microsoft.AspNetCore.Server.Kestrel")
)

// Server is the web application (Program.cs): middleware pipeline, endpoints and services.
type Server struct {
	Store           *store.Store
	DP              *dataprotect.Provider
	Setup           *auth.SetupState
	Users           *auth.Users
	Development     bool
	EnvironmentName string // IHostEnvironment.EnvironmentName
	Svc             *Services

	authProtector *dataprotect.Protector
	afProtector   *dataprotect.Protector
	tdProtector   *dataprotect.Protector
	assets        *assetSet
}

// NewServer wires the protectors and static assets.
func NewServer(st *store.Store, dp *dataprotect.Provider, svc *Services) (*Server, error) {
	a, err := loadAssets()
	if err != nil {
		return nil, err
	}
	return &Server{
		Store: st, DP: dp, Setup: &auth.SetupState{}, Users: auth.NewUsers(st), Svc: svc,
		authProtector: dp.CreateProtector(authPurpose1, authScheme, authPurpose3),
		afProtector:   dp.CreateProtector(afPurpose),
		tdProtector:   dp.CreateProtector(tempDataPurpose),
		assets:        a,
	}, nil
}

// endpoint is a matched route.
type endpoint struct {
	kind      endpointKind
	page      *pageDef
	asset     *assetEndpoint
	methods   []string // allowed methods; nil = any
	anonymous bool
}

type endpointKind int

const (
	epPage endpointKind = iota
	epHealth
	epLogout
	epAsset
)

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Kestrel decodes request header values as ASCII or UTF-8 and rejects anything else (a
	// Latin-1 byte, say) as a bad request before the app sees it, closing the connection.
	for _, vs := range r.Header {
		for _, v := range vs {
			if !utf8.ValidString(v) {
				h := w.Header()
				h["Content-Length"] = []string{"0"}
				h["Connection"] = []string{"close"}
				h["Date"] = []string{time.Now().UTC().Format(http.TimeFormat)}
				h["Server"] = []string{"Kestrel"}
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
	}
	x := &Ctx{S: s, W: w, R: r, Ctx: r.Context(), status: 200}
	x.path = kestrelPath(r.URL.EscapedPath())
	x.originalPath = x.path
	x.query = parseQuery(r.URL.RawQuery)
	x.cookies = parseCookies(r.Header.Values("Cookie"))
	x.traceIdentifier()
	x.Ctx = sources.WithActivity(x.Ctx, x.activity)
	s.run(x)
	x.flush()
}

// run is the middleware pipeline: exception handler, routing, the first-run setup gate,
// authentication, authorization, then the endpoint.
func (s *Server) run(x *Ctx) {
	err := s.safely(x, s.pipeline)
	if err == nil {
		return
	}
	if dotnet.IsA(err, "OperationCanceledException") && x.Ctx.Err() != nil {
		if !x.started {
			x.status = 499
		}
		return
	}
	exLog.Error(err, "An unhandled exception has occurred while executing the request.")
	if s.Development {
		x.resetResponse()
		x.status = 500
		x.W.Header().Set("Content-Type", "text/plain; charset=utf-8")
		x.body.WriteString(logx.ExceptionString(err))
		return
	}
	// UseExceptionHandler("/Error"): clear the response and re-execute the pipeline at /Error.
	x.resetResponse()
	x.status = 500
	x.path = "/Error"
	x.page = ""
	x.routeVals = nil
	x.onStart(func() {
		h := x.W.Header()
		h.Set("Cache-Control", "no-cache,no-store")
		h.Set("Pragma", "no-cache")
		h.Set("Expires", "-1")
		delete(h, "ETag")
	})
	if err2 := s.safely(x, s.pipeline); err2 != nil {
		exLog.Error(err2, "An exception was thrown attempting to execute the error handler.")
		x.resetResponse()
		x.status = 500
	}
	x.path = x.originalPath
}

// resetResponse is HttpResponse.Clear(): status, headers and body (OnStarting callbacks stay).
func (x *Ctx) resetResponse() {
	x.body.Reset()
	h := x.W.Header()
	for k := range h {
		delete(h, k)
	}
	x.status = 200
}

func (s *Server) safely(x *Ctx, f func(*Ctx) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = recoveredError(r)
		}
	}()
	return f(x)
}

// recoveredError turns a recovered panic into the exception C# would have thrown.
func recoveredError(r any) error {
	if re, ok := r.(runtime.Error); ok && strings.Contains(re.Error(), "nil pointer dereference") {
		return dotnet.NullReference() // C#'s NullReferenceException
	}
	var err error
	if e, ok := r.(error); ok {
		err = e
	} else {
		err = dotnet.NewException("Exception", fmt.Sprint(r))
	}
	if dotnet.TypeOf(err) == "" {
		err = &dotnet.Exception{Type: "Exception", Message: err.Error() + "\n" + string(debug.Stack())}
	}
	return err
}

func (s *Server) pipeline(x *Ctx) error {
	ep, status, allow := s.match(x)

	// First-run gate (before authentication).
	p := x.path
	if !startsWithSegments(p, "/Setup") && !startsWithSegments(p, "/healthz") && !strings.Contains(p, ".") {
		done, err := s.Setup.IsSetupComplete(x.Ctx, s.Store)
		if err != nil {
			return err
		}
		if !done {
			x.redirectTo("/Setup")
			return nil
		}
	}

	// UseAuthentication: every request authenticates the default scheme.
	x.onStart(x.finishAuthResponse)
	x.authenticate()

	if ep == nil {
		x.status = status
		if allow != "" {
			x.W.Header().Set("Allow", allow)
		}
		return nil
	}

	// UseAuthorization
	if !ep.anonymous && !x.User.IsAuthenticated() {
		x.challenge()
		return nil
	}

	switch ep.kind {
	case epHealth:
		return s.health(x)
	case epLogout:
		x.SignOut()
		x.status = 302
		x.W.Header().Set("Location", "/Login")
		return nil
	case epAsset:
		return s.serveAsset(x, ep.asset)
	}
	return s.runPage(x, ep.page)
}

// startsWithSegments is PathString.StartsWithSegments (OrdinalIgnoreCase).
func startsWithSegments(path, prefix string) bool {
	if len(path) < len(prefix) || !dotnet.EqualsIgnoreCase(path[:len(prefix)], prefix) {
		return false
	}
	return len(path) == len(prefix) || path[len(prefix)] == '/'
}

// health is GET /healthz.
func (s *Server) health(x *Ctx) error {
	x.W.Header().Set("Content-Type", "application/json; charset=utf-8")
	if s.Store.CanConnect(x.Ctx) {
		x.body.WriteString(`{"status":"ok"}`)
		return nil
	}
	x.status = 503
	x.body.WriteString(`{"status":"unhealthy","reason":"database unreachable"}`)
	return nil
}

// match is endpoint routing: literal segments compare ignoring case, one trailing slash is
// tolerated, and an endpoint whose path matches but whose methods don't gives 405.
func (s *Server) match(x *Ctx) (*endpoint, int, string) {
	segs, ok := splitPath(x.path)
	if !ok {
		return nil, 404, ""
	}
	method := x.R.Method
	var allowed []string
	try := func(ep *endpoint) *endpoint {
		if ep.methods == nil {
			return ep
		}
		for _, m := range ep.methods {
			if m == method {
				return ep
			}
		}
		allowed = append(allowed, ep.methods...)
		return nil
	}
	if len(segs) == 1 && dotnet.EqualsIgnoreCase(segs[0], "healthz") {
		if ep := try(&endpoint{kind: epHealth, methods: []string{"GET"}, anonymous: true}); ep != nil {
			return ep, 0, ""
		}
	}
	if len(segs) == 1 && dotnet.EqualsIgnoreCase(segs[0], "Logout") {
		if ep := try(&endpoint{kind: epLogout, methods: []string{"POST"}}); ep != nil {
			return ep, 0, ""
		}
	}
	if a := s.assets.match(segs); a != nil {
		if ep := try(&endpoint{kind: epAsset, asset: a, methods: []string{"GET", "HEAD"}, anonymous: true}); ep != nil {
			return ep, 0, ""
		}
	}
	if pd, vals := matchPage(segs); pd != nil {
		x.page = pd.route
		x.routeVals = vals
		return &endpoint{kind: epPage, page: pd, anonymous: pd.anonymous}, 0, ""
	}
	if len(allowed) > 0 {
		return nil, 405, strings.Join(allowed, ", ")
	}
	return nil, 404, ""
}

// splitPath splits "/a/b/" into segments; an empty segment (other than one trailing slash)
// matches nothing.
func splitPath(p string) ([]string, bool) {
	if p == "" || p[0] != '/' {
		return nil, false
	}
	p = p[1:]
	if p == "" {
		return nil, true
	}
	p = strings.TrimSuffix(p, "/")
	segs := strings.Split(p, "/")
	for _, s := range segs {
		if s == "" {
			return nil, false
		}
	}
	return segs, true
}

var _ = context.Background
