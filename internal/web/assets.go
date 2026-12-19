package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"io/fs"
	"math"
	"math/big"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/brotli"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

//go:embed all:wwwroot
var wwwroot embed.FS

// MapStaticAssets: every file under wwwroot is served at its path and at a fingerprinted path,
// with gzip and brotli variants negotiated through Accept-Encoding.

type asset struct {
	path        string // "css/site.css"
	fpPath      string // "css/site.fckwr2kwbc.css"
	contentType string
	data        []byte
	etag        string // "\"base64 sha256\""
	integrity   string // "sha256-..."
	compress    bool

	once     sync.Once
	variants [2]*assetVariant // gzip, br
}

type assetVariant struct {
	encoding string
	data     []byte
	etag     string
	quality  float64
}

// assetEndpoint is one matched route: an asset, whether it was the fingerprinted path, and the
// forced encoding for a ".gz"/".br" route ("" = negotiate).
type assetEndpoint struct {
	a           *asset
	fingerprint bool
	forced      string
}

type assetSet struct {
	byRoute      map[string]*assetEndpoint // upper-cased route
	byPath       map[string]*asset         // exact path, for ~/ URLs
	lastModified time.Time
}

func loadAssets() (*assetSet, error) {
	s := &assetSet{byRoute: map[string]*assetEndpoint{}, byPath: map[string]*asset{}}
	s.lastModified = buildTime()
	err := fs.WalkDir(wwwroot, "wwwroot", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := wwwroot.ReadFile(p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, "wwwroot/")
		sum := sha256.Sum256(data)
		b64 := base64.StdEncoding.EncodeToString(sum[:])
		ct := assetContentType(rel)
		a := &asset{
			path: rel, fpPath: fingerprintPath(rel, fingerprint(sum[:])), contentType: ct, data: data,
			etag: `"` + b64 + `"`, integrity: "sha256-" + b64,
		}
		ext := strings.ToLower(path.Ext(rel))
		a.compress = ext != ".woff" && ext != ".woff2" && ct != "application/octet-stream"
		s.byPath[rel] = a
		s.byRoute[upperInv(rel)] = &assetEndpoint{a: a}
		s.byRoute[upperInv(a.fpPath)] = &assetEndpoint{a: a, fingerprint: true}
		if a.compress {
			for _, enc := range []string{"gz", "br"} {
				s.byRoute[upperInv(rel+"."+enc)] = &assetEndpoint{a: a, forced: enc}
				s.byRoute[upperInv(a.fpPath+"."+enc)] = &assetEndpoint{a: a, fingerprint: true, forced: enc}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	go func() { // compress in the background so startup doesn't wait
		for _, a := range s.byPath {
			a.ensureVariants()
		}
	}()
	return s, nil
}

// buildTime stands in for the files' modification times, which an embedded file system lacks:
// the executable's own modification time, to the second.
func buildTime() time.Time {
	if exe, err := os.Executable(); err == nil {
		if fi, err := os.Stat(exe); err == nil {
			return fi.ModTime().UTC().Truncate(time.Second)
		}
	}
	return time.Now().UTC().Truncate(time.Second)
}

func (a *asset) ensureVariants() {
	a.once.Do(func() {
		if !a.compress {
			return
		}
		var gz bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
		zw.Write(a.data)
		zw.Close()
		var br bytes.Buffer
		bw := brotli.NewWriterLevel(&br, brotli.BestCompression)
		bw.Write(a.data)
		bw.Close()
		mk := func(enc string, d []byte) *assetVariant {
			sum := sha256.Sum256(d)
			// The build writes the quality as 1/(length+1) formatted "0.############".
			q, _ := strconv.ParseFloat(strconv.FormatFloat(1/float64(len(d)+1), 'f', 12, 64), 64)
			return &assetVariant{encoding: enc, data: d, etag: `"` + base64.StdEncoding.EncodeToString(sum[:]) + `"`, quality: q}
		}
		a.variants[0] = mk("gzip", gz.Bytes())
		a.variants[1] = mk("br", br.Bytes())
	})
}

// fingerprint is the static web assets build's base-36 hash: the first 9 bytes of the SHA-256 as
// a little-endian two's-complement BigInteger, absolute value, ten digits, least significant first.
func fingerprint(sum []byte) string {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	le := sum[:9]
	be := make([]byte, 9)
	for i := range le {
		be[i] = le[8-i]
	}
	n := new(big.Int).SetBytes(be)
	if le[8]&0x80 != 0 { // negative: n - 2^72
		n.Sub(n, new(big.Int).Lsh(big.NewInt(1), 72))
		n.Neg(n)
	}
	out := make([]byte, 10)
	m := new(big.Int)
	b36 := big.NewInt(36)
	for i := 0; i < 10; i++ {
		n.DivMod(n, b36, m)
		out[i] = digits[m.Int64()]
	}
	return string(out)
}

// fingerprintPath inserts the fingerprint before the last extension of the file name.
func fingerprintPath(p, fp string) string {
	dir, file := path.Split(p)
	if i := strings.LastIndexByte(file, '.'); i > 0 {
		return dir + file[:i] + "." + fp + file[i:]
	}
	return dir + file + "." + fp
}

// assetContentType is FileExtensionContentTypeProvider's mapping for the files present.
func assetContentType(p string) string {
	switch strings.ToLower(path.Ext(p)) {
	case ".css":
		return "text/css"
	case ".js":
		return "text/javascript"
	case ".ico":
		return "image/x-icon"
	case ".svg":
		return "image/svg+xml"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "application/font-woff"
	case ".txt":
		return "text/plain"
	case ".md":
		return "text/markdown"
	case ".png":
		return "image/png"
	case ".json":
		return "application/json"
	case ".html", ".htm":
		return "text/html"
	case ".map":
		return "text/plain"
	}
	return "application/octet-stream"
}

func (s *assetSet) match(segs []string) *assetEndpoint {
	if len(segs) == 0 {
		return nil
	}
	return s.byRoute[upperInv(strings.Join(segs, "/"))]
}

// url is the ~/ URL of a wwwroot file as Razor renders it: the fingerprinted path when the
// file is a static asset.
func (s *assetSet) url(p string) string {
	p = strings.TrimPrefix(p, "~/")
	if a, ok := s.byPath[p]; ok {
		return "/" + a.fpPath
	}
	return "/" + p
}

// ---- serving: StaticAssetsInvoker ----

type assetResponse struct {
	data         []byte
	contentType  string
	etag         *entityTag
	extraETag    string // the weak ETag of the identity file on a compressed response
	encoding     string
	vary         bool
	cacheControl string
}

// negotiate picks the endpoint ContentEncodingNegotiationMatcherPolicy would: the jump table
// on Accept-Encoding selects a node, then the candidates in it are compared.
func negotiate(a *asset, accept []string) string {
	if !a.compress {
		return ""
	}
	a.ensureVariants()
	gz, br := a.variants[0], a.variants[1]
	edgeQuality := map[string]float64{"gzip": gz.quality, "br": br.quality, "identity": 0}
	vals, ok := tryParseList(accept, qualityValueLength)
	if len(strings.Join(accept, "")) == 0 || !ok || len(vals) == 0 {
		return ""
	}
	// NegotiationPolicyJumpTable.GetDestination
	best := 0.0
	var bestValue *string
	node := "identity"
	dest := func(v string) (string, bool) {
		for _, k := range []string{"gzip", "br", "identity", ""} {
			if dotnet.EqualsIgnoreCase(k, v) {
				if k == "" {
					return "identity", true
				}
				return k, true
			}
		}
		return "", false
	}
	quality := func(v *string) float64 {
		if v == nil {
			return 0
		}
		d, ok := dest(*v)
		if !ok {
			return 0
		}
		return edgeQuality[d]
	}
	for _, v := range vals {
		q := 1.0
		if v.quality != nil {
			q = *v.quality
		}
		if q == 0 || q < best {
			continue
		}
		text := v.value
		if q > best {
			if d, ok := dest(text); ok {
				bestValue, node, best = &text, d, q
				continue
			}
		}
		if q != best {
			continue
		}
		if quality(&text) > quality(bestValue) {
			if d, ok := dest(text); ok {
				bestValue, node, best = &text, d, q
			}
		}
	}
	// NegotiationMatcherPolicy.ApplyAsync over the node's candidates (encoded first).
	type cand struct {
		enc     string // "" = identity
		quality *float64
		valid   bool
	}
	var cands []*cand
	switch node {
	case "gzip":
		cands = []*cand{{enc: "gzip", quality: &gz.quality, valid: true}, {valid: true}}
	case "br":
		cands = []*cand{{enc: "br", quality: &br.quality, valid: true}, {valid: true}}
	default:
		cands = []*cand{{valid: true}}
	}
	bestIdx := -1
	bestQ, bestEQ := 0.0, 0.0
	for i, c := range cands {
		text := c.enc
		if text == "" {
			text = "identity"
		}
		found := false
		for _, v := range vals {
			if !dotnet.EqualsIgnoreCase(text, v.value) {
				continue
			}
			found = true
			q := 1.0
			if v.quality != nil {
				q = *v.quality
			}
			eq := 1.0
			if c.quality != nil {
				eq = *c.quality
			}
			switch {
			case q-bestQ > 5e-324:
				bestQ = q
				if bestIdx < 0 {
					bestIdx = 0
				}
				bestEQ = eq
				for j := bestIdx; j < i; j++ {
					cands[j].valid = false
				}
				bestIdx = i
			case bestQ-q > 5e-324:
				c.valid = false
			default:
				if eq-bestEQ > 5e-324 {
					for j := bestIdx; j < i; j++ {
						cands[j].valid = false
					}
					bestEQ = eq
					bestIdx = i
				} else {
					c.valid = false
				}
			}
			break
		}
		if !found && (bestIdx >= 0 || text != "identity") {
			c.valid = false
		}
	}
	for _, c := range cands {
		if c.valid {
			return c.enc
		}
	}
	return ""
}

func (s *Server) serveAsset(x *Ctx, ep *assetEndpoint) error {
	a := ep.a
	r := assetResponse{data: a.data, contentType: a.contentType, cacheControl: "no-cache"}
	if ep.fingerprint {
		r.cacheControl = "max-age=31536000, immutable"
	}
	enc := ""
	switch ep.forced {
	case "gz":
		enc = "gzip"
	case "br":
		enc = "br"
	default:
		enc = negotiate(a, x.R.Header.Values("Accept-Encoding"))
		if enc != "" {
			r.extraETag = "W/" + a.etag
		}
	}
	strong := a.etag
	if enc != "" {
		a.ensureVariants()
		v := a.variants[0]
		if enc == "br" {
			v = a.variants[1]
		}
		r.data, r.encoding, r.vary, strong = v.data, enc, true, v.etag
	}
	r.etag = &entityTag{tag: strong}
	return s.sendAsset(x, &r, s.assets.lastModified)
}

func (s *Server) sendAsset(x *Ctx, r *assetResponse, lastModified time.Time) error {
	length := int64(len(r.data))
	h := x.R.Header
	now := dotnet.UtcNow()

	// ComputeIfMatch
	ifMatch, ifNoneMatch := precUnspecified, precUnspecified
	if v := h.Values("If-Match"); len(v) > 0 && strings.Join(v, "") != "" {
		if list, ok := tryParseList(v, entityTagLength); ok && len(list) > 0 {
			ifMatch = precFailed
			for _, t := range list {
				if t.equalsAny() || t.compare(r.etag, false) {
					ifMatch = precProcess
					break
				}
			}
		}
	}
	if v := h.Values("If-None-Match"); len(v) > 0 && strings.Join(v, "") != "" {
		if list, ok := tryParseList(v, entityTagLength); ok && len(list) > 0 {
			ifNoneMatch = precProcess
			for _, t := range list {
				if t.equalsAny() || t.compare(r.etag, false) {
					ifNoneMatch = precNotModified
					break
				}
			}
		}
	}
	// ComputeIfModifiedSince
	ifModSince, ifUnmodSince := precUnspecified, precUnspecified
	if t := headerDate(h.Values("If-Modified-Since")); t != nil && !t.After(now) {
		if t.Before(lastModified) {
			ifModSince = precProcess
		} else {
			ifModSince = precNotModified
		}
	}
	if t := headerDate(h.Values("If-Unmodified-Since")); t != nil && !t.After(now) {
		if !t.Before(lastModified) {
			ifUnmodSince = precProcess
		} else {
			ifUnmodSince = precFailed
		}
	}
	// ComputeRange (GET only)
	isRange := false
	var rng *rangeItem
	if x.R.Method == "GET" {
		isRange, rng = parseRange(h.Values("Range"), length)
	}
	// ComputeIfRange
	if v := h.Values("If-Range"); len(v) > 0 && strings.Join(v, "") != "" {
		if rc := tryParseSingle(strings.Join(v, ","), rangeConditionLength); rc != nil {
			if rc.lastModified != nil {
				if lastModified.After(*rc.lastModified) {
					isRange = false
				}
			} else if rc.etag != nil && !rc.etag.compare(r.etag, true) {
				isRange = false
			}
		}
	}
	state := precUnspecified
	for _, p := range []precondition{ifMatch, ifNoneMatch, ifModSince, ifUnmodSince} {
		if p > state {
			state = p
		}
	}

	applyHeaders := func(status int) {
		if status >= 400 {
			return
		}
		w := x.W.Header()
		if r.contentType != "" {
			w.Set("Content-Type", r.contentType)
		}
		w.Set("Last-Modified", lastModified.Format(http1123))
		w["ETag"] = []string{r.etag.String()}
		w.Set("Accept-Ranges", "bytes")
		// the manifest's remaining headers, appended
		w.Add("Accept-Ranges", "bytes")
		w.Add("Cache-Control", r.cacheControl)
		if r.encoding != "" {
			w.Add("Content-Encoding", r.encoding)
		}
		if r.extraETag != "" {
			w["ETag"] = append(w["ETag"], r.extraETag)
		}
		if r.vary {
			w.Add("Vary", "Content-Encoding")
		}
	}
	sendStatus := func(status int) {
		if x.status == 200 {
			x.status = status
		}
		applyHeaders(status)
	}

	switch state {
	case precNotModified:
		sendStatus(304)
		x.suppressLength = true
		return nil
	case precFailed:
		sendStatus(412)
		return nil
	}
	if x.R.Method == "HEAD" {
		sendStatus(200)
		x.suppressLength = true
		return nil
	}
	if isRange {
		// SendRangeAsync
		if rng == nil {
			x.W.Header().Set("Content-Range", "bytes */"+strconv.FormatInt(length, 10))
			if x.status == 200 {
				x.status = 416
			}
			return nil
		}
		applyHeaders(206)
		if x.status == 200 {
			x.status = 206
		}
		start, end := *rng.from, *rng.to
		x.W.Header().Set("Content-Range", "bytes "+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(end, 10)+"/"+strconv.FormatInt(length, 10))
		x.body.Write(r.data[start : end+1])
		return nil
	}
	applyHeaders(200)
	x.body.Write(r.data)
	return nil
}

const http1123 = "Mon, 02 Jan 2006 15:04:05 GMT"

type precondition int

const (
	precUnspecified precondition = iota
	precNotModified
	precProcess
	precFailed
)

// headerDate is RequestHeaders' date getter: the values joined with ",", parsed as one date.
func headerDate(v []string) *time.Time {
	s := strings.Join(v, ",")
	if s == "" {
		return nil
	}
	return parseHTTPDateString(s)
}

// parseRange is RangeHelper.ParseRange.
func parseRange(v []string, length int64) (bool, *rangeItem) {
	if len(v) == 0 || strings.Join(v, "") == "" {
		return false, nil
	}
	if len(v) > 1 || strings.Contains(v[0], ",") {
		return false, nil
	}
	h := tryParseSingle(v[0], rangeHeaderLength)
	if h == nil {
		return false, nil
	}
	if len(h.ranges) == 0 || length == 0 {
		return true, nil
	}
	if len(h.ranges) != 1 {
		return true, nil
	}
	return true, normalizeRange(h.ranges[0], length)
}

// RangeHelper.NormalizeRange
func normalizeRange(r *rangeItem, length int64) *rangeItem {
	from, to := r.from, r.to
	if from != nil {
		if *from >= length {
			return nil
		}
		if to == nil || *to >= length {
			t := length - 1
			to = &t
		}
	} else if to != nil {
		if *to == 0 {
			return nil
		}
		n := *to
		if length < n {
			n = length
		}
		f := length - n
		t := f + n - 1
		from, to = &f, &t
	}
	return &rangeItem{from: from, to: to}
}

var _ = math.Abs
var _ = sort.Strings
