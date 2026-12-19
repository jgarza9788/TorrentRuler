package dotnet

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// URI is the part of System.Uri this app needs: whether the string was absolute, and for
// http(s) the canonical pieces used to send a request.
type URI struct {
	Absolute bool
	Scheme   string // lower-case
	Host     string // Uri.Host: lower-case, IPv6 with brackets
	Port     int    // -1 when absent and no default
	UserInfo string
	// PathAndQuery is Uri.PathAndQuery, escaped as .NET sends it.
	PathAndQuery string
}

func uriFormat(msg string) *Exception {
	return NewException("UriFormatException", "Invalid URI: "+msg)
}

const (
	uriEmpty        = "The URI is empty."
	uriBadFormat    = "The format of the URI could not be determined."
	uriBadScheme    = "The URI scheme is not valid."
	uriBadHost      = "The hostname could not be parsed."
	uriBadPort      = "Invalid port specified."
	uriBadAuthority = "The Authority/Host could not be parsed."
)

func isUriLWS(c byte) bool { return c == ' ' || c == '\n' || c == '\r' || c == '\t' }

func trimUriLWS(s string) string {
	i, j := 0, len(s)
	for i < j && isUriLWS(s[i]) {
		i++
	}
	for j > i && isUriLWS(s[j-1]) {
		j--
	}
	return s[i:j]
}

func isAlpha(c byte) bool { return (c|0x20) >= 'a' && (c|0x20) <= 'z' }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// NewURI is new Uri(s) (UriKind.Absolute) on Unix.
func NewURI(s string) (*URI, error) {
	if s == "" {
		return nil, uriFormat(uriEmpty)
	}
	t := trimUriLWS(s)
	if t == "" {
		return nil, uriFormat(uriBadFormat)
	}
	if t[0] == '/' { // implicit file path on Unix
		if strings.HasPrefix(t, "//") || strings.HasPrefix(t, "/\\") {
			return parseUNC(t)
		}
		return &URI{Absolute: true, Scheme: "file", Port: -1, PathAndQuery: t}, nil
	}
	if strings.HasPrefix(t, "\\\\") {
		return parseUNC(t)
	}
	return parseAbsolute(t)
}

// NewRequestURI is how HttpRequestMessage(method, string) interprets its URI:
// UriKind.RelativeOrAbsolute.
func NewRequestURI(s string) (*URI, error) {
	t := trimUriLWS(s)
	if t == "" || t[0] == '/' {
		return &URI{Absolute: false}, nil
	}
	if strings.HasPrefix(t, "\\\\") {
		return parseUNC(t)
	}
	u, err := parseAbsolute(t)
	if err != nil {
		e := err.(*Exception)
		switch e.Message {
		case "Invalid URI: " + uriBadFormat, "Invalid URI: " + uriBadScheme, "Invalid URI: " + uriBadAuthority:
			return &URI{Absolute: false}, nil // a valid relative reference
		}
		return nil, err
	}
	return u, nil
}

func parseUNC(t string) (*URI, error) {
	rest := t[2:]
	end := strings.IndexAny(rest, "/\\")
	host := rest
	if end >= 0 {
		host = rest[:end]
	}
	if host == "" {
		return nil, uriFormat(uriBadHost)
	}
	return &URI{Absolute: true, Scheme: "file", Host: strings.ToLower(host), Port: -1}, nil
}

func parseAbsolute(t string) (*URI, error) {
	colon := -1
	for i := 0; i < len(t); i++ {
		c := t[i]
		if c == ':' {
			colon = i
			break
		}
		if c == '/' || c == '\\' || c == '?' || c == '#' {
			break
		}
	}
	if colon < 0 {
		return nil, uriFormat(uriBadFormat)
	}
	scheme := t[:colon]
	if colon == 1 && isAlpha(t[0]) && len(t) > 2 && (t[2] == '\\' || t[2] == '/') {
		return &URI{Absolute: true, Scheme: "file", Port: -1}, nil // DOS path
	}
	if scheme == "" || !isAlpha(scheme[0]) {
		return nil, uriFormat(uriBadScheme)
	}
	for i := 1; i < len(scheme); i++ {
		c := scheme[i]
		if !(isAlpha(c) || isDigit(c) || c == '+' || c == '-' || c == '.') {
			return nil, uriFormat(uriBadScheme)
		}
	}
	scheme = strings.ToLower(scheme)
	rest := t[colon+1:]
	if scheme != "http" && scheme != "https" {
		u := &URI{Absolute: true, Scheme: scheme, Port: -1}
		if strings.HasPrefix(rest, "//") {
			a := rest[2:]
			if i := strings.IndexAny(a, "/?#"); i >= 0 {
				a = a[:i]
			}
			if i := strings.LastIndexByte(a, '@'); i >= 0 {
				a = a[i+1:]
			}
			if !strings.HasPrefix(a, "[") {
				if i := strings.IndexByte(a, ':'); i >= 0 {
					a = a[:i]
				}
			} else if i := strings.IndexByte(a, ']'); i >= 0 {
				a = a[:i+1]
			}
			u.Host = strings.ToLower(a)
		}
		return u, nil
	}
	defPort := 80
	if scheme == "https" {
		defPort = 443
	}
	// Leading slashes (either kind) introduce the authority.
	n := 0
	for n < len(rest) && (rest[n] == '/' || rest[n] == '\\') {
		n++
	}
	if n < 2 {
		return nil, uriFormat(uriBadAuthority)
	}
	if n > 2 {
		return nil, uriFormat(uriBadHost)
	}
	rest = rest[n:]
	end := len(rest)
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if c == '/' || c == '?' || c == '#' {
			end = i
			break
		}
	}
	authority, tail := rest[:end], rest[end:]
	u := &URI{Absolute: true, Scheme: scheme, Port: defPort}
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		u.UserInfo = authority[:at]
		authority = authority[at+1:]
	}
	hostPart, portPart, hasPort := authority, "", false
	if strings.HasPrefix(authority, "[") {
		close := strings.IndexByte(authority, ']')
		if close < 0 {
			return nil, uriFormat(uriBadHost)
		}
		hostPart = authority[:close+1]
		after := authority[close+1:]
		if after != "" {
			if after[0] != ':' {
				tail = "/" + after + tail
			} else {
				portPart, hasPort = after[1:], true
			}
		}
		if !validIPv6(hostPart[1 : len(hostPart)-1]) {
			return nil, uriFormat(uriBadHost)
		}
	} else {
		if i := strings.IndexByte(authority, ':'); i >= 0 {
			hostPart, portPart, hasPort = authority[:i], authority[i+1:], true
		}
		if !validRegName(hostPart) {
			return nil, uriFormat(uriBadHost)
		}
	}
	if hasPort && portPart != "" {
		p := 0
		for i := 0; i < len(portPart); i++ {
			if !isDigit(portPart[i]) {
				return nil, uriFormat(uriBadPort)
			}
			p = p*10 + int(portPart[i]-'0')
			if p > 65535 {
				return nil, uriFormat(uriBadPort)
			}
		}
		u.Port = p
	}
	if i := strings.IndexByte(hostPart, '%'); i >= 0 && strings.HasPrefix(hostPart, "[") {
		hostPart = hostPart[:i] + "]" // Uri.Host drops an IPv6 scope id
	}
	if v4, ok := parseLegacyIPv4(hostPart); ok {
		hostPart = v4
	}
	u.Host = strings.ToLower(hostPart)
	u.PathAndQuery = canonicalPathQuery(tail)
	return u, nil
}

func validIPv6(s string) bool {
	if s == "" {
		return false
	}
	if i := strings.IndexByte(s, '%'); i >= 0 {
		s = s[:i]
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(isDigit(c) || (c|0x20) >= 'a' && (c|0x20) <= 'f' || c == ':' || c == '.') {
			return false
		}
	}
	return strings.Contains(s, ":")
}

func validRegName(h string) bool {
	if h == "" {
		return false
	}
	labels := strings.Split(h, ".")
	for i, l := range labels {
		if l == "" && i != len(labels)-1 {
			return false
		}
	}
	for i := 0; i < len(h); {
		r, size := utf8.DecodeRuneInString(h[i:])
		i += size
		if r < 0x80 {
			c := byte(r)
			if isAlpha(c) || isDigit(c) || c == '-' || c == '.' || c == '_' {
				continue
			}
			return false
		}
		if r == utf8.RuneError && size == 1 {
			return false
		}
	}
	return true
}

const hexUpperChars = "0123456789ABCDEF"

func isHexDigit(c byte) bool {
	return isDigit(c) || (c|0x20) >= 'a' && (c|0x20) <= 'f'
}

func isUnreserved(c byte) bool {
	return isAlpha(c) || isDigit(c) || c == '-' || c == '.' || c == '_' || c == '~'
}

// canonicalPathQuery escapes and normalizes "/path?query#fragment" the way Uri.PathAndQuery
// reads (fragment dropped, dot segments removed, backslashes in the path made slashes).
func canonicalPathQuery(tail string) string {
	if i := strings.IndexByte(tail, '#'); i >= 0 {
		tail = tail[:i]
	}
	path, query := tail, ""
	if i := strings.IndexByte(tail, '?'); i >= 0 {
		path, query = tail[:i], tail[i:]
	}
	path = strings.ReplaceAll(path, "\\", "/")
	if path == "" {
		path = "/"
	}
	path = removeDotSegments(escapeURIPart(path))
	return path + escapeURIPart(query)
}

func escapeURIPart(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '%':
			if i+2 < len(s) && isHexDigit(s[i+1]) && isHexDigit(s[i+2]) {
				v := hexVal(s[i+1])<<4 | hexVal(s[i+2])
				if isUnreserved(v) {
					b.WriteByte(v)
				} else {
					b.WriteByte('%')
					b.WriteByte(upperHex(s[i+1]))
					b.WriteByte(upperHex(s[i+2]))
				}
				i += 2
			} else {
				b.WriteString("%25")
			}
		case c <= ' ' || c >= 0x7F || c == '"' || c == '<' || c == '>' || c == '^' || c == '`' || c == '{' || c == '|' || c == '}':
			b.WriteByte('%')
			b.WriteByte(hexUpperChars[c>>4])
			b.WriteByte(hexUpperChars[c&0xF])
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func hexVal(c byte) byte {
	switch {
	case isDigit(c):
		return c - '0'
	default:
		return (c | 0x20) - 'a' + 10
	}
}

func upperHex(c byte) byte {
	if c >= 'a' && c <= 'f' {
		return c - 32
	}
	return c
}

func removeDotSegments(p string) string {
	if !strings.Contains(p, ".") {
		return p
	}
	segs := strings.Split(p, "/")
	out := make([]string, 0, len(segs))
	for i, s := range segs {
		last := i == len(segs)-1
		switch s {
		case ".":
			if last {
				out = append(out, "")
			}
		case "..":
			if len(out) > 1 {
				out = out[:len(out)-1]
			}
			if last {
				out = append(out, "")
			}
		default:
			out = append(out, s)
		}
	}
	r := strings.Join(out, "/")
	if !strings.HasPrefix(r, "/") {
		r = "/" + r
	}
	return r
}

// EscapeDataString is Uri.EscapeDataString: everything but RFC 3986 unreserved characters is
// percent-encoded (upper-case hex) as UTF-8; an unpaired surrogate is encoded as U+FFFD.
func EscapeDataString(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isUnreserved(c) {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexUpperChars[c>>4])
		b.WriteByte(hexUpperChars[c&0xF])
	}
	return b.String()
}

// PortString is the authority port suffix for a request (empty for the scheme's default).
func (u *URI) PortString() string {
	if (u.Scheme == "http" && u.Port == 80) || (u.Scheme == "https" && u.Port == 443) || u.Port < 0 {
		return ""
	}
	return ":" + strconv.Itoa(u.Port)
}

// parseLegacyIPv4 accepts the inet_aton forms .NET's Uri canonicalizes: one to four parts,
// each decimal, octal (leading 0) or hex (0x), the last filling the remaining bytes.
func parseLegacyIPv4(h string) (string, bool) {
	if h == "" {
		return "", false
	}
	parts := strings.Split(h, ".")
	if len(parts) > 4 {
		return "", false
	}
	vals := make([]uint64, len(parts))
	for i, p := range parts {
		if p == "" {
			return "", false
		}
		base := uint64(10)
		digits := p
		if len(p) > 1 && p[0] == '0' && (p[1] == 'x' || p[1] == 'X') {
			base, digits = 16, p[2:]
			if digits == "" {
				return "", false
			}
		} else if len(p) > 1 && p[0] == '0' {
			base, digits = 8, p[1:]
		}
		var v uint64
		for j := 0; j < len(digits); j++ {
			c := digits[j]
			var d uint64
			switch {
			case isDigit(c):
				d = uint64(c - '0')
			case base == 16 && (c|0x20) >= 'a' && (c|0x20) <= 'f':
				d = uint64((c|0x20)-'a') + 10
			default:
				return "", false
			}
			if d >= base {
				return "", false
			}
			v = v*base + d
			if v > 0xFFFFFFFF {
				return "", false
			}
		}
		vals[i] = v
	}
	var addr uint64
	n := len(vals)
	for i := 0; i < n-1; i++ {
		if vals[i] > 0xFF {
			return "", false
		}
		addr |= vals[i] << (8 * uint(3-i))
	}
	last := vals[n-1]
	if last >= uint64(1)<<(8*uint(5-n)) {
		return "", false
	}
	addr |= last
	return strconv.Itoa(int(addr>>24)) + "." + strconv.Itoa(int(addr>>16&0xFF)) + "." +
		strconv.Itoa(int(addr>>8&0xFF)) + "." + strconv.Itoa(int(addr&0xFF)), true
}
