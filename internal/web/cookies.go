package web

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// ---- request cookies (RequestCookieCollection / CookieHeaderParserShared) ----

// requestCookies is the parsed Cookie header: names compare OrdinalIgnoreCase and a later
// cookie of the same name replaces an earlier one.
type requestCookies struct {
	vals map[string]string // key: upper-cased name
}

func (c *requestCookies) get(name string) (string, bool) {
	v, ok := c.vals[upperInv(name)]
	return v, ok
}

func (c *requestCookies) value(name string) string {
	v, _ := c.get(name)
	return v
}

func isCookieValueChar(c byte) bool {
	// "!#$%&'()*+-./0-9:<=>?@A-Z[]^_`a-z{|}~"
	if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
		return true
	}
	return strings.IndexByte("!#$%&'()*+-./:<=>?@[]^_`{|}~", c) >= 0
}

func isTokenChar(c byte) bool {
	if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
		return true
	}
	return strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0
}

// whitespaceLength is HttpRuleParser.GetWhitespaceLength: SP/HT, and CRLF followed by SP/HT.
func whitespaceLength(s string, i int) int {
	start := i
	for i < len(s) {
		c := s[i]
		if c == ' ' || c == '\t' {
			i++
			continue
		}
		if c == '\r' && i+2 < len(s) && s[i+1] == '\n' && (s[i+2] == ' ' || s[i+2] == '\t') {
			i += 3
			continue
		}
		break
	}
	return i - start
}

func nextNonEmpty(s string, i int) (int, bool) {
	n := i + whitespaceLength(s, i)
	if n == len(s) || s[n] != ';' {
		return n, false
	}
	n++
	n += whitespaceLength(s, n)
	for n < len(s) && s[n] == ';' {
		n++
		n += whitespaceLength(s, n)
	}
	return n, true
}

func parseCookies(headers []string) *requestCookies {
	c := &requestCookies{vals: map[string]string{}}
	for _, h := range headers {
		h = ValidUTF8(h)
		i := 0
		for h != "" && i < len(h) {
			name, val, ok := parseOneCookie(h, &i)
			if ok {
				if name != "" && val != "" {
					c.vals[upperInv(name)] = unescapeDataString(val)
				}
			} else {
				i++
			}
		}
	}
	return c
}

// parseOneCookie is CookieHeaderParserShared.TryParseValue (supportsMultipleValues: true).
func parseOneCookie(s string, index *int) (string, string, bool) {
	if *index == len(s) {
		return "", "", true
	}
	off, _ := nextNonEmpty(s, *index)
	if off == len(s) {
		*index = off
		return "", "", true
	}
	skipToSemicolon := func(from int) {
		if n := strings.IndexByte(s[from:], ';'); n >= 0 && from+n > 0 {
			*index = from + n
		} else {
			*index = len(s)
		}
	}
	// TryGetCookieLength
	t := off
	for t < len(s) && isTokenChar(s[t]) {
		t++
	}
	if t == off || t >= len(s) || s[t] != '=' {
		skipToSemicolon(off)
		return "", "", false
	}
	name := s[off:t]
	off = t + 1
	vstart := off
	if off < len(s) {
		quoted := s[off] == '"'
		if quoted {
			off++
		}
		for off < len(s) && isCookieValueChar(s[off]) {
			off++
		}
		if quoted {
			if off == len(s) || s[off] != '"' {
				off = vstart // StringSegment.Empty, offset left after the value chars
				goto empty
			}
			off++
		}
	}
	{
		val := s[vstart:off]
		n, sep := nextNonEmpty(s, off)
		if !sep && n < len(s) {
			skipToSemicolon(n)
			return "", "", false
		}
		*index = n
		return name, val, true
	}
empty:
	// An unterminated quoted value parses as empty; the scan resumes where the value chars ended.
	{
		e := vstart + 1
		for e < len(s) && isCookieValueChar(s[e]) {
			e++
		}
		n, sep := nextNonEmpty(s, e)
		if !sep && n < len(s) {
			skipToSemicolon(n)
			return "", "", false
		}
		*index = n
		return name, "", true
	}
}

// unescapeDataString is Uri.UnescapeDataString: %XX runs decode as UTF-8; bytes that don't form
// a valid sequence stay escaped as written.
func unescapeDataString(s string) string {
	if strings.IndexByte(s, '%') < 0 {
		return s
	}
	var b strings.Builder
	i := 0
	for i < len(s) {
		if s[i] != '%' || i+2 >= len(s) || !isHex(s[i+1]) || !isHex(s[i+2]) {
			b.WriteByte(s[i])
			i++
			continue
		}
		// collect the run of escaped bytes
		var raw []byte
		var src []string
		j := i
		for j+2 < len(s) && s[j] == '%' && isHex(s[j+1]) && isHex(s[j+2]) {
			v, _ := strconv.ParseUint(s[j+1:j+3], 16, 8)
			raw = append(raw, byte(v))
			src = append(src, s[j:j+3])
			j += 3
		}
		for k := 0; k < len(raw); {
			r, n := utf8.DecodeRune(raw[k:])
			if r == utf8.RuneError && n <= 1 {
				b.WriteString(src[k])
				k++
				continue
			}
			b.WriteString(string(raw[k : k+n]))
			k += n
		}
		i = j
	}
	return b.String()
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// ---- response cookies (ResponseCookies / SetCookieHeaderValue) ----

type sameSite int

const (
	sameSiteUnspecified sameSite = iota
	sameSiteLax
	sameSiteStrict
)

// cookieOptions is CookieOptions as the app's cookie builders produce them.
type cookieOptions struct {
	path     string
	secure   bool
	sameSite sameSite
	httpOnly bool
	expires  *time.Time
}

// rfc1123 is DateTimeOffset.ToString("r") for a UTC instant.
func rfc1123(t time.Time) string {
	return t.UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT")
}

// setCookieString is SetCookieHeaderValue.ToString().
func setCookieString(name, value string, o cookieOptions) string {
	var b strings.Builder
	b.WriteString(name)
	b.WriteByte('=')
	b.WriteString(value)
	if o.expires != nil {
		b.WriteString("; expires=")
		b.WriteString(rfc1123(*o.expires))
	}
	if o.path != "" {
		b.WriteString("; path=")
		b.WriteString(o.path)
	}
	if o.secure {
		b.WriteString("; secure")
	}
	switch o.sameSite {
	case sameSiteLax:
		b.WriteString("; samesite=lax")
	case sameSiteStrict:
		b.WriteString("; samesite=strict")
	}
	if o.httpOnly {
		b.WriteString("; httponly")
	}
	return b.String()
}

// appendCookie is IResponseCookies.Append: the value is Uri.EscapeDataString'd.
func (x *Ctx) appendCookie(name, value string, o cookieOptions) {
	x.W.Header().Add("Set-Cookie", setCookieString(name, dotnet.EscapeDataString(value), o))
}

var unixEpoch = time.Unix(0, 0).UTC()

// ---- ChunkingCookieManager ----

const chunkSize = 4050

func parseChunksCount(v string) int {
	if !strings.HasPrefix(v, "chunks-") {
		return 0
	}
	n := v[len("chunks-"):]
	if n == "" {
		return 0
	}
	for i := 0; i < len(n); i++ {
		if n[i] < '0' || n[i] > '9' {
			return 0
		}
	}
	c, err := strconv.ParseInt(n, 10, 32)
	if err != nil {
		return 0
	}
	return int(c)
}

// getChunkedCookie is ChunkingCookieManager.GetRequestCookie.
func (x *Ctx) getChunkedCookie(key string) (string, bool) {
	v, ok := x.cookies.get(key)
	n := parseChunksCount(v)
	if n > 0 {
		var b strings.Builder
		for i := 1; i <= n; i++ {
			part := x.cookies.value(key + "C" + strconv.Itoa(i))
			if part == "" {
				return v, true
			}
			b.WriteString(part)
		}
		return b.String(), true
	}
	return v, ok
}

// appendChunkedCookie is ChunkingCookieManager.AppendResponseCookie.
func (x *Ctx) appendChunkedCookie(key, value string, o cookieOptions) {
	if value == "" {
		x.appendCookie(key, "", o)
		return
	}
	templateLen := len(setCookieString(key, "", o))
	existing := parseChunksCount(x.cookies.value(key))
	if chunkSize > templateLen+len(value) {
		if existing > 0 {
			x.deleteChunks(o, key, 1, existing)
		}
		x.appendCookie(key, value, o)
		return
	}
	per := chunkSize - templateLen - 3
	count := (len(value) + per - 1) / per
	if existing > count {
		x.deleteChunks(o, key, count+1, existing)
	}
	x.appendCookie(key, "chunks-"+strconv.Itoa(count), o)
	off := 0
	for i := 1; i <= count; i++ {
		n := min(per, len(value)-off)
		x.appendCookie(key+"C"+strconv.Itoa(i), value[off:off+n], o)
		off += n
	}
}

func (x *Ctx) deleteChunks(o cookieOptions, key string, from, to int) {
	d := o
	d.expires = &unixEpoch
	for i := from; i <= to; i++ {
		k := key + "C" + strconv.Itoa(i)
		if x.cookies.value(k) == "" {
			break
		}
		x.appendCookie(k, "", d)
	}
}

// deleteChunkedCookie is ChunkingCookieManager.DeleteCookie: earlier Set-Cookie headers for the
// key (and its chunks) on the same path are dropped, then expired cookies are appended.
func (x *Ctx) deleteChunkedCookie(key string, o cookieOptions) {
	keys := []string{key + "="}
	n := parseChunksCount(x.cookies.value(key))
	if n > 0 {
		for i := 1; i <= n+1; i++ {
			k := key + "C" + strconv.Itoa(i)
			if x.cookies.value(k) == "" {
				n = i - 1
				break
			}
			keys = append(keys, k+"=")
		}
	}
	h := x.W.Header()
	if existing := h.Values("Set-Cookie"); len(existing) > 0 {
		var kept []string
		for _, v := range existing {
			match := false
			for _, k := range keys {
				if hasPrefixFold(v, k) {
					match = true
					break
				}
			}
			if match && o.path != "" && !containsFold(v, "path="+o.path) {
				match = false
			}
			if !match {
				kept = append(kept, v)
			}
		}
		h.Del("Set-Cookie")
		for _, v := range kept {
			h.Add("Set-Cookie", v)
		}
	}
	d := o
	d.expires = &unixEpoch
	x.appendCookie(key, "", d)
	for i := 1; i <= n; i++ {
		x.appendCookie(key+"C"+strconv.Itoa(i), "", d)
	}
}

func hasPrefixFold(s, p string) bool {
	return len(s) >= len(p) && dotnet.EqualsIgnoreCase(s[:len(p)], p)
}

func containsFold(s, sub string) bool {
	return strings.Contains(upperInv(s), upperInv(sub))
}
