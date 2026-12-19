package web

import (
	"bytes"
	"context"
	crand "crypto/rand"
	hexpkg "encoding/hex"
	"github.com/jgarza9788/torrentruler/internal/sources"
	"io"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// Ctx is one request (HttpContext): the parsed request, the user, per-request features and the
// buffered response.
type Ctx struct {
	S   *Server
	W   http.ResponseWriter
	R   *http.Request
	Ctx context.Context

	// path is Request.Path (Kestrel-decoded, dot segments removed); originalPath survives the
	// exception handler's re-execution.
	path, originalPath string
	query              []kv // Request.Query, in order (keys compare OrdinalIgnoreCase)
	cookies            *requestCookies

	User *Principal

	// cookie authentication
	refreshTicket                 *ticket
	refreshIssued, refreshExpires time.Time
	signedIn, signedOut           bool

	af antiforgeryFeature
	td *TempData
	ms *ModelState
	fc *formContext

	form       []kv
	files      []formFile
	formLoaded bool
	formErr    error

	status         int
	body           bytes.Buffer
	suppressLength bool // no Content-Length (a HEAD or 304 the handler answered without a body)
	onStarting     []func()
	started        bool

	activity    *sources.Activity
	tdUnhandled bool

	// routing
	page      string // Razor page route value ("/Rules/Index"), "" for other endpoints
	routeVals map[string]string
}

func (x *Ctx) now() time.Time { return dotnet.UtcNow() }

// queryValues is Request.Query[key] (all values).
func (x *Ctx) queryValues(key string) []string {
	var out []string
	for _, p := range x.query {
		if dotnet.EqualsIgnoreCase(p.k, key) {
			out = append(out, p.v)
		}
	}
	return out
}

// queryFirst is Request.Query[key] as a string: values joined with ",".
func (x *Ctx) queryFirst(key string) string {
	return strings.Join(x.queryValues(key), ",")
}

func (x *Ctx) hasQuery(key string) bool { return len(x.queryValues(key)) > 0 }

// parseQuery is QueryHelpers.ParseQuery: '&'-separated, '+' as space, percent-decoded (invalid
// UTF-8 replaced), names without '=' get an empty value, empty names are dropped.
func parseQuery(raw string) []kv {
	var out []kv
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		name, val := part, ""
		if i := strings.IndexByte(part, '='); i >= 0 {
			name, val = part[:i], part[i+1:]
		}
		name = formDecode(name)
		if name == "" {
			continue
		}
		out = append(out, kv{name, formDecode(val)})
	}
	return out
}

// formDecode is Uri.UnescapeDataString(s.Replace('+', ' ')) as QueryHelpers/FormReader use it.
func formDecode(s string) string {
	return ValidUTF8(unescapeDataString(strings.ReplaceAll(s, "+", " ")))
}

// kestrelPath decodes the request target's path the way Kestrel does: percent-escapes decode
// (UTF-8; invalid sequences stay escaped) except %2F, and "." / ".." segments are removed.
func kestrelPath(escaped string) string {
	var b strings.Builder
	for i := 0; i < len(escaped); {
		if escaped[i] != '%' || i+2 >= len(escaped) || !isHex(escaped[i+1]) || !isHex(escaped[i+2]) {
			b.WriteByte(escaped[i])
			i++
			continue
		}
		// a run of escapes
		var raw []byte
		var src []string
		j := i
		for j+2 < len(escaped) && escaped[j] == '%' && isHex(escaped[j+1]) && isHex(escaped[j+2]) {
			v, _ := strconv.ParseUint(escaped[j+1:j+3], 16, 8)
			raw = append(raw, byte(v))
			src = append(src, escaped[j:j+3])
			j += 3
		}
		for k := 0; k < len(raw); {
			if raw[k] == '/' {
				b.WriteString(src[k])
				k++
				continue
			}
			n, ok := seqLen(string(raw), k)
			if !ok {
				b.WriteString(src[k])
				k++
				continue
			}
			b.Write(raw[k : k+n])
			k += n
		}
		i = j
	}
	return removeDotSegments(ValidUTF8(b.String()))
}

// removeDotSegments is Kestrel's PathNormalizer.
func removeDotSegments(p string) string {
	if !strings.Contains(p, "/.") {
		return p
	}
	segs := strings.Split(p, "/")
	var out []string
	for i, s := range segs {
		if i == 0 {
			out = append(out, s)
			continue
		}
		switch s {
		case ".":
			if i == len(segs)-1 {
				out = append(out, "")
			}
		case "..":
			if len(out) > 1 {
				out = out[:len(out)-1]
			}
			if i == len(segs)-1 {
				out = append(out, "")
			}
		default:
			out = append(out, s)
		}
	}
	r := strings.Join(out, "/")
	if r == "" {
		return "/"
	}
	return r
}

// ---- form ----

func (x *Ctx) hasFormContentType() bool {
	ct := x.R.Header.Get("Content-Type")
	if ct == "" {
		return false
	}
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		mt = strings.ToLower(strings.TrimSpace(strings.SplitN(ct, ";", 2)[0]))
	}
	return mt == "application/x-www-form-urlencoded" || mt == "multipart/form-data"
}

// loadForm is Request.ReadFormAsync.
func (x *Ctx) loadForm() error {
	if x.formLoaded {
		return x.formErr
	}
	x.formLoaded = true
	if !x.hasFormContentType() {
		return nil
	}
	ct := x.R.Header.Get("Content-Type")
	mt, params, _ := mime.ParseMediaType(ct)
	if mt == "multipart/form-data" {
		mr, err := x.R.MultipartReader()
		if err != nil {
			x.formErr = err
			return err
		}
		_ = params
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				x.formErr = err
				return err
			}
			data, err := io.ReadAll(p)
			if err != nil {
				x.formErr = err
				return err
			}
			if p.FileName() != "" {
				x.files = append(x.files, formFile{name: p.FormName(), fileName: p.FileName(), data: data})
				continue
			}
			x.form = append(x.form, kv{ValidUTF8(p.FormName()), ValidUTF8(string(data))})
		}
		return nil
	}
	body, err := io.ReadAll(x.R.Body)
	if err != nil {
		x.formErr = err
		return err
	}
	x.form = parseQuery(string(body))
	return nil
}

type formFile struct {
	name, fileName string
	data           []byte
}

// formValues is Request.Form[key].
func (x *Ctx) formValues(key string) []string {
	x.loadForm()
	var out []string
	for _, p := range x.form {
		if dotnet.EqualsIgnoreCase(p.k, key) {
			out = append(out, p.v)
		}
	}
	return out
}

func (x *Ctx) hasForm(key string) bool { return len(x.formValues(key)) > 0 }

// ---- response ----

func (x *Ctx) onStart(f func()) { x.onStarting = append(x.onStarting, f) }

// redirectTo is Response.Redirect(location) (302).
func (x *Ctx) redirectTo(location string) {
	x.status = 302
	x.W.Header().Set("Location", location)
}

func (x *Ctx) originalPathIs(p string) bool {
	return dotnet.EqualsIgnoreCase(x.originalPath, p)
}

// flush runs the OnStarting callbacks (last registered first) and writes the response.
func (x *Ctx) flush() {
	if x.started {
		return
	}
	for i := len(x.onStarting) - 1; i >= 0; i-- {
		x.onStarting[i]()
	}
	x.started = true
	h := x.W.Header()
	h.Set("Server", "Kestrel")
	if !x.suppressLength && x.R.Method != http.MethodHead && (x.body.Len() > 0 || x.status != 204 && x.status != 304) {
		h.Set("Content-Length", strconv.Itoa(x.body.Len()))
	}
	x.W.WriteHeader(x.status)
	if x.R.Method != http.MethodHead {
		x.W.Write(x.body.Bytes())
	}
}

// sortedHeaderNames is a stable order for tools that print headers.
func sortedHeaderNames(h http.Header) []string {
	var n []string
	for k := range h {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

var _ = url.Values{}

// traceIdentifier is Activity.Current.Id for the request: W3C "00-trace-span-flags", the trace
// id (and sampled flag) taken from a valid traceparent header.
// traceIdentifier is Activity.Current.Id: the request activity's id (W3C, or hierarchical when
// the incoming parent id isn't W3C-shaped).
func (x *Ctx) traceIdentifier() string {
	if x.activity == nil {
		x.activity = sources.NewRequestActivity(x.R.Header)
	}
	return x.activity.ID()
}

func randomHex(n int) string {
	b := make([]byte, n)
	for {
		crand.Read(b)
		for _, c := range b {
			if c != 0 {
				return hexpkg.EncodeToString(b)
			}
		}
	}
}
