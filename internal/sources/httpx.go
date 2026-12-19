// Package sources holds the source adapters (qBittorrent, Plex, Jellyfin, Tautulli, Jellystat,
// Jellyglance), their HTTP plumbing, the fetch cache, the refresh coordinator and storage usage.
package sources

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// clientTimeout is HttpClient.Timeout's default, which still applies on top of the
// per-instance TimeoutSeconds (that one can be up to 600).
const clientTimeout = 100 * time.Second

// HTTPClientFactory is InstanceHttpClientFactory: one client that validates certificates
// and one that doesn't, picked by the instance's VerifySsl flag. Cookies are never stored.
type HTTPClientFactory struct {
	secure, insecure *http.Client
}

func NewHTTPClientFactory() *HTTPClientFactory {
	return &HTTPClientFactory{secure: newClient(false), insecure: newClient(true)}
}

func newClient(skipVerify bool) *http.Client {
	tr := &http.Transport{
		Proxy:       http.ProxyFromEnvironment,
		DialContext: dialCapture,
		DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialTLSCapture(ctx, network, addr, skipVerify)
		},
		DisableCompression:  true, // HttpClientHandler.AutomaticDecompression = None
		ForceAttemptHTTP2:   false,
		TLSNextProto:        map[string]func(string, *tls.Conn) http.RoundTripper{}, // HTTP/1.1 only
		MaxIdleConnsPerHost: 64,
		IdleConnTimeout:     time.Minute,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: skipVerify},
	}
	return &http.Client{Transport: tr, CheckRedirect: checkRedirect}
}

// checkRedirect follows SocketsHttpHandler's rules: up to 50 redirects, never from https to
// http, and the Authorization header is dropped on every hop (other headers are kept).
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > 50 {
		return http.ErrUseLastResponse
	}
	if via[0].URL.Scheme == "https" && req.URL.Scheme == "http" {
		return http.ErrUseLastResponse
	}
	h := via[0].Header.Clone()
	h.Del("Authorization")
	traceHeaders(req.Context(), h) // DiagnosticsHandler: a new child activity for each hop
	req.Header = h
	return nil
}

func (f *HTTPClientFactory) For(conn *domain.SourceConnectionInfo) *http.Client {
	if conn.VerifySSL {
		return f.secure
	}
	return f.insecure
}

// timeoutCtx is HttpTimeouts.Create: the parent plus max(1, seconds).
func timeoutCtx(parent context.Context, seconds int) (context.Context, context.CancelFunc) {
	if seconds < 1 {
		seconds = 1
	}
	return context.WithTimeout(parent, time.Duration(seconds)*time.Second)
}

// request is an HttpRequestMessage under construction.
type request struct {
	method  string
	uri     *dotnet.URI
	headers [][2]string
	body    []byte
	ctype   string
	chunked bool
}

// newRequest is new HttpRequestMessage(method, url): the URI is parsed (and may throw) here.
func newRequest(method, url string) (*request, error) {
	u, err := dotnet.NewRequestURI(url)
	if err != nil {
		return nil, err
	}
	return &request{method: method, uri: u}, nil
}

// add is request.Headers.Add for a header without a value parser.
func (r *request) add(name, value string) error {
	if strings.ContainsAny(value, "\r\n") {
		return dotnet.NewException("FormatException", "New-line characters are not allowed in header values.")
	}
	r.headers = append(r.headers, [2]string{name, value})
	return nil
}

// addCookie is request.Headers.Add("Cookie", value).
func (r *request) addCookie(value string) error {
	if strings.TrimSpace(value) == "" {
		return dotnet.NewException("FormatException", "The format of value '"+value+"' is invalid.")
	}
	return r.add("Cookie", value)
}

// tryAdd is TryAddWithoutValidation.
func (r *request) tryAdd(name, value string) { r.headers = append(r.headers, [2]string{name, value}) }

// form sets FormUrlEncodedContent.
func (r *request) form(pairs [][2]string) {
	var b strings.Builder
	for i, p := range pairs {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(formEncode(p[0]))
		b.WriteByte('=')
		b.WriteString(formEncode(p[1]))
	}
	r.body = []byte(b.String())
	r.ctype = "application/x-www-form-urlencoded"
}

func formEncode(s string) string {
	return strings.ReplaceAll(dotnet.EscapeDataString(s), "%20", "+")
}

// jsonBody sets JsonContent (serialized while sent, so chunked).
func (r *request) jsonBody(b []byte) {
	r.body = b
	r.ctype = "application/json; charset=utf-8"
	r.chunked = true
}

// response is a buffered HttpResponseMessage.
type response struct {
	status int
	reason string // the status line's reason phrase
	header http.Header
	body   []byte
}

// httpDoer is the client an adapter sends through.
type httpDoer = *http.Client

func (r *response) success() bool { return r.status >= 200 && r.status <= 299 }

// send is HttpClient.SendAsync with HttpCompletionOption.ResponseContentRead.
func send(ctx context.Context, client httpDoer, r *request) (*response, error) {
	if !r.uri.Absolute {
		return nil, dotnet.InvalidOperation("An invalid request URI was provided. Either the request URI must be an absolute URI or BaseAddress must be set.")
	}
	if r.uri.Scheme != "http" && r.uri.Scheme != "https" {
		return nil, dotnet.NewException("NotSupportedException", "The '"+r.uri.Scheme+"' scheme is not supported.")
	}
	for _, h := range r.headers {
		if !isASCII(h[1]) {
			return nil, httpRequestError("Request headers must contain only ASCII characters.", nil)
		}
	}
	host := r.uri.Host
	urlStr := r.uri.Scheme + "://" + host + r.uri.PortString() + r.uri.PathAndQuery
	cctx, cancel := context.WithTimeout(ctx, clientTimeout)
	defer cancel()
	var body io.Reader
	if r.body != nil {
		body = bytes.NewReader(r.body)
	}
	req, err := http.NewRequestWithContext(cctx, r.method, urlStr, body)
	if err != nil {
		return nil, httpRequestError("An error occurred while sending the request.", err)
	}
	req.Header["User-Agent"] = []string{""}
	if r.body != nil {
		req.Header.Set("Content-Type", r.ctype)
		if r.chunked {
			req.ContentLength = -1
			b := r.body
			req.Body = io.NopCloser(bytes.NewReader(b))
			req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b)), nil }
		}
	}
	for _, h := range r.headers {
		if domain.EqualsIgnoreCase(h[0], "User-Agent") {
			req.Header["User-Agent"] = nil
		}
		req.Header.Add(h[0], h[1])
	}
	traceHeaders(ctx, req.Header)
	port := r.uri.Port
	var conn *captureConn
	req = req.WithContext(httptrace.WithClientTrace(cctx, &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		if c, ok := info.Conn.(*captureConn); ok {
			c.arm()
			conn = c
		}
	}}))
	resp, err := client.Do(req)
	if err != nil {
		if conn != nil && strings.Contains(err.Error(), "malformed ") {
			if e := conn.headError(); e != nil {
				return nil, e
			}
		}
		return nil, mapSendError(ctx, cctx, err, hostForMessage(host), port, false)
	}
	defer resp.Body.Close()
	if conn != nil {
		if e := conn.headError(); e != nil {
			return nil, e
		}
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, mapSendError(ctx, cctx, err, hostForMessage(host), port, true)
	}
	reason := ""
	if _, after, ok := strings.Cut(resp.Status, " "); ok {
		reason = latin1(after)
	}
	return &response{status: resp.StatusCode, reason: reason, header: resp.Header, body: data}, nil
}

func hostForMessage(h string) string { return strings.TrimSuffix(strings.TrimPrefix(h, "["), "]") }

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func httpRequestError(msg string, inner error) error {
	return &dotnet.Exception{Type: "HttpRequestException", Message: msg, Inner: inner}
}

// mapSendError turns a Go transport error into the exception HttpClient would have thrown.
func mapSendError(parent, cctx context.Context, err error, host string, port int, readingBody bool) error {
	if parent.Err() != nil {
		return &dotnet.Exception{Type: "TaskCanceledException", Message: dotnet.OperationCanceledMsg}
	}
	if cctx.Err() != nil {
		return &dotnet.Exception{Type: "TaskCanceledException",
			Message: "The request was canceled due to the configured HttpClient.Timeout of 100 seconds elapsing."}
	}
	if readingBody {
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) {
			return httpRequestError("Error while copying content to a stream.", err)
		}
		return httpRequestError("Error while copying content to a stream.", err)
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		msg := "Name or service not known"
		if dnsErr.IsTemporary || dnsErr.IsTimeout {
			msg = "Resource temporarily unavailable"
		}
		return httpRequestError(msg+" ("+host+":"+strconv.Itoa(port)+")", err)
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		var errno syscall.Errno
		if errors.As(err, &errno) {
			return httpRequestError(socketMessage(errno)+" ("+host+":"+strconv.Itoa(port)+")", err)
		}
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return httpRequestError("Connection timed out ("+host+":"+strconv.Itoa(port)+")", err)
		}
	}
	var certErr *tls.CertificateVerificationError
	var recErr tls.RecordHeaderError
	var alertErr tls.AlertError
	if errors.As(err, &certErr) || errors.As(err, &recErr) || errors.As(err, &alertErr) ||
		strings.Contains(err.Error(), "tls: ") || strings.Contains(err.Error(), "x509: ") ||
		strings.Contains(err.Error(), "server gave HTTP response to HTTPS client") {
		return httpRequestError("The SSL connection could not be established, see inner exception.", err)
	}
	if s := err.Error(); strings.Contains(s, "malformed HTTP response") {
		line := s
		if i := strings.Index(s, "malformed HTTP response "); i >= 0 {
			line = s[i+len("malformed HTTP response "):]
			if q, e := strconv.Unquote(line); e == nil {
				line = q
			}
		}
		return httpRequestError("Received an invalid status line: '"+line+"'.", err)
	}
	return httpRequestError("An error occurred while sending the request.", err)
}

func socketMessage(e syscall.Errno) string {
	switch e {
	case syscall.ECONNREFUSED:
		return "Connection refused"
	case syscall.EHOSTUNREACH:
		return "No route to host"
	case syscall.ENETUNREACH:
		return "Network is unreachable"
	case syscall.ETIMEDOUT:
		return "Connection timed out"
	case syscall.ECONNRESET:
		return "Connection reset by peer"
	case syscall.EACCES:
		return "Permission denied"
	case syscall.EADDRNOTAVAIL:
		return "Cannot assign requested address"
	}
	return e.Error()
}

// ---- content reading ----

// contentCharset is Content-Type's charset parameter, or "" (also when the header doesn't parse).
func (r *response) contentCharset() (string, bool) {
	ct := r.header.Get("Content-Type")
	if ct == "" {
		return "", false
	}
	parts := strings.Split(ct, ";")
	mt := strings.TrimSpace(parts[0])
	slash := strings.IndexByte(mt, '/')
	if slash <= 0 || slash == len(mt)-1 || !isToken(mt[:slash]) || !isToken(mt[slash+1:]) {
		return "", false
	}
	charset := ""
	for _, p := range parts[1:] {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		name, val, _ := strings.Cut(p, "=")
		name = strings.TrimSpace(name)
		val = strings.TrimSpace(val)
		if !isToken(name) {
			return "", false
		}
		if domain.EqualsIgnoreCase(name, "charset") && charset == "" {
			if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
				val = val[1 : len(val)-1]
			}
			charset = val
		}
	}
	return charset, charset != ""
}

func isToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= ' ' || c >= 0x7F || strings.IndexByte("()<>@,;:\\\"/[]?={}", c) >= 0 {
			return false
		}
	}
	return true
}

// readString is HttpContent.ReadAsStringAsync.
func (r *response) readString() (string, error) {
	if charset, ok := r.contentCharset(); ok {
		enc, ok := dotnet.GetEncoding(charset)
		if !ok {
			return "", dotnet.InvalidOperation("The character set provided in ContentType is invalid. Cannot read content as string using an invalid character set.")
		}
		return enc.Decode(enc.StripPreamble(r.body)), nil
	}
	enc, n, _ := dotnet.DetectBOM(r.body)
	return enc.Decode(r.body[n:]), nil
}

// jsonBytes is the UTF-8 the JSON serializer sees in ReadFromJsonAsync: the raw body when the
// charset is absent or UTF-8, otherwise the body transcoded to UTF-8.
func (r *response) jsonBytes() ([]byte, error) {
	b := r.body
	if charset, ok := r.contentCharset(); ok {
		enc, ok := dotnet.GetEncoding(charset)
		if !ok {
			return nil, dotnet.InvalidOperation("The character set provided in ContentType is invalid.")
		}
		if enc != dotnet.EncUTF8 {
			b = []byte(enc.Decode(enc.StripPreamble(b)))
		}
	}
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		b = b[3:]
	}
	return b, nil
}

// ---- status codes ----

var statusNames = map[int]string{
	100: "Continue", 101: "SwitchingProtocols", 102: "Processing", 103: "EarlyHints",
	200: "OK", 201: "Created", 202: "Accepted", 203: "NonAuthoritativeInformation", 204: "NoContent",
	205: "ResetContent", 206: "PartialContent", 207: "MultiStatus", 208: "AlreadyReported", 226: "IMUsed",
	300: "MultipleChoices", 301: "MovedPermanently", 302: "Found", 303: "SeeOther", 304: "NotModified",
	305: "UseProxy", 306: "Unused", 307: "RedirectKeepVerb", 308: "PermanentRedirect",
	400: "BadRequest", 401: "Unauthorized", 402: "PaymentRequired", 403: "Forbidden", 404: "NotFound",
	405: "MethodNotAllowed", 406: "NotAcceptable", 407: "ProxyAuthenticationRequired", 408: "RequestTimeout",
	409: "Conflict", 410: "Gone", 411: "LengthRequired", 412: "PreconditionFailed", 413: "RequestEntityTooLarge",
	414: "RequestUriTooLong", 415: "UnsupportedMediaType", 416: "RequestedRangeNotSatisfiable",
	417: "ExpectationFailed", 421: "MisdirectedRequest", 422: "UnprocessableEntity", 423: "Locked",
	424: "FailedDependency", 426: "UpgradeRequired", 428: "PreconditionRequired", 429: "TooManyRequests",
	431: "RequestHeaderFieldsTooLarge", 451: "UnavailableForLegalReasons",
	500: "InternalServerError", 501: "NotImplemented", 502: "BadGateway", 503: "ServiceUnavailable",
	504: "GatewayTimeout", 505: "HttpVersionNotSupported", 506: "VariantAlsoNegotiates",
	507: "InsufficientStorage", 508: "LoopDetected", 510: "NotExtended", 511: "NetworkAuthenticationRequired",
}

// statusName is HttpStatusCode.ToString().
func statusName(code int) string {
	if n, ok := statusNames[code]; ok {
		return n
	}
	return strconv.Itoa(code)
}

// reasonPhrase is HttpResponseMessage.ReasonPhrase: the status line's text, or the standard
// description when the line had none.
func (r *response) reasonPhrase() string {
	if r.reason != "" {
		return r.reason
	}
	return http.StatusText(r.status)
}

// ensureSuccessStatusCode is HttpResponseMessage.EnsureSuccessStatusCode.
func (r *response) ensureSuccessStatusCode() error {
	if r.success() {
		return nil
	}
	return httpRequestError("Response status code does not indicate success: "+strconv.Itoa(r.status)+
		" ("+r.reasonPhrase()+").", nil)
}

// ensureSuccess is AdapterHttp.EnsureSuccessAsync.
func (r *response) ensureSuccess(service, hint string) error {
	if r.success() {
		return nil
	}
	snippet := ""
	if text, err := r.readString(); err == nil {
		snippet = truncUTF16(domain.Trim(text), 300)
	}
	if hint == "" && (r.status == 401 || r.status == 403) {
		hint = " Check the API key / token configured for this instance."
	}
	detail := ""
	if snippet != "" && !domain.EqualsIgnoreCase(snippet, statusName(r.status)) {
		detail = " " + snippet
	}
	return dotnet.InvalidOperation(service + " returned HTTP " + strconv.Itoa(r.status) + " " + statusName(r.status) + "." + detail + hint)
}

// truncUTF16 is s.Length <= n ? s : s[..n] in UTF-16 code units.
func truncUTF16(s string, n int) string {
	units := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if units+w > n {
			if units < n { // the cut splits a surrogate pair: the lone high surrogate becomes U+FFFD
				return s[:i] + "\uFFFD"
			}
			return s[:i]
		}
		units += w
	}
	return s
}

// captureConn records what the server sends after each arm() (one per request) up to the end
// of the final response head, so a malformed head can be judged, and reported, the way
// SocketsHttpHandler does.
type captureConn struct {
	net.Conn
	mu    sync.Mutex
	armed bool
	head  []byte
	done  bool
}

const maxCapturedHead = 1 << 17

func (c *captureConn) arm() {
	c.mu.Lock()
	c.armed, c.done, c.head = true, false, c.head[:0]
	c.mu.Unlock()
}

func (c *captureConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.mu.Lock()
		if c.armed && !c.done {
			c.head = append(c.head, p[:n]...)
			if _, complete := checkResponseHead(c.head); complete || len(c.head) >= maxCapturedHead {
				c.done = true
			}
		}
		c.mu.Unlock()
	}
	return n, err
}

// headError is the exception .NET would throw for the captured head, if any.
func (c *captureConn) headError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	err, _ := checkResponseHead(c.head)
	return err
}

// checkResponseHead walks status lines and header blocks (skipping 1xx interim responses) with
// HttpConnection's rules. It reports the first error, and whether the final head is complete.
func checkResponseHead(buf []byte) (error, bool) {
	for {
		nl := bytes.IndexByte(buf, '\n')
		if nl < 0 {
			return nil, false
		}
		line := buf[:nl]
		if n := len(line); n > 0 && line[n-1] == '\r' {
			line = line[:n-1]
		}
		if err := checkStatusLine(line); err != nil {
			return err, true
		}
		code := int(line[9]-'0')*100 + int(line[10]-'0')*10 + int(line[11]-'0')
		buf = buf[nl+1:]
		rest, err, complete := checkHeaders(buf)
		if err != nil || !complete {
			return err, complete
		}
		if code < 100 || code > 199 || code == 101 {
			return nil, true
		}
		buf = rest
	}
}

// checkHeaders is ParseHeadersCore plus AddResponseHeader's name checks.
func checkHeaders(buf []byte) (rest []byte, err error, complete bool) {
	for {
		idx := bytes.IndexAny(buf, ":\n")
		if idx < 0 {
			return nil, nil, false
		}
		if buf[idx] == '\n' {
			if idx == 0 || (idx == 1 && buf[0] == '\r') {
				return buf[idx+1:], nil, true
			}
			return nil, httpRequestError("Received an invalid header line: '"+asciiString(buf[:idx])+"'.", nil), true
		}
		if idx+1 >= len(buf) {
			return nil, nil, false
		}
		span := buf[idx+1:]
		var next int
		for {
			n3 := bytes.IndexByte(span, '\n')
			if n3 < 0 {
				return nil, nil, false
			}
			next = n3 + 1
			if next >= len(span) {
				return nil, nil, false
			}
			if b := span[next]; b != '\t' && b != ' ' {
				break
			}
			span = span[next+1:]
		}
		name := buf[:idx]
		for len(name) > 0 && name[len(name)-1] == ' ' {
			name = name[:len(name)-1]
		}
		if !isToken(string(name)) {
			return nil, httpRequestError("Received an invalid header name: '"+asciiString(name)+"'.", nil), true
		}
		buf = span[next:]
	}
}

func dialCapture(ctx context.Context, network, addr string) (net.Conn, error) {
	raw, err := (&net.Dialer{}).DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	return &captureConn{Conn: raw}, nil
}

func dialTLSCapture(ctx context.Context, network, addr string, skipVerify bool) (net.Conn, error) {
	raw, err := (&net.Dialer{}).DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	host, _, _ := net.SplitHostPort(addr)
	tc := tls.Client(raw, &tls.Config{ServerName: host, InsecureSkipVerify: skipVerify, NextProtos: []string{"http/1.1"}})
	if err := tc.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, err
	}
	return &captureConn{Conn: tc}, nil
}

// checkStatusLine is HttpConnection.ParseStatusLineCore's validation.
func checkStatusLine(line []byte) error {
	bad := func() error {
		return httpRequestError("Received an invalid status line: '"+asciiString(line)+"'.", nil)
	}
	if len(line) < 12 || line[8] != ' ' {
		return bad()
	}
	if !bytes.HasPrefix(line, []byte("HTTP/1.")) || !isDigit(line[7]) {
		return bad()
	}
	if !isDigit(line[9]) || !isDigit(line[10]) || !isDigit(line[11]) {
		return httpRequestError("Received an invalid status code: '"+asciiString(line[9:12])+"'.", nil)
	}
	if len(line) > 12 && line[12] != ' ' {
		return bad()
	}
	// The ReasonPhrase setter rejects a phrase with a line break unless it is the standard one.
	if len(line) > 13 && bytes.IndexByte(line[13:], '\r') >= 0 {
		return httpRequestError("Received status phrase could not be decoded with iso-8859-1: '"+asciiString(line[13:])+"'.", nil)
	}
	return nil
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// asciiString is Encoding.ASCII.GetString: bytes above 0x7F become '?'.
func asciiString(b []byte) string {
	out := make([]byte, len(b))
	for i, c := range b {
		if c >= 0x80 {
			c = '?'
		}
		out[i] = c
	}
	return string(out)
}

// latin1 decodes ISO-8859-1 bytes.
func latin1(s string) string {
	r := make([]rune, len(s))
	for i := 0; i < len(s); i++ {
		r[i] = rune(s[i])
	}
	return string(r)
}
