package web

import (
	"encoding/base64"
	"strings"
	"time"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// Claim type URIs (System.Security.Claims.ClaimTypes).
const (
	claimName           = "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/name"
	claimRole           = "http://schemas.microsoft.com/ws/2008/06/identity/claims/role"
	claimNameIdentifier = "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/nameidentifier"
	claimString         = "http://www.w3.org/2001/XMLSchema#string"
	localAuthority      = "LOCAL AUTHORITY"
	authScheme          = "Cookies"
	authCookieName      = "torrentruler.auth"
	authPurpose1        = "Microsoft.AspNetCore.Authentication.Cookies.CookieAuthenticationMiddleware"
	authPurpose3        = "v2"
	loginPath           = "/Login"
	expireTimeSpan      = 14 * 24 * time.Hour
)

type kv struct{ k, v string }

type claim struct {
	typ, value, valueType, issuer, originalIssuer string
	props                                         []kv
}

type identity struct {
	authType, nameType, roleType string
	claims                       []claim
	bootstrap                    *string
	actor                        *identity
}

func (i *identity) isAuthenticated() bool { return i.authType != "" }

func (i *identity) find(typ string) *claim {
	for k := range i.claims {
		if dotnet.EqualsIgnoreCase(i.claims[k].typ, typ) {
			return &i.claims[k]
		}
	}
	return nil
}

// ticket is AuthenticationTicket as TicketSerializer (format 5) stores it.
type ticket struct {
	scheme     string
	identities []*identity
	props      []kv // AuthenticationProperties.Items, in dictionary order
}

func (t *ticket) prop(k string) (string, bool) {
	for _, p := range t.props {
		if p.k == k {
			return p.v, true
		}
	}
	return "", false
}

func (t *ticket) setProp(k, v string) {
	for i := range t.props {
		if t.props[i].k == k {
			t.props[i].v = v
			return
		}
	}
	t.props = append(t.props, kv{k, v})
}

// propTime is AuthenticationProperties.GetDateTimeOffset: TryParseExact(value, "r").
func (t *ticket) propTime(k string) (time.Time, bool) {
	v, ok := t.prop(k)
	if !ok {
		return time.Time{}, false
	}
	tm, err := time.Parse("Mon, 02 Jan 2006 15:04:05 GMT", v)
	if err != nil {
		return time.Time{}, false
	}
	return tm, true
}

// Principal is the signed-in user (ClaimsPrincipal).
type Principal struct{ t *ticket }

// primary is ClaimsPrincipal.Identity: the first identity.
func (p *Principal) primary() *identity {
	if p == nil || len(p.t.identities) == 0 {
		return nil
	}
	return p.t.identities[0]
}

// IsAuthenticated is User.Identity?.IsAuthenticated == true.
func (p *Principal) IsAuthenticated() bool {
	i := p.primary()
	return i != nil && i.isAuthenticated()
}

// FindFirstValue is ClaimsPrincipal.FindFirstValue: the first matching claim across identities.
func (p *Principal) FindFirstValue(typ string) (string, bool) {
	if p == nil {
		return "", false
	}
	for _, i := range p.t.identities {
		if c := i.find(typ); c != nil {
			return c.value, true
		}
	}
	return "", false
}

func writeWithDefault(w *binWriter, v, def string) {
	if v == def {
		w.str("\x00")
	} else {
		w.str(v)
	}
}

func readWithDefault(r *binReader, def string) (string, error) {
	s, err := r.str()
	if err != nil {
		return "", err
	}
	if s == "\x00" {
		return def, nil
	}
	return s, nil
}

func (t *ticket) serialize() []byte {
	var w binWriter
	w.int32(5)
	w.str(t.scheme)
	w.int32(int32(len(t.identities)))
	for _, i := range t.identities {
		writeIdentity(&w, i)
	}
	w.int32(1)
	w.int32(int32(len(t.props)))
	for _, p := range t.props {
		w.str(p.k)
		w.str(p.v)
	}
	return w.Bytes()
}

func writeIdentity(w *binWriter, i *identity) {
	w.str(i.authType)
	writeWithDefault(w, i.nameType, claimName)
	writeWithDefault(w, i.roleType, claimRole)
	w.int32(int32(len(i.claims)))
	for _, c := range i.claims {
		writeWithDefault(w, c.typ, i.nameType)
		w.str(c.value)
		writeWithDefault(w, c.valueType, claimString)
		writeWithDefault(w, c.issuer, localAuthority)
		writeWithDefault(w, c.originalIssuer, c.issuer)
		w.int32(int32(len(c.props)))
		for _, p := range c.props {
			w.str(p.k)
			w.str(p.v)
		}
	}
	if i.bootstrap != nil && *i.bootstrap != "" {
		w.boolean(true)
		w.str(*i.bootstrap)
	} else {
		w.boolean(false)
	}
	if i.actor != nil {
		w.boolean(true)
		writeIdentity(w, i.actor)
	} else {
		w.boolean(false)
	}
}

// deserializeTicket is TicketSerializer.Read; nil for a version mismatch or bad data.
func deserializeTicket(b []byte) *ticket {
	r := &binReader{b: b}
	v, err := r.int32()
	if err != nil || v != 5 {
		return nil
	}
	t := &ticket{}
	if t.scheme, err = r.str(); err != nil {
		return nil
	}
	n, err := r.int32()
	if err != nil || n < 0 {
		return nil
	}
	for k := int32(0); k != n; k++ {
		i, err := readIdentity(r)
		if err != nil {
			return nil
		}
		t.identities = append(t.identities, i)
	}
	pv, err := r.int32()
	if err != nil {
		return nil
	}
	if pv != 1 {
		return nil // PropertiesSerializer.Read returns null; the ticket's properties default
	}
	pn, err := r.int32()
	if err != nil || pn < 0 {
		return nil
	}
	seen := map[string]bool{}
	for k := int32(0); k != pn; k++ {
		key, err := r.str()
		if err != nil {
			return nil
		}
		val, err := r.str()
		if err != nil {
			return nil
		}
		if seen[key] { // Dictionary.Add throws on a duplicate key
			return nil
		}
		seen[key] = true
		t.props = append(t.props, kv{key, val})
	}
	return t
}

func readIdentity(r *binReader) (*identity, error) {
	i := &identity{}
	var err error
	if i.authType, err = r.str(); err != nil {
		return nil, err
	}
	if i.nameType, err = readWithDefault(r, claimName); err != nil {
		return nil, err
	}
	if i.roleType, err = readWithDefault(r, claimRole); err != nil {
		return nil, err
	}
	n, err := r.int32()
	if err != nil {
		return nil, err
	}
	for k := int32(0); k != n; k++ {
		var c claim
		if c.typ, err = readWithDefault(r, i.nameType); err != nil {
			return nil, err
		}
		if c.value, err = r.str(); err != nil {
			return nil, err
		}
		if c.valueType, err = readWithDefault(r, claimString); err != nil {
			return nil, err
		}
		if c.issuer, err = readWithDefault(r, localAuthority); err != nil {
			return nil, err
		}
		if c.originalIssuer, err = readWithDefault(r, c.issuer); err != nil {
			return nil, err
		}
		pn, err := r.int32()
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for j := int32(0); j != pn; j++ {
			key, err := r.str()
			if err != nil {
				return nil, err
			}
			val, err := r.str()
			if err != nil {
				return nil, err
			}
			if seen[key] {
				return nil, errBinEOF
			}
			seen[key] = true
			c.props = append(c.props, kv{key, val})
		}
		i.claims = append(i.claims, c)
	}
	b, err := r.boolean()
	if err != nil {
		return nil, err
	}
	if b {
		s, err := r.str()
		if err != nil {
			return nil, err
		}
		i.bootstrap = &s
	}
	if b, err = r.boolean(); err != nil {
		return nil, err
	}
	if b {
		if i.actor, err = readIdentity(r); err != nil {
			return nil, err
		}
	}
	return i, nil
}

// ---- CookieAuthenticationHandler ----

func (x *Ctx) authCookieOptions() cookieOptions {
	return cookieOptions{path: "/", secure: x.R.TLS != nil, sameSite: sameSiteLax, httpOnly: true}
}

// unprotectTicket is SecureDataFormat<AuthenticationTicket>.Unprotect: any failure is null.
func (s *Server) unprotectTicket(v string) *ticket {
	b, err := dotnet.Base64UrlDecode(v)
	if err != nil {
		return nil
	}
	plain, err := s.authProtector.UnprotectBytes(b)
	if err != nil {
		return nil
	}
	return deserializeTicket(plain)
}

func (s *Server) protectTicket(t *ticket) (string, error) {
	b, err := s.authProtector.ProtectBytes(t.serialize())
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// authenticate is AuthenticationMiddleware -> CookieAuthenticationHandler.HandleAuthenticateAsync.
func (x *Ctx) authenticate() {
	v, _ := x.getChunkedCookie(authCookieName)
	if v == "" {
		return
	}
	t := x.S.unprotectTicket(v)
	if t == nil {
		return
	}
	now := x.now()
	if exp, ok := t.propTime(".expires"); ok && exp.Before(now) {
		return
	}
	// CheckForRefreshAsync (sliding expiration)
	issued, okI := t.propTime(".issued")
	expires, okE := t.propTime(".expires")
	allow := true
	if v, ok := t.prop(".refresh"); ok {
		allow = !dotnet.EqualsIgnoreCase(v, "False")
	}
	if okI && okE && allow {
		elapsed := now.Sub(issued)
		remaining := expires.Sub(now)
		if remaining < elapsed {
			x.refreshTicket = t
			x.refreshIssued = now
			x.refreshExpires = now.Add(expires.Sub(issued))
		}
	}
	x.User = &Principal{t: t}
}

// finishAuthResponse is CookieAuthenticationHandler.FinishResponseAsync (an OnStarting callback):
// a sliding refresh re-issues the cookie unless the request signed in or out.
func (x *Ctx) finishAuthResponse() {
	if x.refreshTicket == nil || x.signedIn || x.signedOut {
		return
	}
	t := x.refreshTicket
	t.setProp(".issued", rfc1123(x.refreshIssued))
	t.setProp(".expires", rfc1123(x.refreshExpires))
	v, err := x.S.protectTicket(t)
	if err != nil {
		panic(err)
	}
	x.appendChunkedCookie(authCookieName, v, x.authCookieOptions())
}

// SignIn is HttpContext.SignInAsync("Cookies", principal) for a user id and name.
func (x *Ctx) SignIn(userID, username string) error {
	x.signedIn = true
	now := x.now()
	id := &identity{authType: authScheme, nameType: claimName, roleType: claimRole}
	for _, c := range [][2]string{{claimNameIdentifier, userID}, {claimName, username}} {
		id.claims = append(id.claims, claim{typ: c[0], value: c[1], valueType: claimString, issuer: localAuthority, originalIssuer: localAuthority})
	}
	t := &ticket{scheme: authScheme, identities: []*identity{id}}
	t.setProp(".issued", rfc1123(now))
	t.setProp(".expires", rfc1123(now.Add(expireTimeSpan)))
	v, err := x.S.protectTicket(t)
	if err != nil {
		return err
	}
	x.appendChunkedCookie(authCookieName, v, x.authCookieOptions())
	x.applyAuthHeaders(true, x.originalPathIs(loginPath))
	return nil
}

// SignOut is HttpContext.SignOutAsync("Cookies").
func (x *Ctx) SignOut() {
	x.signedOut = true
	x.deleteChunkedCookie(authCookieName, x.authCookieOptions())
	x.applyAuthHeaders(true, x.originalPathIs(loginPath))
}

// applyAuthHeaders is CookieAuthenticationHandler.ApplyHeaders.
func (x *Ctx) applyAuthHeaders(shouldRedirect, honorReturnURL bool) {
	h := x.W.Header()
	h.Set("Cache-Control", "no-cache,no-store")
	h.Set("Pragma", "no-cache")
	h.Set("Expires", "Thu, 01 Jan 1970 00:00:00 GMT")
	if shouldRedirect && x.status == 200 && honorReturnURL {
		ru := x.queryFirst("ReturnUrl")
		if ru != "" && isHostRelative(ru) {
			x.redirectTo(ru)
		}
	}
}

func isHostRelative(p string) bool {
	if p == "" {
		return false
	}
	if len(p) == 1 {
		return p[0] == '/'
	}
	return p[0] == '/' && p[1] != '/' && p[1] != '\\'
}

// challenge is CookieAuthenticationHandler.HandleChallengeAsync: redirect to the login page
// with the current path and query as ReturnUrl (an AJAX request gets 401 and a Location header).
func (x *Ctx) challenge() {
	ret := x.originalPath
	if x.R.URL.RawQuery != "" || x.R.URL.ForceQuery {
		ret += "?" + x.R.URL.RawQuery
	}
	target := x.requestScheme() + "://" + x.R.Host + loginPath + "?ReturnUrl=" + urlEncodeQuery(ret)
	if strings.Join(x.R.Header.Values("X-Requested-With"), ",") == "XMLHttpRequest" || x.queryFirst("X-Requested-With") == "XMLHttpRequest" {
		x.W.Header().Set("Location", target)
		x.status = 401
		return
	}
	x.redirectTo(target)
}

func (x *Ctx) requestScheme() string {
	if x.R.TLS != nil {
		return "https"
	}
	return "http"
}
