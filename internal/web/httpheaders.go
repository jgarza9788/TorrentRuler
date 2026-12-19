package web

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// Ports of the Microsoft.Net.Http.Headers parsers the static-asset invoker and endpoint
// negotiation use. Indices are UTF-16 code units, as in .NET.

type u16 []uint16

func toU16(s string) u16 { return utf16.Encode([]rune(s)) }

func (s u16) str(a, b int) string { return string(utf16.Decode(s[a:b])) }

func hIsTokenChar(c uint16) bool {
	if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
		return true
	}
	return c < 0x80 && strings.IndexByte("!#$%&'*+-.^_`|~", byte(c)) >= 0
}

// HttpRuleParser.GetTokenLength
func tokenLength(s u16, start int) int {
	if start >= len(s) {
		return 0
	}
	i := start
	for i < len(s) && hIsTokenChar(s[i]) {
		i++
	}
	return i - start
}

// HttpRuleParser.GetWhitespaceLength
func hWhitespaceLength(s u16, start int) int {
	if start >= len(s) {
		return 0
	}
	i := start
	for i < len(s) {
		switch s[i] {
		case '\t', ' ':
			i++
			continue
		case '\r':
			if i+2 < len(s) && s[i+1] == '\n' && (s[i+2] == ' ' || s[i+2] == '\t') {
				i += 3
				continue
			}
		}
		return i - start
	}
	return len(s) - start
}

// HttpRuleParser.GetNumberLength
func numberLength(s u16, start int, allowDecimal bool) int {
	i := start
	seenDot := !allowDecimal
	if s[i] == '.' {
		return 0
	}
	for i < len(s) {
		c := s[i]
		if c >= '0' && c <= '9' {
			i++
			continue
		}
		if seenDot || c != '.' {
			break
		}
		seenDot = true
		i++
	}
	return i - start
}

// HttpRuleParser.GetQuotedStringLength (no nesting); ok reports HttpParseResult.Parsed.
func quotedStringLength(s u16, start int) (int, bool) {
	if s[start] != '"' {
		return 0, false
	}
	i := start + 1
	for i < len(s) {
		if i+2 < len(s) && s[i] == '\\' {
			if s[i+1] > 0x7f { // InvalidFormat
				return 0, false
			}
			i += 2
			continue
		}
		if s[i] == '"' {
			return i - start + 1, true
		}
		i++
	}
	return 0, false
}

// HeaderUtilities.GetNextNonEmptyOrWhitespaceIndex
func hNextNonEmpty(s u16, start int, skipEmpty bool) (int, bool) {
	i := start + hWhitespaceLength(s, start)
	if i == len(s) || s[i] != ',' {
		return i, false
	}
	i++
	i += hWhitespaceLength(s, i)
	if skipEmpty {
		for i < len(s) && s[i] == ',' {
			i++
			i += hWhitespaceLength(s, i)
		}
	}
	return i, true
}

// tryParseValue is BaseHeaderParser.TryParseValue around a GetParsedValueLength function.
func tryParseValue[T any](s u16, index *int, multi bool, get func(u16, int) (int, *T)) (*T, bool) {
	if len(s) == 0 || *index == len(s) {
		return nil, multi
	}
	i, sep := hNextNonEmpty(s, *index, multi)
	if sep && !multi {
		return nil, false
	}
	if i == len(s) {
		if multi {
			*index = i
		}
		return nil, multi
	}
	n, v := get(s, i)
	if n == 0 {
		return nil, false
	}
	i += n
	i, sep = hNextNonEmpty(s, i, multi)
	if sep && !multi || !sep && i < len(s) {
		return nil, false
	}
	*index = i
	return v, true
}

// tryParseList is HttpHeaderParser.TryParseValues (non-strict): a value that fails to parse is
// retried one character later.
func tryParseList[T any](values []string, get func(u16, int) (int, *T)) ([]*T, bool) {
	var out []*T
	for _, text := range values {
		s := toU16(text)
		index := 0
		for len(s) > 0 && index < len(s) {
			if v, ok := tryParseValue(s, &index, true, get); ok {
				if v != nil {
					out = append(out, v)
				}
			} else {
				index++
			}
		}
	}
	return out, out != nil
}

// tryParseSingle is the single-value parser's TryParse on the comma-joined header.
func tryParseSingle[T any](value string, get func(u16, int) (int, *T)) *T {
	s := toU16(value)
	index := 0
	v, ok := tryParseValue(s, &index, false, get)
	if !ok {
		return nil
	}
	return v
}

// ---- StringWithQualityHeaderValue ----

type qualityValue struct {
	value   string
	quality *float64
}

func qualityValueLength(s u16, start int) (int, *qualityValue) {
	if len(s) == 0 || start >= len(s) {
		return 0, nil
	}
	tl := tokenLength(s, start)
	if tl == 0 {
		return 0, nil
	}
	v := &qualityValue{value: s.str(start, start+tl)}
	i := start + tl
	i += hWhitespaceLength(s, i)
	if i == len(s) || s[i] != ';' {
		return i - start, v
	}
	i++
	i += hWhitespaceLength(s, i)
	// TryReadQuality
	if i == len(s) || s[i] != 'q' && s[i] != 'Q' {
		return 0, nil
	}
	i++
	i += hWhitespaceLength(s, i)
	if i == len(s) || s[i] != '=' {
		return 0, nil
	}
	i++
	i += hWhitespaceLength(s, i)
	if i == len(s) {
		return 0, nil
	}
	q, n, ok := parseQualityDouble(s, i)
	if !ok {
		return 0, nil
	}
	v.quality = &q
	i += n
	i += hWhitespaceLength(s, i)
	return i - start, v
}

// HeaderUtilities.TryParseQualityDouble
func parseQualityDouble(s u16, start int) (float64, int, bool) {
	i := start
	limit := start + 10
	frac, div := 0, 1
	if i >= len(s) {
		return 0, 0, false
	}
	c := s[i]
	if c < '0' || c > '1' {
		return 0, 0, false
	}
	whole := int(c - '0')
	i++
	if i < len(s) {
		c = s[i]
		if c >= '0' && c <= '9' {
			return 0, 0, false
		}
		if c == '.' {
			for i++; i < len(s); i++ {
				c = s[i]
				if c < '0' || c > '9' {
					break
				}
				if i >= limit {
					return 0, 0, false
				}
				frac = frac*10 + int(c-'0')
				div *= 10
			}
		}
	}
	q := float64(whole)
	if frac != 0 {
		q = float64(whole) + float64(frac)/float64(div)
	}
	if q > 1.0 {
		return 0, 0, false
	}
	return q, i - start, true
}

// ---- EntityTagHeaderValue ----

type entityTag struct {
	tag  string // with quotes, or "*"
	weak bool
	any  bool // the EntityTagHeaderValue.Any instance
}

func entityTagLength(s u16, start int) (int, *entityTag) {
	if len(s) == 0 || start >= len(s) {
		return 0, nil
	}
	i := start
	var v *entityTag
	if s[start] == '*' {
		v = &entityTag{tag: "*", any: true}
		i++
	} else {
		weak := false
		if s[start] == 'W' || s[start] == 'w' {
			i++
			if i+2 >= len(s) || s[i] != '/' {
				return 0, nil
			}
			weak = true
			i++
			i += hWhitespaceLength(s, i)
		}
		off := i
		n, ok := quotedStringLength(s, i)
		if !ok {
			return 0, nil
		}
		if n == len(s) {
			v = &entityTag{tag: s.str(0, len(s))}
		} else {
			v = &entityTag{tag: s.str(off, off+n), weak: weak}
		}
		i += n
	}
	i += hWhitespaceLength(s, i)
	return i - start, v
}

// compare is EntityTagHeaderValue.Compare.
func (e *entityTag) compare(o *entityTag, strong bool) bool {
	if o == nil {
		return false
	}
	if strong && (e.weak || o.weak) {
		return false
	}
	return e.tag == o.tag
}

// equalsAny is Equals(EntityTagHeaderValue.Any): tag "*" and not weak.
func (e *entityTag) equalsAny() bool { return e.tag == "*" && !e.weak }

func (e *entityTag) String() string {
	if e.weak {
		return "W/" + e.tag
	}
	return e.tag
}

// ---- Range ----

type rangeItem struct{ from, to *int64 }

func rangeItemLength(s u16, start int) (int, *rangeItem) {
	if len(s) == 0 || start >= len(s) {
		return 0, nil
	}
	i := start
	off1 := i
	n1 := numberLength(s, i, false)
	if n1 > 19 {
		return 0, nil
	}
	i += n1
	i += hWhitespaceLength(s, i)
	if i == len(s) || s[i] != '-' {
		return 0, nil
	}
	i++
	i += hWhitespaceLength(s, i)
	off2 := i
	n2 := 0
	if i < len(s) {
		n2 = numberLength(s, i, false)
		if n2 > 19 {
			return 0, nil
		}
		i += n2
		i += hWhitespaceLength(s, i)
	}
	if n1 == 0 && n2 == 0 {
		return 0, nil
	}
	var a, b int64
	var ok bool
	if n1 > 0 {
		if a, ok = parseNonNegInt64(s.str(off1, off1+n1)); !ok {
			return 0, nil
		}
	}
	if n2 > 0 {
		if b, ok = parseNonNegInt64(s.str(off2, off2+n2)); !ok {
			return 0, nil
		}
	}
	if n1 > 0 && n2 > 0 && a > b {
		return 0, nil
	}
	r := &rangeItem{}
	if n1 > 0 {
		r.from = &a
	}
	if n2 > 0 {
		r.to = &b
	}
	return i - start, r
}

// parseNonNegInt64 is long.TryParse(NumberStyles.None).
func parseNonNegInt64(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseInt(s, 10, 64)
	return v, err == nil
}

type rangeHeader struct {
	unit   string
	ranges []*rangeItem
}

func rangeHeaderLength(s u16, start int) (int, *rangeHeader) {
	if len(s) == 0 || start >= len(s) {
		return 0, nil
	}
	tl := tokenLength(s, start)
	if tl == 0 {
		return 0, nil
	}
	h := &rangeHeader{unit: s.str(start, start+tl)}
	i := start + tl
	i += hWhitespaceLength(s, i)
	if i == len(s) || s[i] != '=' {
		return 0, nil
	}
	i++
	i += hWhitespaceLength(s, i)
	// RangeItemHeaderValue.GetRangeItemListLength
	n := func() int {
		if i >= len(s) {
			return 0
		}
		j, _ := hNextNonEmpty(s, i, true)
		if j == len(s) {
			return 0
		}
		for {
			m, item := rangeItemLength(s, j)
			if m == 0 {
				return 0
			}
			h.ranges = append(h.ranges, item)
			j += m
			var sep bool
			j, sep = hNextNonEmpty(s, j, true)
			if j < len(s) && !sep {
				return 0
			}
			if j == len(s) {
				return j - i
			}
		}
	}()
	if n == 0 {
		return 0, nil
	}
	return i + n - start, h
}

// ---- RangeConditionHeaderValue ----

type rangeCondition struct {
	lastModified *time.Time
	etag         *entityTag
}

func rangeConditionLength(s u16, start int) (int, *rangeCondition) {
	if len(s) == 0 || start+1 >= len(s) {
		return 0, nil
	}
	i := start
	c, c2 := s[i], s[i+1]
	rc := &rangeCondition{}
	if c == '"' || (c == 'w' || c == 'W') && c2 == '/' {
		n, et := entityTagLength(s, i)
		if n == 0 {
			return 0, nil
		}
		i += n
		if i != len(s) {
			return 0, nil
		}
		rc.etag = et
	} else {
		t, ok := parseHTTPDate(s[i:])
		if !ok {
			return 0, nil
		}
		i = len(s)
		rc.lastModified = &t
	}
	return i - start, rc
}

// ---- dates: HttpRuleParser.TryStringToDate ----

var httpDateFormats = []string{
	"ddd, d MMM yyyy H:m:s 'GMT'", "ddd, d MMM yyyy H:m:s", "d MMM yyyy H:m:s 'GMT'", "d MMM yyyy H:m:s",
	"ddd, d MMM yy H:m:s 'GMT'", "ddd, d MMM yy H:m:s", "d MMM yy H:m:s 'GMT'", "d MMM yy H:m:s",
	"dddd, d'-'MMM'-'yy H:m:s 'GMT'", "dddd, d'-'MMM'-'yy H:m:s",
	"ddd, d'-'MMM'-'yyyy H:m:s 'GMT'", "ddd MMM d H:m:s yyyy", "ddd, d MMM yyyy H:m:s zzz",
	"ddd, d MMM yyyy H:m:s", "d MMM yyyy H:m:s zzz", "d MMM yyyy H:m:s",
}

// parseHTTPDate returns the instant (UTC) of a DateTimeOffset parsed from a header.
func parseHTTPDate(s u16) (time.Time, bool) {
	if t, ok := parseFormatR(s); ok {
		return t, true
	}
	if len(s) == 0 {
		return time.Time{}, false
	}
	for _, f := range httpDateFormats {
		if t, ok := strictParse(s, toU16(f)); ok {
			return t, true
		}
	}
	return time.Time{}, false
}

func parseHTTPDateString(v string) *time.Time {
	t, ok := parseHTTPDate(toU16(v))
	if !ok {
		return nil
	}
	return &t
}

var rDays = map[string]time.Weekday{"sun,": 0, "mon,": 1, "tue,": 2, "wed,": 3, "thu,": 4, "fri,": 5, "sat,": 6}
var rMonths = map[string]int{"jan ": 1, "feb ": 2, "mar ": 3, "apr ": 4, "may ": 5, "jun ": 6, "jul ": 7, "aug ": 8, "sep ": 9, "oct ": 10, "nov ": 11, "dec ": 12}

// DateTimeParse.TryParseFormatR
func parseFormatR(s u16) (time.Time, bool) {
	if len(s) != 29 {
		return time.Time{}, false
	}
	w := foldR(s[0:4])
	dow, ok := rDays[w]
	if !ok {
		return time.Time{}, false
	}
	if s[4] != ' ' {
		return time.Time{}, false
	}
	d1, d2 := int(s[5])-'0', int(s[6])-'0'
	if uint(d1) > 9 || uint(d2) > 9 {
		return time.Time{}, false
	}
	day := d1*10 + d2
	if s[7] != ' ' {
		return time.Time{}, false
	}
	m := foldR(s[8:12])
	month, ok := rMonths[m]
	if !ok {
		return time.Time{}, false
	}
	digs := func(a, n int) (int, bool) {
		v := 0
		for k := 0; k < n; k++ {
			d := int(s[a+k]) - '0'
			if uint(d) > 9 {
				return 0, false
			}
			v = v*10 + d
		}
		return v, true
	}
	year, ok1 := digs(12, 4)
	if !ok1 || s[16] != ' ' {
		return time.Time{}, false
	}
	hour, ok2 := digs(17, 2)
	if !ok2 || s[19] != ':' {
		return time.Time{}, false
	}
	min, ok3 := digs(20, 2)
	if !ok3 || s[22] != ':' {
		return time.Time{}, false
	}
	sec, ok4 := digs(23, 2)
	if !ok4 || s[25] != ' ' || s[26] != 'G' || s[27] != 'M' || s[28] != 'T' {
		return time.Time{}, false
	}
	t, ok := dateTryCreate(year, month, day, hour, min, sec)
	if !ok || t.Weekday() != dow {
		return time.Time{}, false
	}
	return t, true
}

// foldR builds the 4-char key of TryParseFormatR's switch: (c0<<24 | c1<<16 | c2<<8 | c3) |
// 0x20202000 — c0, c1 and c2 are or-ed with 0x20, c3 keeps its value (',' or ' ').
func foldR(s u16) string {
	for _, c := range s {
		if c > 127 {
			return ""
		}
	}
	return string([]byte{byte(s[0] | 0x20), byte(s[1] | 0x20), byte(s[2] | 0x20), byte(s[3])})
}

// dateTryCreate is DateTime.TryCreate (seconds 0..59).
func dateTryCreate(y, mo, d, h, mi, s int) (time.Time, bool) {
	if y < 1 || y > 9999 || mo < 1 || mo > 12 || d < 1 || h < 0 || h >= 24 || mi < 0 || mi >= 60 || s < 0 || s >= 60 {
		return time.Time{}, false
	}
	if d > daysIn(y, mo) {
		return time.Time{}, false
	}
	return time.Date(y, time.Month(mo), d, h, mi, s, 0, time.UTC), true
}

func daysIn(y, m int) int {
	return time.Date(y, time.Month(m)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// dtStr is __DTString.
type dtStr struct {
	v   u16
	idx int
}

func (d *dtStr) getNext() bool {
	d.idx++
	return d.idx < len(d.v)
}
func (d *dtStr) char() uint16 { return d.v[d.idx] }
func (d *dtStr) repeatCount() int {
	c := d.v[d.idx]
	i := d.idx + 1
	for i < len(d.v) && d.v[i] == c {
		i++
	}
	n := i - d.idx
	d.idx = i - 1
	return n
}
func (d *dtStr) match(ch uint16) bool {
	d.idx++
	if d.idx >= len(d.v) {
		return false
	}
	c := d.v[d.idx]
	if c == ch || ch == ' ' && (c == 0xa0 || c == 0x202f) {
		return true
	}
	d.idx--
	return false
}
func (d *dtStr) skipWhite() {
	for d.idx+1 < len(d.v) && isWhite16(d.v[d.idx+1]) {
		d.idx++
	}
}
func (d *dtStr) trimTail() {
	n := len(d.v) - 1
	for n >= 0 && isWhite16(d.v[n]) {
		n--
	}
	d.v = d.v[:n+1]
}
func (d *dtStr) removeTrailingInQuoteSpaces() {
	n := len(d.v) - 1
	if n <= 1 {
		return
	}
	c := d.v[n]
	if (c == '\'' || c == '"') && isWhite16(d.v[n-1]) {
		n--
		for n >= 1 && isWhite16(d.v[n-1]) {
			n--
		}
		nv := make(u16, n+1)
		copy(nv, d.v[:n])
		nv[n] = c
		d.v = nv
	}
}
func (d *dtStr) removeLeadingInQuoteSpaces() {
	if len(d.v) <= 2 {
		return
	}
	i := 0
	c := d.v[0]
	if c == '\'' || c == '"' {
		for i+1 < len(d.v) && isWhite16(d.v[i+1]) {
			i++
		}
		if i != 0 {
			nv := make(u16, len(d.v)-i)
			nv[0] = c
			copy(nv[1:], d.v[i+1:])
			d.v = nv
		}
	}
}

func isWhite16(c uint16) bool {
	if c >= 0xd800 && c <= 0xdfff {
		return false
	}
	return domain.IsWhiteSpace(rune(c))
}

// parseDigits is DateTimeParse.ParseDigits(str, min, max).
func (d *dtStr) parseDigits(min, max int) (int, bool) {
	v := 0
	start := d.idx
	i := 0
	for ; i < max; i++ {
		d.idx++
		if d.idx >= len(d.v) || d.v[d.idx] < '0' || d.v[d.idx] > '9' {
			d.idx--
			break
		}
		v = v*10 + int(d.v[d.idx]-'0')
	}
	if i < min {
		d.idx = start
		return 0, false
	}
	return v, true
}

func (d *dtStr) parseDigitsLen(n int) (int, bool) {
	if n == 1 {
		return d.parseDigits(1, 2)
	}
	return d.parseDigits(n, n)
}

var abbrevDays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}
var fullDays = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
var abbrevMonths = []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}

func (d *dtStr) fold3() (string, bool) {
	rest := d.v[d.idx:]
	if len(rest) < 3 || rest[0]|rest[1]|rest[2] > 127 {
		return "", false
	}
	return string([]byte{byte(rest[0] | 0x20), byte(rest[1] | 0x20), byte(rest[2] | 0x20)}), true
}

func (d *dtStr) matchAbbrevMonth() (int, bool) {
	if !d.getNext() {
		return 0, false
	}
	k, ok := d.fold3()
	if !ok {
		return 0, false
	}
	for i, m := range abbrevMonths {
		if m == k {
			d.idx += 2
			return i + 1, true
		}
	}
	return 0, false
}

func (d *dtStr) matchAbbrevDay() (int, bool) {
	if !d.getNext() {
		return 0, false
	}
	k, ok := d.fold3()
	if !ok {
		return 0, false
	}
	for i, m := range abbrevDays {
		if m == k {
			d.idx += 2
			return i, true
		}
	}
	return 0, false
}

func (d *dtStr) matchDay() (int, bool) {
	if !d.getNext() {
		return 0, false
	}
	k, ok := d.fold3()
	if !ok {
		return 0, false
	}
	for i, m := range abbrevDays {
		if m == k {
			full := fullDays[i]
			rest := d.v[d.idx:]
			if len(rest) >= len(full) && dotnet.EqualsIgnoreCase(rest.str(0, len(full)), full) {
				d.idx += len(full) - 1
				return i, true
			}
			return 0, false
		}
	}
	return 0, false
}

type dtResult struct {
	year, month, day, hour, minute, second int
	dayOfWeek                              int
	twoDigitYear                           bool
	tzUsed                                 bool
	offset                                 time.Duration
}

func setOnce(cur *int, v int) bool {
	if *cur == -1 {
		*cur = v
		return true
	}
	return *cur == v
}

// strictParse is DoStrictParse for these formats with styles AllowWhiteSpaces|AssumeUniversal
// and CaptureOffset (DateTimeOffset.TryParseExact).
func strictParse(s, f u16) (time.Time, bool) {
	r := dtResult{year: -1, month: -1, day: -1, hour: -1, minute: -1, second: -1, dayOfWeek: -1}
	format := &dtStr{v: f, idx: -1}
	str := &dtStr{v: s, idx: -1}
	format.trimTail()
	format.removeTrailingInQuoteSpaces()
	str.trimTail()
	// AllowLeadingWhite
	for format.idx+1 < len(format.v) && isWhite16(format.v[format.idx+1]) {
		format.idx++
	}
	format.removeLeadingInQuoteSpaces()
	str.skipWhite()
	for format.getNext() {
		str.skipWhite() // AllowInnerWhite
		if !parseByFormat(str, format, &r) {
			return time.Time{}, false
		}
	}
	if str.idx < len(str.v)-1 {
		return time.Time{}, false
	}
	if r.twoDigitYear {
		if r.year >= 100 {
			return time.Time{}, false
		}
		// GregorianCalendar.ToFourDigitYear with TwoDigitYearMax 2049
		y := 2000 + r.year
		if r.year > 49 {
			y -= 100
		}
		r.year = y
	}
	// CheckDefaultDateTime (every format here has a year, month and day)
	if r.hour == -1 {
		r.hour = 0
	}
	if r.minute == -1 {
		r.minute = 0
	}
	if r.second == -1 {
		r.second = 0
	}
	t, ok := dateTryCreate(r.year, r.month, r.day, r.hour, r.minute, r.second)
	if !ok {
		return time.Time{}, false
	}
	if r.dayOfWeek != -1 && r.dayOfWeek != int(t.Weekday()) {
		return time.Time{}, false
	}
	// DateTimeOffsetTimeZonePostProcessing (AssumeUniversal)
	if !r.tzUsed {
		r.offset = 0
	}
	utc := t.Add(-r.offset)
	if utc.Year() < 1 || utc.Year() > 9999 {
		return time.Time{}, false
	}
	if r.offset < -14*time.Hour || r.offset > 14*time.Hour {
		return time.Time{}, false
	}
	return utc, true
}

func parseByFormat(str, format *dtStr, r *dtResult) bool {
	c := format.char()
	switch c {
	case 'y':
		n := format.repeatCount()
		if n <= 2 {
			r.twoDigitYear = true
		}
		v, ok := str.parseDigitsLen(n)
		if !ok {
			return false
		}
		return setOnce(&r.year, v)
	case 'M':
		n := format.repeatCount()
		var v int
		var ok bool
		if n <= 2 {
			v, ok = str.parseDigitsLen(n)
		} else if n == 3 {
			v, ok = str.matchAbbrevMonth()
		} else {
			return false // MMMM is not used here
		}
		if !ok {
			return false
		}
		return setOnce(&r.month, v)
	case 'd':
		n := format.repeatCount()
		if n <= 2 {
			v, ok := str.parseDigitsLen(n)
			if !ok {
				return false
			}
			return setOnce(&r.day, v)
		}
		var v int
		var ok bool
		if n == 3 {
			v, ok = str.matchAbbrevDay()
		} else {
			v, ok = str.matchDay()
		}
		if !ok {
			return false
		}
		return setOnce(&r.dayOfWeek, v)
	case 'H', 'm', 's':
		n := format.repeatCount()
		l := 2
		if n < 2 {
			l = 1
		}
		v, ok := str.parseDigitsLen(l)
		if !ok {
			return false
		}
		switch c {
		case 'H':
			return setOnce(&r.hour, v)
		case 'm':
			return setOnce(&r.minute, v)
		}
		return setOnce(&r.second, v)
	case 'z':
		n := format.repeatCount()
		off, ok := parseTZOffset(str, n)
		if !ok {
			return false
		}
		if r.tzUsed && off != r.offset {
			return false
		}
		r.offset = off
		r.tzUsed = true
		return true
	case ':':
		return str.match(':')
	case '\'', '"':
		lit, n, ok := quoteString(format.v, format.idx)
		if !ok {
			return false
		}
		format.idx += n - 1
		for _, ch := range lit {
			if isWhite16(ch) {
				str.skipWhite()
			} else if !str.match(ch) {
				return false
			}
		}
		return true
	default:
		if isWhite16(c) {
			return true
		}
		if !str.match(c) {
			if isWhite16(c) && format.getNext() && parseByFormat(str, format, r) {
				return true
			}
			return false
		}
		return true
	}
}

// DateTimeParse.TryParseQuoteString
func quoteString(f u16, pos int) (u16, int, bool) {
	start := pos
	q := f[pos]
	pos++
	var out u16
	closed := false
	for pos < len(f) {
		c := f[pos]
		pos++
		if c == q {
			closed = true
			break
		}
		if c == '\\' {
			if pos >= len(f) {
				return nil, 0, false
			}
			out = append(out, f[pos])
			pos++
		} else {
			out = append(out, c)
		}
	}
	if !closed {
		return nil, 0, false
	}
	return out, pos - start, true
}

// DateTimeParse.ParseTimeZoneOffset
func parseTZOffset(str *dtStr, n int) (time.Duration, bool) {
	sign := func() (bool, bool) {
		if !str.getNext() {
			return false, false
		}
		switch str.char() {
		case '+':
			return true, true
		case '-':
			return false, true
		}
		return false, false
	}
	pos, ok := sign()
	if !ok {
		return 0, false
	}
	var h, m int
	if n == 1 || n == 2 {
		if h, ok = str.parseDigitsLen(n); !ok {
			return 0, false
		}
	} else {
		if h, ok = str.parseDigitsLen(1); !ok {
			return 0, false
		}
		// str.Match(":") — the string overload advances Index even when it fails
		str.idx++
		if str.idx < len(str.v) && str.v[str.idx] == ':' {
			if m, ok = str.parseDigitsLen(2); !ok {
				return 0, false
			}
		} else {
			str.idx--
			if m, ok = str.parseDigitsLen(2); !ok {
				return 0, false
			}
		}
	}
	if m < 0 || m >= 60 {
		return 0, false
	}
	d := time.Duration(h)*time.Hour + time.Duration(m)*time.Minute
	if !pos {
		d = -d
	}
	return d, true
}
