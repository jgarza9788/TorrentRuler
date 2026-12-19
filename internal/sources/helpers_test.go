package sources

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/jgarza9788/torrentruler/internal/domain"
)

// fakeReq is the request a fake server saw.
type fakeReq struct {
	Method, Path, Query, Body string
	Header                    http.Header
}

// reply is a fake response: status (0 = 200), body, extra headers.
type reply struct {
	Status  int
	Body    string
	Headers map[string]string
}

func jsonReply(body string) reply {
	return reply{Body: body, Headers: map[string]string{"Content-Type": "application/json; charset=utf-8"}}
}

// fakeServer stands in for TestHelpers' FakeHttpMessageHandler: a local server that answers
// each request with respond. It returns the base URL.
func fakeServer(t *testing.T, respond func(fakeReq) reply) string {
	t.Helper()
	var mu sync.Mutex // C#'s handlers ran one at a time per call site; keep captures race-free
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		rep := respond(fakeReq{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(b), Header: r.Header})
		mu.Unlock()
		for k, v := range rep.Headers {
			w.Header().Set(k, v)
		}
		if rep.Status == 0 {
			rep.Status = http.StatusOK
		}
		w.WriteHeader(rep.Status)
		io.WriteString(w, rep.Body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// deadURL is an address nothing listens on.
func deadURL(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return "http://" + addr
}

func conn(id int, name string, typ domain.SourceType, base string) *domain.SourceConnectionInfo {
	return &domain.SourceConnectionInfo{InstanceID: id, InstanceName: name, SourceType: typ, BaseURL: base, TimeoutSeconds: 5, VerifySSL: true}
}

func withKey(c *domain.SourceConnectionInfo, key string) *domain.SourceConnectionInfo {
	c.APIKey = &key
	return c
}

func withLogin(c *domain.SourceConnectionInfo, user, pass string) *domain.SourceConnectionInfo {
	c.Username, c.Password = &user, &pass
	return c
}

func hasCookie(r fakeReq, want string) bool {
	for _, v := range r.Header.Values("Cookie") {
		for _, c := range splitCookies(v) {
			if c == want {
				return true
			}
		}
	}
	return false
}

func splitCookies(v string) []string {
	var out []string
	for _, c := range (&http.Request{Header: http.Header{"Cookie": {v}}}).Cookies() {
		out = append(out, c.Name+"="+c.Value)
	}
	return out
}

func str(p *string) string { return domain.Str(p) }
