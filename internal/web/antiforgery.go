package web

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

const (
	afCookieName   = ".AspNetCore.Antiforgery.0xSXw5t-urg" // prefix + Base64Url(SHA256("torrentruler"))[0..8]
	afFormField    = "__RequestVerificationToken"
	afHeaderName   = "RequestVerificationToken"
	afPurpose      = "Microsoft.AspNetCore.Antiforgery.AntiforgeryToken.v1"
	afValidationEx = "AntiforgeryValidationException"
)

// afToken is AntiforgeryToken.
type afToken struct {
	security    []byte // 16 bytes
	isCookie    bool
	claimUID    []byte // 32 bytes or nil
	username    string
	additional  string
	hasUsername bool
}

// antiforgeryFeature is the per-request IAntiforgeryFeature state.
type antiforgeryFeature struct {
	haveDeserializedCookie bool
	cookieToken            *afToken
	haveGeneratedNew       bool
	newCookieToken         *afToken
	newCookieString        string
	haveStoredNewCookie    bool
	newRequestToken        *afToken
	newRequestString       string
}

func (s *Server) serializeAF(t *afToken) string {
	var w binWriter
	w.WriteByte(1)
	w.Write(t.security)
	w.boolean(t.isCookie)
	if !t.isCookie {
		if t.claimUID != nil {
			w.boolean(true)
			w.Write(t.claimUID)
		} else {
			w.boolean(false)
			w.str(t.username)
		}
		w.str(t.additional)
	}
	b, err := s.afProtector.ProtectBytes(w.Bytes())
	if err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

var errAFDeserialize = errors.New("The antiforgery token could not be decrypted.")

// deserializeAF is DefaultAntiforgeryTokenSerializer.Deserialize.
func (s *Server) deserializeAF(v string) (*afToken, error) {
	b, err := dotnet.Base64UrlDecode(v)
	if err != nil {
		return nil, &dotnet.Exception{Type: afValidationEx, Message: errAFDeserialize.Error(), Inner: err}
	}
	plain, err := s.afProtector.UnprotectBytes(b)
	if err != nil {
		return nil, &dotnet.Exception{Type: afValidationEx, Message: errAFDeserialize.Error(), Inner: err}
	}
	r := &binReader{b: plain}
	fail := &dotnet.Exception{Type: afValidationEx, Message: errAFDeserialize.Error()}
	ver, err := r.byte1()
	if err != nil || ver != 1 {
		return nil, fail
	}
	t := &afToken{}
	if t.security, err = r.bytesN(16); err != nil || len(t.security) != 16 {
		return nil, fail
	}
	if t.isCookie, err = r.boolean(); err != nil {
		return nil, fail
	}
	if !t.isCookie {
		hasUID, err := r.boolean()
		if err != nil {
			return nil, fail
		}
		if hasUID {
			if t.claimUID, err = r.bytesN(32); err != nil || len(t.claimUID) != 32 {
				return nil, fail
			}
		} else {
			if t.username, err = r.str(); err != nil {
				return nil, fail
			}
			t.hasUsername = true
		}
		if t.additional, err = r.str(); err != nil {
			return nil, fail
		}
	}
	if !r.atEOF() {
		return nil, fail
	}
	return t, nil
}

// claimUID is DefaultClaimUidExtractor.ExtractClaimUid for the authenticated identities.
func (p *Principal) claimUID() []byte {
	if p == nil {
		return nil
	}
	var params []string
	found := false
	for _, i := range p.t.identities {
		if !i.isAuthenticated() {
			continue
		}
		for _, typ := range []string{"sub", claimNameIdentifier, "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/upn"} {
			for _, c := range i.claims {
				if c.typ == typ { // FindFirst with an Ordinal predicate
					if c.value != "" {
						params = []string{c.typ, c.value, c.issuer}
						found = true
					}
					break
				}
			}
			if found {
				break
			}
		}
		break
	}
	if !found {
		var all []claim
		for _, i := range p.t.identities {
			if i.isAuthenticated() {
				all = append(all, i.claims...)
			}
		}
		if len(all) == 0 {
			return nil
		}
		stableSortClaims(all)
		for _, c := range all {
			params = append(params, c.typ, c.value, c.issuer)
		}
	}
	var w binWriter
	for _, s := range params {
		w.str(s)
	}
	h := sha256.Sum256(w.Bytes())
	return h[:]
}

// stableSortClaims is List<Claim>.Sort by Type (Ordinal). List.Sort is an unstable introsort;
// equal types keep the order insertion sort gives for small lists.
func stableSortClaims(c []claim) {
	for i := 1; i < len(c); i++ {
		for j := i; j > 0 && c[j].typ < c[j-1].typ; j-- {
			c[j], c[j-1] = c[j-1], c[j]
		}
	}
}

func (x *Ctx) authenticatedIdentity() *identity {
	if x.User == nil {
		return nil
	}
	for _, i := range x.User.t.identities {
		if i.isAuthenticated() {
			return i
		}
	}
	return nil
}

// getTokensInternal is DefaultAntiforgery.GetTokensInternal.
func (x *Ctx) afTokens() {
	f := &x.af
	if !f.haveDeserializedCookie {
		if v, ok := x.cookies.get(afCookieName); ok && v != "" {
			if t, err := x.S.deserializeAF(v); err == nil {
				f.cookieToken = t
			} else {
				afLog.Error(err, "An exception was thrown while deserializing the token.")
			}
		}
		f.haveDeserializedCookie = true
	}
	if !f.haveGeneratedNew {
		if f.cookieToken == nil || !f.cookieToken.isCookie {
			sec := make([]byte, 16)
			rand.Read(sec)
			f.newCookieToken = &afToken{security: sec, isCookie: true}
		}
		f.haveGeneratedNew = true
	}
	if f.newRequestToken == nil {
		ct := f.newCookieToken
		if ct == nil {
			ct = f.cookieToken
		}
		rt := &afToken{security: ct.security}
		if id := x.authenticatedIdentity(); id != nil {
			rt.claimUID = x.User.claimUID()
			if rt.claimUID == nil {
				if c := id.find(id.nameType); c != nil {
					rt.username = c.value
				}
			}
		}
		f.newRequestToken = rt
	}
}

// afRequestToken is IAntiforgery.GetAndStoreTokens(...).RequestToken, as the form tag helper
// and @Html.AntiForgeryToken() use it.
func (x *Ctx) afRequestToken() string {
	x.afTokens()
	f := &x.af
	if f.newCookieToken != nil && f.newCookieString == "" {
		f.newCookieString = x.S.serializeAF(f.newCookieToken)
	}
	if f.newRequestString == "" {
		f.newRequestString = x.S.serializeAF(f.newRequestToken)
	}
	if !f.haveStoredNewCookie && f.newCookieToken != nil {
		x.appendCookie(afCookieName, f.newCookieString, cookieOptions{path: "/", sameSite: sameSiteStrict, httpOnly: true})
		if x.W.Header().Get("X-Frame-Options") == "" {
			x.W.Header().Set("X-Frame-Options", "SAMEORIGIN")
		}
		f.haveStoredNewCookie = true
	}
	if !x.started {
		x.setDoNotCache()
	}
	return f.newRequestString
}

// setDoNotCache is DefaultAntiforgery.SetDoNotCacheHeaders: Cache-Control and Pragma are only
// replaced when they don't already forbid caching.
func (x *Ctx) setDoNotCache() {
	h := x.W.Header()
	logOverride := false
	if cc := h.Values("Cache-Control"); len(cc) > 0 {
		joined := strings.Join(cc, ",")
		if !hasDirective(joined, "no-cache") || !hasDirective(joined, "no-store") {
			logOverride = true
			h.Set("Cache-Control", "no-cache, no-store")
		}
	} else {
		h.Set("Cache-Control", "no-cache, no-store")
	}
	if p := h.Values("Pragma"); len(p) > 0 {
		if !dotnet.EqualsIgnoreCase(p[0], "no-cache") {
			logOverride = true
			h.Set("Pragma", "no-cache")
		}
	} else {
		h.Set("Pragma", "no-cache")
	}
	if logOverride {
		afLog.Warn(nil, "The 'Cache-Control' and 'Pragma' headers have been overridden and set to 'no-cache, no-store' and 'no-cache' respectively to prevent caching of this response. Any response that uses antiforgery should not be cached.")
	}
}

// hasDirective reports a Cache-Control directive (CacheControlHeaderValue parsing, simplified to
// comma-separated tokens compared ignoring case).
func hasDirective(v, d string) bool {
	for _, part := range bytes.Split([]byte(v), []byte(",")) {
		t := string(bytes.TrimSpace(part))
		if i := bytes.IndexByte([]byte(t), '='); i >= 0 {
			t = t[:i]
		}
		if dotnet.EqualsIgnoreCase(t, d) {
			return true
		}
	}
	return false
}

// validateAntiforgery is DefaultAntiforgery.ValidateRequestAsync; a failure is an
// AntiforgeryValidationException (the page filter answers 400).
func (x *Ctx) validateAntiforgery() error {
	// DefaultAntiforgeryTokenStore.GetRequestTokensAsync
	cookie, _ := x.cookies.get(afCookieName)
	var req *string
	if v := x.R.Header.Values(afHeaderName); len(v) > 0 {
		j := strings.Join(v, ",")
		req = &j
	} else if x.hasFormContentType() {
		if err := x.loadForm(); err != nil {
			return &dotnet.Exception{Type: afValidationEx, Message: "Unable to read the antiforgery request token from the posted form.", Inner: err}
		}
		if v := x.formValues(afFormField); len(v) > 0 {
			j := strings.Join(v, ",")
			req = &j
		}
	}
	if cookie == "" {
		return dotnet.NewException(afValidationEx, "The required antiforgery cookie \""+afCookieName+"\" is not present.")
	}
	if req == nil {
		if !x.hasFormContentType() {
			return dotnet.NewException(afValidationEx, "The required antiforgery header value \""+afHeaderName+"\" is not present.")
		}
		return dotnet.NewException(afValidationEx, "The required antiforgery request token was not provided in either form field \""+afFormField+"\" or header value \""+afHeaderName+"\".")
	}
	reqTok := *req
	ct, err := x.S.deserializeAF(cookie)
	if err != nil {
		return err
	}
	rt, err := x.S.deserializeAF(reqTok)
	if err != nil {
		return err
	}
	// TryValidateTokenSet
	if !ct.isCookie || rt.isCookie {
		return dotnet.NewException(afValidationEx, "Validation of the provided antiforgery token failed. The cookie token and the request token were swapped.")
	}
	if !bytes.Equal(ct.security, rt.security) {
		return dotnet.NewException(afValidationEx, "The antiforgery cookie token and request token do not match.")
	}
	user := ""
	var uid []byte
	if id := x.authenticatedIdentity(); id != nil {
		uid = x.User.claimUID()
		if uid == nil {
			if c := id.find(id.nameType); c != nil {
				user = c.value
			}
		}
	}
	eq := dotnet.EqualsIgnoreCase
	if hasPrefixFold(user, "http://") || hasPrefixFold(user, "https://") {
		eq = func(a, b string) bool { return a == b }
	}
	if !eq(rt.username, user) {
		return dotnet.NewException(afValidationEx, "The provided antiforgery token was meant for user \""+rt.username+"\", but the current user is \""+user+"\".")
	}
	if !bytes.Equal(rt.claimUID, uid) || (rt.claimUID == nil) != (uid == nil) {
		return dotnet.NewException(afValidationEx, "The provided antiforgery token was meant for a different claims-based user than the current user.")
	}
	return nil
}
