package sources

import (
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// Activity is the part of System.Diagnostics.Activity that is observable here: the web request's
// activity (ASP.NET Core's Microsoft.AspNetCore.Hosting.HttpRequestIn, created from the incoming
// trace headers by ActivityCreator.CreateFromRemote with the legacy propagator), whose Id is the
// error page's Request ID, and the child activity DiagnosticsHandler starts for every outgoing
// HTTP request, which the legacy propagator injects into it.
type Activity struct {
	w3c        bool
	traceID    string // W3C
	spanID     string // W3C
	flags      byte   // W3C trace flags (the low 7 bits, as Activity.Id prints them)
	id         string // hierarchical id
	traceState string
	baggage    [][2]string // in Activity.Baggage order
	childID    atomic.Int64
}

// Process-wide state of the hierarchical id generator (Activity.s_currentRootId, s_uniqSuffix).
var (
	rootID     atomic.Int64
	uniqSuffix string
)

func init() {
	rootID.Store(int64(uint32(randomInt64())))
	uniqSuffix = "-" + strconv.FormatUint(uint64(randomInt64()), 16) + "."
}

func randomInt64() int64 {
	var b [8]byte
	_, _ = crand.Read(b[:])
	return int64(binary.LittleEndian.Uint64(b[:]))
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = crand.Read(b)
	return hex.EncodeToString(b)
}

// ID is Activity.Id.
func (a *Activity) ID() string {
	if a.w3c {
		return "00-" + a.traceID + "-" + a.spanID + "-" + hex.EncodeToString([]byte{a.flags})
	}
	return a.id
}

func isLowerHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' }

// isW3CID is Activity.IsW3CId.
func isW3CID(id string) bool {
	if len(id) != 55 || !isLowerHex(id[0]) || !isLowerHex(id[1]) {
		return false
	}
	return !(id[0] == 'f' && id[1] == 'f')
}

// isLowerHexNotAllZeros is ActivityTraceId.IsLowerCaseHexAndNotAllZeros.
func isLowerHexNotAllZeros(s string) bool {
	nonZero := false
	for i := 0; i < len(s); i++ {
		if !isLowerHex(s[i]) {
			return false
		}
		if s[i] != '0' {
			nonZero = true
		}
	}
	return nonZero
}

// appendSuffix is Activity.AppendSuffix.
func appendSuffix(parentID, suffix string, delimiter byte) string {
	if len(parentID)+len(suffix) < 1024 {
		return parentID + suffix + string(delimiter)
	}
	n := 1015
	for n > 1 && parentID[n-1] != '.' && parentID[n-1] != '_' {
		n--
	}
	if n == 1 {
		return generateRootID()
	}
	return parentID[:n] + fmt.Sprintf("%08x", uint32(randomInt64())) + "#"
}

// generateRootID is Activity.GenerateRootId.
func generateRootID() string {
	return "|" + strconv.FormatUint(uint64(rootID.Add(1)), 16) + uniqSuffix
}

// headerValue is IHeaderDictionary[name] as a string: nil when absent, the values joined with ","
// otherwise.
func headerValue(h http.Header, name string) *string {
	v := h.Values(name)
	if len(v) == 0 {
		return nil
	}
	s := strings.Join(v, ",")
	return &s
}

// NewRequestActivity is the request activity for the incoming headers.
func NewRequestActivity(h http.Header) *Activity {
	parent := headerValue(h, "traceparent")
	if parent == nil {
		parent = headerValue(h, "Request-Id")
	}
	traceState := headerValue(h, "tracestate")
	a := &Activity{}
	parentID := ""
	if parent != nil {
		parentID = *parent
	}
	switch {
	case parentID == "":
		a.w3c = true
		a.traceID = randomHex(16)
	case isW3CID(parentID):
		a.w3c = true
		if isLowerHexNotAllZeros(parentID[3:35]) {
			a.traceID = parentID[3:35]
		} else {
			a.traceID = randomHex(16)
		}
		if isLowerHex(parentID[53]) && isLowerHex(parentID[54]) {
			b, _ := hex.DecodeString(parentID[53:55])
			a.flags = b[0] &^ 0x80
		}
	default:
		text := parentID
		if text[0] != '|' {
			text = "|" + text
		}
		if c := text[len(text)-1]; c != '.' && c != '_' {
			text += "."
		}
		a.id = appendSuffix(text, strconv.FormatUint(uint64(rootID.Add(1)), 16), '_')
	}
	if a.w3c {
		a.spanID = randomHex(8)
	}
	if parentID != "" && traceState != nil && *traceState != "" {
		a.traceState = *traceState
	}
	a.baggage = extractBaggage(h)
	return a
}

// extractBaggage is LegacyPropagator.ExtractBaggage, in the order Activity.Baggage enumerates
// what AddBaggage added.
func extractBaggage(h http.Header) [][2]string {
	v := headerValue(h, "baggage")
	var list [][2]string
	ok := false
	if v != nil {
		list, ok = tryExtractBaggage(*v)
	}
	if v == nil || !ok {
		if cc := headerValue(h, "Correlation-Context"); cc != nil {
			list, _ = tryExtractBaggage(*cc)
		}
	}
	// TryExtractBaggage inserts each pair at the front; AddBaggage pushes each onto the front of
	// the activity's list again, so Baggage enumerates them in header order.
	out := make([][2]string, len(list))
	for i := range list {
		out[i] = list[len(list)-1-i]
	}
	return out
}

func trimSpaceTab(s string) string { return strings.Trim(s, " \t") }

// tryExtractBaggage is LegacyPropagator.TryExtractBaggage (pairs in its list order).
func tryExtractBaggage(s string) ([][2]string, bool) {
	if s == "" {
		return nil, true
	}
	var list [][2]string
	i := 0
	for {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		keyStart := i
		for i < len(s) && s[i] != ' ' && s[i] != '\t' && s[i] != '=' {
			i++
		}
		if i >= len(s) {
			break
		}
		keyEnd := i
		if s[i] != '=' {
			for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
				i++
			}
			if i >= len(s) || s[i] != '=' {
				break
			}
		}
		i++
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		valStart := i
		for i < len(s) && s[i] != ' ' && s[i] != '\t' && s[i] != ',' && s[i] != ';' {
			i++
		}
		if keyStart < keyEnd && valStart < i {
			kv := [2]string{trimSpaceTab(dotnet.WebUtilityUrlDecode(s[keyStart:keyEnd])), trimSpaceTab(dotnet.WebUtilityUrlDecode(s[valStart:i]))}
			list = append([][2]string{kv}, list...)
		}
		for i < len(s) && s[i] != ',' {
			i++
		}
		i++
		if i >= len(s) {
			break
		}
	}
	return list, list != nil
}

// propagationFields are LegacyPropagator.Fields, removed from a redirected request before the
// new hop's activity is injected.
var propagationFields = []string{"traceparent", "tracestate", "Request-Id", "Correlation-Context"}

// injectChild starts the HttpRequestOut child of a and injects it (LegacyPropagator.Inject).
func (a *Activity) injectChild(h http.Header) {
	for _, f := range propagationFields {
		delete(h, f)
		h.Del(f)
	}
	if a.w3c {
		h["traceparent"] = []string{"00-" + a.traceID + "-" + randomHex(8) + "-" + hex.EncodeToString([]byte{a.flags})}
		if a.traceState != "" {
			h["tracestate"] = []string{a.traceState}
		}
	} else {
		h["Request-Id"] = []string{appendSuffix(a.id, strconv.FormatInt(a.childID.Add(1), 10), '.')}
	}
	if len(a.baggage) > 0 {
		var b strings.Builder
		for i, kv := range a.baggage {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(dotnet.WebUtilityUrlEncode(kv[0]) + "=" + dotnet.WebUtilityUrlEncode(kv[1]))
		}
		h["Correlation-Context"] = []string{b.String()}
	}
}

type activityKey struct{}

// WithActivity makes a the current activity for the calls made with ctx.
func WithActivity(ctx context.Context, a *Activity) context.Context {
	return context.WithValue(ctx, activityKey{}, a)
}

// traceHeaders injects a child of ctx's activity, if any, into an outgoing request's headers.
func traceHeaders(ctx context.Context, h http.Header) {
	if a, ok := ctx.Value(activityKey{}).(*Activity); ok && a != nil {
		a.injectChild(h)
	}
}
