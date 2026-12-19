package web

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jgarza9788/torrentruler/internal/dataprotect"
	"github.com/jgarza9788/torrentruler/internal/store"
)

// app is a real server on a fresh database, driven over HTTP the way a browser would.
type app struct {
	t      *testing.T
	srv    *Server
	st     *store.Store
	base   string
	client *http.Client
}

func newApp(t *testing.T) *app {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "torrentruler.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	dp := dataprotect.New(filepath.Join(dir, "keys"))
	if err := dp.EnsureKey(); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(st, dp, NewServices(st, dp))
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	jar, _ := cookiejar.New(nil)
	a := &app{t: t, srv: srv, st: st, base: hs.URL, client: &http.Client{Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	return a
}

// signedIn completes first-run setup, which signs the new admin in.
func signedIn(t *testing.T) *app {
	a := newApp(t)
	res, _ := a.post("/Setup", url.Values{"Input.Username": {"admin"}, "Input.Password": {"password123"}, "Input.ConfirmPassword": {"password123"}})
	if res.StatusCode != 302 {
		t.Fatalf("setup: %d", res.StatusCode)
	}
	return a
}

func (a *app) do(req *http.Request) (*http.Response, string) {
	a.t.Helper()
	res, err := a.client.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func (a *app) get(path string) (*http.Response, string) {
	a.t.Helper()
	req, _ := http.NewRequest("GET", a.base+path, nil)
	return a.do(req)
}

var tokenRE = regexp.MustCompile(`name="__RequestVerificationToken" type="hidden" value="([^"]+)"`)

// token fetches an antiforgery token the way a form on page would carry it.
func (a *app) token(page string) string {
	a.t.Helper()
	_, body := a.get(page)
	m := tokenRE.FindStringSubmatch(body)
	if m == nil {
		a.t.Fatalf("no antiforgery token on %s", page)
	}
	return m[1]
}

// post submits form to path with a token from the page the path's form lives on.
func (a *app) post(path string, form url.Values) (*http.Response, string) {
	a.t.Helper()
	page := path
	if i := strings.IndexByte(page, '?'); i >= 0 {
		page = page[:i]
	}
	if form == nil {
		form = url.Values{}
	}
	form.Set("__RequestVerificationToken", a.token(page))
	req, _ := http.NewRequest("POST", a.base+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return a.do(req)
}

// toasts are the toasts waiting in the TempData cookie (Toasts.Peek).
func (a *app) toasts() []toast {
	a.t.Helper()
	u, _ := url.Parse(a.base)
	chunks := map[string]string{}
	var whole string
	for _, c := range a.client.Jar.Cookies(u) {
		if c.Name == tempDataCookie {
			whole = c.Value
		} else if strings.HasPrefix(c.Name, tempDataCookie+"C") {
			chunks[strings.TrimPrefix(c.Name, tempDataCookie+"C")] = c.Value
		}
	}
	if whole == "" {
		return nil
	}
	if strings.HasPrefix(whole, "chunks-") {
		n, _ := strconv.Atoi(strings.TrimPrefix(whole, "chunks-"))
		whole = ""
		for i := 1; i <= n; i++ {
			whole += chunks[strconv.Itoa(i)]
		}
	}
	entries, err := a.srv.unprotectTempData(whole)
	if err != nil {
		a.t.Fatal(err)
	}
	for _, e := range entries {
		if e.key == toastsKey && e.str != nil {
			return parseToasts(*e.str)
		}
	}
	return nil
}

func (a *app) lastToast() string {
	a.t.Helper()
	ts := a.toasts()
	if len(ts) == 0 {
		return ""
	}
	return ts[len(ts)-1].message
}
