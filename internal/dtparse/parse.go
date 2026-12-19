// Package dtparse is a port of .NET 9's DateTimeParse.TryParse (the lenient DateTime.Parse /
// DateTimeOffset.Parse path) for CultureInfo.InvariantCulture with
// DOTNET_SYSTEM_GLOBALIZATION_INVARIANT=true, which is how the original application ran.
// The structure follows the decompiled source closely, so differences can be traced line by line.
package dtparse

import (
	"math"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/tzinfo"
)

// Styles is System.Globalization.DateTimeStyles.
type Styles int

const (
	None                 Styles = 0
	AllowWhiteSpaces     Styles = 7
	NoCurrentDateDefault Styles = 8
	AdjustToUniversal    Styles = 16
	AssumeLocal          Styles = 32
	AssumeUniversal      Styles = 64
	RoundtripKind        Styles = 128
)

type ds int

const (
	dsBEGIN ds = iota
	dsN
	dsNN
	dsD_Nd
	dsD_NN
	dsD_NNd
	dsD_M
	dsD_MN
	dsD_NM
	dsD_MNd
	dsD_NDS
	dsD_Y
	dsD_YN
	dsD_YNd
	dsD_YM
	dsD_YMd
	dsD_S
	dsT_S
	dsT_Nt
	dsT_NNt
	dsERROR
	dsDX_NN
	dsDX_NNN
	dsDX_MN
	dsDX_NM
	dsDX_MNN
	dsDX_DS
	dsDX_DSN
	dsDX_NDS
	dsDX_NNDS
	dsDX_YNN
	dsDX_YMN
	dsDX_YN
	dsDX_YM
	dsTX_N
	dsTX_NN
	dsTX_NNN
	dsTX_TS
	dsDX_NNY
)

type dtt int

const (
	dttEnd dtt = iota
	dttNumEnd
	dttNumAmpm
	dttNumSpace
	dttNumDatesep
	dttNumTimesep
	dttMonthEnd
	dttMonthSpace
	dttMonthDatesep
	dttNumDatesuff
	dttNumTimesuff
	dttDayOfWeek
	dttYearSpace
	dttYearDateSep
	dttYearEnd
	dttTimeZone
	dttEra
	dttNumUTCTimeMark
	dttUnk
	dttNumLocalTimeMark
)

type tokenType int

const (
	ttNumberToken      tokenType = 1
	ttYearNumberToken  tokenType = 2
	ttAm               tokenType = 3
	ttPm               tokenType = 4
	ttMonthToken       tokenType = 5
	ttEndOfString      tokenType = 6
	ttDayOfWeekToken   tokenType = 7
	ttTimeZoneToken    tokenType = 8
	ttEraToken         tokenType = 9
	ttDateWordToken    tokenType = 10
	ttUnknownToken     tokenType = 11
	ttIgnorableSymbol  tokenType = 15
	sepUnk             tokenType = 256
	sepEnd             tokenType = 512
	sepSpace           tokenType = 768
	sepAm              tokenType = 1024
	sepPm              tokenType = 1280
	sepDate            tokenType = 1536
	sepTime            tokenType = 1792
	sepYearSuff        tokenType = 2048
	sepMonthSuff       tokenType = 2304
	sepDaySuff         tokenType = 2560
	sepHourSuff        tokenType = 2816
	sepMinuteSuff      tokenType = 3072
	sepSecondSuff      tokenType = 3328
	sepLocalTimeMark   tokenType = 3584
	sepDateOrOffset    tokenType = 3840
	regularTokenMask   tokenType = 255
	separatorTokenMask tokenType = 65280
)

type tokenHashValue struct {
	tokenString string
	tokenType   tokenType
	tokenValue  int
}

type tm int

const (
	tmNotSet tm = -1
	tmAM     tm = 0
	tmPM     tm = 1
)

type parseFlags int

const (
	pfHaveYear      parseFlags = 1
	pfHaveMonth     parseFlags = 2
	pfHaveDay       parseFlags = 4
	pfHaveHour      parseFlags = 8
	pfHaveMinute    parseFlags = 0x10
	pfHaveSecond    parseFlags = 0x20
	pfHaveTime      parseFlags = 0x40
	pfHaveDate      parseFlags = 0x80
	pfTimeZoneUsed  parseFlags = 0x100
	pfTimeZoneUtc   parseFlags = 0x200
	pfCaptureOffset parseFlags = 0x800
	pfYearDefault   parseFlags = 0x1000
)

type failureKind int

const (
	failNone failureKind = iota
	failBadDateTime
	failBadDateTimeCalendar
	failBadDayOfWeek
	failDateOutOfRange
	failMissingIncompleteDate
	failOffsetOutOfRange
	failUnknownDateTimeWord
	failUTCOutOfRange
)

const (
	ticksPerDay int64 = 864_000_000_000
	maxTicks    int64 = 3_155_378_975_999_999_999
	maxOffset   int64 = 504_000_000_000 // 14 hours
)

// Invariant culture facts the parser consults.
const (
	twoDigitYearMax = 2049
	monthDayOrder   = 6 // "MMMM dd"
	yearMonthOrder  = 4 // "yyyy MMMM"
	ymdOrder        = 1 // "MM/dd/yyyy"
)

// ---- __DTString ----

type dtString struct {
	v   []uint16
	idx int
	cur uint16
}

func (s *dtString) length() int { return len(s.v) }

func (s *dtString) getNext() bool {
	s.idx++
	if s.idx < len(s.v) {
		s.cur = s.v[s.idx]
		return true
	}
	return false
}

func (s *dtString) atEnd() bool { return s.idx >= len(s.v) }

func (s *dtString) advance(n int) bool {
	s.idx += n
	if s.idx < len(s.v) {
		s.cur = s.v[s.idx]
		return true
	}
	return false
}

func (s *dtString) at(i int) uint16 {
	if i < 0 || i >= len(s.v) {
		panic(indexOutOfRange{})
	}
	return s.v[i]
}

type indexOutOfRange struct{}

func isAsciiDigit(c uint16) bool { return c >= '0' && c <= '9' }

func isLetter(c uint16) bool {
	if c >= 0xD800 && c <= 0xDFFF {
		return false
	}
	return unicode.IsLetter(rune(c))
}

func isWhiteSpace(c uint16) bool { return domain.IsWhiteSpace(rune(c)) }

func toLower(c uint16) uint16 {
	if c >= 0xD800 && c <= 0xDFFF {
		return c
	}
	l := dotnet.LowerRune(rune(c))
	if l > 0xFFFF {
		return c
	}
	return uint16(l)
}

func toUpper(c uint16) uint16 {
	if c >= 0xD800 && c <= 0xDFFF {
		return c
	}
	u := dotnet.UpperRune(rune(c))
	if u > 0xFFFF {
		return c
	}
	return uint16(u)
}

// equalsIgnoreCase is CompareInfo.Compare(..., IgnoreCase) == 0 in invariant globalization
// mode (ordinal, simple upper-case mapping per code unit). The tokens compared against are
// all BMP text, so surrogate pairs never match a token anyway.
func equalsIgnoreCase(a []uint16, b []uint16) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] && toUpper(a[i]) != toUpper(b[i]) {
			return false
		}
	}
	return true
}

func (s *dtString) getRegularToken() (tokenType, int) {
	if s.idx >= len(s.v) {
		return ttEndOfString, 0
	}
	for {
		if isAsciiDigit(s.cur) {
			value := int(s.cur - '0')
			start := s.idx
			for {
				s.idx++
				if s.idx >= len(s.v) {
					break
				}
				s.cur = s.v[s.idx]
				d := int(s.cur) - '0'
				if d < 0 || d > 9 {
					break
				}
				value = value*10 + d // int: 8 digits never overflow; more are rejected below
			}
			switch n := s.idx - start; {
			case n > 8:
				return ttNumberToken, -1
			case n < 3:
				return ttNumberToken, value
			default:
				return ttYearNumberToken, value
			}
		}
		if isWhiteSpace(s.cur) {
			for {
				s.idx++
				if s.idx >= len(s.v) {
					return ttEndOfString, 0
				}
				s.cur = s.v[s.idx]
				if !isWhiteSpace(s.cur) {
					break
				}
			}
			continue
		}
		t, v, _ := s.tokenize(regularTokenMask)
		return t, v
	}
}

func (s *dtString) getSeparatorToken() (t tokenType, indexBefore int, charBefore uint16) {
	indexBefore, charBefore = s.idx, s.cur
	if !s.skipWhiteSpaceAndRtlMarkCurrent() {
		return sepEnd, indexBefore, charBefore
	}
	if !isAsciiDigit(s.cur) {
		t, _, ok := s.tokenize(separatorTokenMask)
		if !ok {
			return sepSpace, indexBefore, charBefore
		}
		return t, indexBefore, charBefore
	}
	return sepSpace, indexBefore, charBefore
}

func (s *dtString) skipWhiteSpaceAndRtlMarkCurrent() bool {
	if s.idx >= len(s.v) {
		return false
	}
	if !isWhiteSpace(s.cur) && s.cur != 0x200F {
		return true
	}
	for {
		s.idx++
		if s.idx >= len(s.v) {
			return false
		}
		s.cur = s.v[s.idx]
		if !isWhiteSpace(s.cur) && s.cur != 0x200F {
			return true
		}
	}
}

// tokenize is DateTimeFormatInfo.Tokenize for the invariant culture's token table.
func (s *dtString) tokenize(mask tokenType) (tokenType, int, bool) {
	c := s.cur
	letter := isLetter(c)
	if letter {
		c = toLower(c)
	}
	h := int(c) % 199
	step := 1 + int(c)%197
	remaining := len(s.v) - s.idx
	for probes := 0; probes < 199; probes++ {
		tv := tokenHash[h]
		if tv == nil {
			break
		}
		tok := utf16.Encode([]rune(tv.tokenString))
		if tv.tokenType&mask > 0 && len(tok) <= remaining {
			ok := true
			if letter {
				end := s.idx + len(tok)
				if end > len(s.v) {
					ok = false
				} else if end < len(s.v) {
					ok = !isLetter(s.v[end])
				}
			}
			if ok && ((len(tok) == 1 && s.at(s.idx) == tok[0]) || equalsIgnoreCase(s.v[s.idx:s.idx+len(tok)], tok)) {
				s.advance(len(tok))
				return tv.tokenType & mask, tv.tokenValue, true
			}
			// HasSpacesInMonthNames / HasSpacesInDayNames are false for the invariant culture.
		}
		h += step
		if h >= 199 {
			h -= 199
		}
	}
	return ttUnknownToken, 0, false
}

func (s *dtString) match(ch uint16) bool {
	s.idx++
	if s.idx >= len(s.v) {
		return false
	}
	if s.v[s.idx] == ch || (ch == ' ' && (s.v[s.idx] == 0xA0 || s.v[s.idx] == 0x202F)) {
		s.cur = ch
		return true
	}
	s.idx--
	return false
}

func (s *dtString) getNextDigit() bool {
	s.idx++
	if s.idx < len(s.v) {
		return isAsciiDigit(s.v[s.idx])
	}
	return false
}

func (s *dtString) getChar() uint16 { return s.at(s.idx) }
func (s *dtString) getDigit() int   { return int(s.at(s.idx)) - '0' }

func (s *dtString) skipWhiteSpaces() {
	for s.idx+1 < len(s.v) && isWhiteSpace(s.v[s.idx+1]) {
		s.idx++
	}
}

type subKind int

const (
	subUnknown subKind = iota
	subInvalid
	subNumber
	subEnd
	subOther
)

type dtSubString struct {
	index, length, value int
	kind                 subKind
	s                    []uint16
}

func (s *dtString) getSubString() dtSubString {
	r := dtSubString{index: s.idx, s: s.v}
	for s.idx+r.length < len(s.v) {
		c := s.v[s.idx+r.length]
		k := subOther
		if isAsciiDigit(c) {
			k = subNumber
		}
		if r.length == 0 {
			r.kind = k
		} else if r.kind != k {
			break
		}
		r.length++
		if k != subNumber {
			break
		}
		if r.length > 8 {
			r.kind = subInvalid
			return r
		}
		r.value = r.value*10 + int(c-'0')
	}
	if r.length == 0 {
		r.kind = subEnd
	}
	return r
}

func (s *dtString) consumeSubString(sub dtSubString) {
	s.idx = sub.index + sub.length
	if s.idx < len(s.v) {
		s.cur = s.v[s.idx]
	}
}

// ---- DateTimeResult / DateTimeRawInfo ----

type result struct {
	year, month, day     int
	hour, minute, second int
	era                  int
	flags                parseFlags
	tzOffset             int64
	parsedDate           int64 // ticks
	kind                 tzinfo.Kind
	failure              failureKind
	failureIndex         int
}

func (r *result) fail()                  { r.failure = failBadDateTime }
func (r *result) failKind(k failureKind) { r.failure = k }
func (r *result) setDate(y, m, d int)    { r.year, r.month, r.day = y, m, d }

type rawInfo struct {
	num                          [3]int
	numCount                     int
	month, year, dayOfWeek, era  int
	timeMark                     tm
	fraction                     float64
	hasSameDateAndTimeSeparators bool
}

func (r *rawInfo) addNumber(v int) {
	if r.numCount >= 3 {
		panic(invalidOperation{})
	}
	r.num[r.numCount] = v
	r.numCount++
}

type invalidOperation struct{}

type token struct {
	dtt    dtt
	suffix tokenType
	num    int
}

// ---- helpers ----

func isValidDay(year, month, day, era int) bool {
	if (era != 0 && era != 1) || year < 1 || year > 9999 || month < 1 || month > 12 || day < 1 {
		return false
	}
	return day <= tzinfo.DaysInMonth(year, month)
}

func toFourDigitYear(year int) (int, bool) {
	if year < 0 || year > 9999 {
		return 0, false
	}
	if year < 100 {
		over := 0
		if year > twoDigitYearMax%100 {
			over = 1
		}
		return (twoDigitYearMax/100-over)*100 + year, true
	}
	return year, true
}

func tryAdjustYear(year int) (int, bool) {
	if year < 100 {
		return toFourDigitYear(year)
	}
	return year, true
}

func setDateYMD(r *result, y, m, d int) bool {
	if isValidDay(y, m, d, r.era) {
		r.setDate(y, m, d)
		return true
	}
	return false
}

// tryCreate is DateTime.TryCreate (no leap-second support on Linux).
func tryCreate(y, m, d, h, mi, s int) (int64, bool) {
	if y < 1 || y > 9999 || m < 1 || m > 12 || d < 1 || d > tzinfo.DaysInMonth(y, m) {
		return 0, false
	}
	if h < 0 || h >= 24 || mi < 0 || mi >= 60 || s < 0 || s >= 60 {
		return 0, false
	}
	return tzinfo.NewDate(y, m, d).Ticks + int64(h)*36_000_000_000 + int64(mi)*600_000_000 + int64(s)*10_000_000, true
}

func utcNowTicks() int64 { return dotnet.Ticks(dotnet.UtcNow()) }

func nowTicks(r *result, styles Styles) int64 {
	if r.flags&pfCaptureOffset != 0 {
		if r.flags&pfTimeZoneUsed != 0 {
			return utcNowTicks() + r.tzOffset
		}
		if styles&AssumeUniversal != 0 {
			return utcNowTicks()
		}
	}
	u := utcNowTicks()
	return u + tzinfo.LocalOffsetFromUtc(u)
}

func yearOf(ticks int64) int {
	y, _, _ := tzinfo.DateTime{Ticks: ticks}.Parts()
	return y
}

func getDefaultYear(r *result, styles Styles) {
	r.year = yearOf(nowTicks(r, styles))
	r.flags |= pfYearDefault
}

// ---- Lex ----

func parseFraction(s *dtString) (float64, bool) {
	result, f, n := 0.0, 0.1, 0
	for s.getNext() && isAsciiDigit(s.cur) {
		result += float64(s.cur-'0') * f
		f *= 0.1
		n++
	}
	return result, n > 0
}

func parseTimeZone(s *dtString) (int64, bool) {
	minutes := 0
	sub := s.getSubString()
	if sub.length != 1 {
		return 0, false
	}
	c := sub.s[sub.index]
	if c != '+' && c != '-' {
		return 0, false
	}
	s.consumeSubString(sub)
	sub = s.getSubString()
	if sub.kind != subNumber {
		return 0, false
	}
	value := sub.value
	var hours int
	switch sub.length {
	case 1, 2:
		hours = value
		s.consumeSubString(sub)
		sub = s.getSubString()
		if sub.length == 1 && sub.s[sub.index] == ':' {
			s.consumeSubString(sub)
			sub = s.getSubString()
			if sub.kind != subNumber || sub.length < 1 || sub.length > 2 {
				return 0, false
			}
			minutes = sub.value
			s.consumeSubString(sub)
		}
	case 3, 4:
		hours = value / 100
		minutes = value % 100
		s.consumeSubString(sub)
	default:
		return 0, false
	}
	if minutes < 0 || minutes >= 60 {
		return 0, false
	}
	off := int64(hours)*36_000_000_000 + int64(minutes)*600_000_000
	if c == '-' {
		off = -off
	}
	return off, true
}

func handleTimeZone(s *dtString, r *result) bool {
	if s.idx < s.length()-1 {
		c := s.v[s.idx]
		n := 0
		for isWhiteSpace(c) && s.idx+n < s.length()-1 {
			n++
			c = s.v[s.idx+n]
		}
		if c == '+' || c == '-' {
			s.idx += n
			if r.flags&pfTimeZoneUsed != 0 {
				r.fail()
				return false
			}
			r.flags |= pfTimeZoneUsed
			off, ok := parseTimeZone(s)
			if !ok {
				r.fail()
				return false
			}
			r.tzOffset = off
		}
	}
	return true
}

func lex(dps ds, s *dtString, tok *token, raw *rawInfo, r *result, styles Styles) bool {
	tok.dtt = dttUnk
	tt, tv := s.getRegularToken()
	switch tt {
	case ttNumberToken, ttYearNumberToken:
		if raw.numCount == 3 || tv == -1 {
			r.fail()
			return false
		}
		if dps == dsT_NNt && s.idx < s.length()-1 {
			if c := s.v[s.idx]; c == '.' || c == ',' {
				raw.fraction, _ = parseFraction(s)
			}
		}
		if (dps == dsT_NNt || dps == dsT_Nt) && s.idx < s.length()-1 && !handleTimeZone(s, r) {
			return false
		}
		tok.num = tv
		if tt == ttYearNumberToken {
			if raw.year != -1 {
				r.fail()
				return false
			}
			raw.year = tv
			sep, ib, cb := s.getSeparatorToken()
			switch sep {
			case sepEnd:
				tok.dtt = dttYearEnd
			case sepAm, sepPm:
				if raw.timeMark == tmNotSet {
					if sep != sepAm {
						raw.timeMark = tmPM
					} else {
						raw.timeMark = tmAM
					}
					tok.dtt = dttYearSpace
				} else {
					r.fail()
				}
			case sepSpace:
				tok.dtt = dttYearSpace
			case sepDate:
				tok.dtt = dttYearDateSep
			case sepTime:
				if !raw.hasSameDateAndTimeSeparators {
					r.fail()
					return false
				}
				tok.dtt = dttYearDateSep
			case sepDateOrOffset:
				if dateParsingStates[dps][dttYearDateSep] == dsERROR && dateParsingStates[dps][dttYearSpace] > dsERROR {
					s.idx, s.cur = ib, cb
					tok.dtt = dttYearSpace
				} else {
					tok.dtt = dttYearDateSep
				}
			case sepYearSuff, sepMonthSuff, sepDaySuff:
				tok.dtt = dttNumDatesuff
				tok.suffix = sep
			case sepHourSuff, sepMinuteSuff, sepSecondSuff:
				tok.dtt = dttNumTimesuff
				tok.suffix = sep
			default:
				r.fail()
				return false
			}
			return true
		}
		sep, ib, cb := s.getSeparatorToken()
		switch sep {
		case sepEnd:
			tok.dtt = dttNumEnd
			raw.addNumber(tok.num)
		case sepAm, sepPm:
			if raw.timeMark == tmNotSet {
				if sep != sepAm {
					raw.timeMark = tmPM
				} else {
					raw.timeMark = tmAM
				}
				tok.dtt = dttNumAmpm
				if dps == dsD_NN && !processTerminalState(dsDX_NN, r, styles, raw) {
					return false
				}
				raw.addNumber(tok.num)
				if (dps == dsT_NNt || dps == dsT_Nt) && !handleTimeZone(s, r) {
					return false
				}
			} else {
				r.fail()
			}
		case sepSpace:
			tok.dtt = dttNumSpace
			raw.addNumber(tok.num)
		case sepDate:
			tok.dtt = dttNumDatesep
			raw.addNumber(tok.num)
		case sepDateOrOffset:
			if dateParsingStates[dps][dttNumDatesep] == dsERROR && dateParsingStates[dps][dttNumSpace] > dsERROR {
				s.idx, s.cur = ib, cb
				tok.dtt = dttNumSpace
			} else {
				tok.dtt = dttNumDatesep
			}
			raw.addNumber(tok.num)
		case sepTime:
			if raw.hasSameDateAndTimeSeparators && (dps == dsD_Y || dps == dsD_YN || dps == dsD_YNd || dps == dsD_YM || dps == dsD_YMd) {
				tok.dtt = dttNumDatesep
			} else {
				tok.dtt = dttNumTimesep
			}
			raw.addNumber(tok.num)
		case sepYearSuff:
			y, ok := toFourDigitYear(tv)
			if !ok {
				r.fail()
				return false
			}
			tok.num = y
			tok.dtt = dttNumDatesuff
			tok.suffix = sep
		case sepMonthSuff, sepDaySuff:
			tok.dtt = dttNumDatesuff
			tok.suffix = sep
		case sepHourSuff, sepMinuteSuff, sepSecondSuff:
			tok.dtt = dttNumTimesuff
			tok.suffix = sep
		case sepLocalTimeMark:
			tok.dtt = dttNumLocalTimeMark
			raw.addNumber(tok.num)
		default:
			r.fail()
			return false
		}
	case ttDayOfWeekToken:
		if raw.dayOfWeek != -1 {
			r.fail()
			return false
		}
		raw.dayOfWeek = tv
		tok.dtt = dttDayOfWeek
	case ttMonthToken:
		if raw.month != -1 {
			r.fail()
			return false
		}
		sep, ib, cb := s.getSeparatorToken()
		switch sep {
		case sepEnd:
			tok.dtt = dttMonthEnd
		case sepSpace:
			tok.dtt = dttMonthSpace
		case sepDate:
			tok.dtt = dttMonthDatesep
		case sepTime:
			if !raw.hasSameDateAndTimeSeparators {
				r.fail()
				return false
			}
			tok.dtt = dttMonthDatesep
		case sepDateOrOffset:
			if dateParsingStates[dps][dttMonthDatesep] == dsERROR && dateParsingStates[dps][dttMonthSpace] > dsERROR {
				s.idx, s.cur = ib, cb
				tok.dtt = dttMonthSpace
			} else {
				tok.dtt = dttMonthDatesep
			}
		default:
			r.fail()
			return false
		}
		raw.month = tv
	case ttEraToken:
		if r.era == -1 {
			r.fail()
			return false
		}
		r.era = tv
		tok.dtt = dttEra
	case ttTimeZoneToken:
		if r.flags&pfTimeZoneUsed != 0 {
			r.fail()
			return false
		}
		tok.dtt = dttTimeZone
		r.flags |= pfTimeZoneUsed | pfTimeZoneUtc
		r.tzOffset = 0
	case ttEndOfString:
		tok.dtt = dttEnd
	case ttAm, ttPm:
		if raw.timeMark != tmNotSet {
			r.fail()
			return false
		}
		raw.timeMark = tm(tv)
	case ttUnknownToken:
		if isLetter(s.cur) {
			r.failKind(failUnknownDateTimeWord)
			r.failureIndex = s.idx
			return false
		}
		if (s.cur == '-' || s.cur == '+') && r.flags&pfTimeZoneUsed == 0 {
			start := s.idx
			if off, ok := parseTimeZone(s); ok {
				r.tzOffset = off
				r.flags |= pfTimeZoneUsed
				return true
			}
			s.idx = start
		}
		if verifyValidPunctuation(s) {
			return true
		}
		r.fail()
		return false
	}
	return true
}

func verifyValidPunctuation(s *dtString) bool {
	switch s.at(s.idx) {
	case '#':
		first, second := false, false
		for i := 0; i < s.length(); i++ {
			c := s.v[i]
			switch c {
			case '#':
				if first {
					if second {
						return false
					}
					second = true
				} else {
					first = true
				}
			case 0:
				if !second {
					return false
				}
			default:
				if !isWhiteSpace(c) && (!first || second) {
					return false
				}
			}
		}
		if !second {
			return false
		}
		s.getNext()
		return true
	case 0:
		for _, c := range s.v[s.idx+1:] {
			if c != 0 {
				return false
			}
		}
		s.idx = s.length()
		return true
	}
	return false
}

// ---- terminal states ----

func getDayOfNN(r *result, styles Styles, raw *rawInfo) bool {
	if r.flags&pfHaveDate != 0 {
		r.fail()
		return false
	}
	n0, n1 := raw.num[0], raw.num[1]
	getDefaultYear(r, styles)
	// monthDayOrder == 6: month first.
	if setDateYMD(r, r.year, n0, n1) {
		r.flags |= pfHaveDate
		return true
	}
	r.fail()
	return false
}

func getDayOfNNN(r *result, raw *rawInfo) bool {
	if r.flags&pfHaveDate != 0 {
		r.fail()
		return false
	}
	n0, n1, n2 := raw.num[0], raw.num[1], raw.num[2]
	// ymdOrder == 1: M/d/y.
	if y, ok := tryAdjustYear(n2); ok && setDateYMD(r, y, n0, n1) {
		r.flags |= pfHaveDate
		return true
	}
	r.fail()
	return false
}

func getDayOfMN(r *result, styles Styles, raw *rawInfo) bool {
	if r.flags&pfHaveDate != 0 {
		r.fail()
		return false
	}
	// monthDayOrder is 6, not 7: the year-month reading does not apply.
	getDefaultYear(r, styles)
	if !setDateYMD(r, r.year, raw.month, raw.num[0]) {
		r.fail()
		return false
	}
	return true
}

func getDayOfNM(r *result, styles Styles, raw *rawInfo) bool {
	if r.flags&pfHaveDate != 0 {
		r.fail()
		return false
	}
	// monthDayOrder == 6 and yearMonthOrder == 4: "<number> <month>" is a year and a month.
	y, ok := tryAdjustYear(raw.num[0])
	if !ok || !setDateYMD(r, y, raw.month, 1) {
		r.fail()
		return false
	}
	return true
}

func getDayOfMNN(r *result, raw *rawInfo) bool {
	if r.flags&pfHaveDate != 0 {
		r.fail()
		return false
	}
	n0, n1 := raw.num[0], raw.num[1]
	// ymdOrder == 1.
	if y, ok := tryAdjustYear(n1); ok && isValidDay(y, raw.month, n0, r.era) {
		r.setDate(y, raw.month, n0)
		r.flags |= pfHaveDate
		return true
	}
	if y, ok := tryAdjustYear(n0); ok && isValidDay(y, raw.month, n1, r.era) {
		r.setDate(y, raw.month, n1)
		r.flags |= pfHaveDate
		return true
	}
	r.fail()
	return false
}

func getDayOfYNN(r *result, raw *rawInfo) bool {
	if r.flags&pfHaveDate != 0 {
		r.fail()
		return false
	}
	// ymdOrder is not 3 (y/d/m).
	if setDateYMD(r, raw.year, raw.num[0], raw.num[1]) {
		r.flags |= pfHaveDate
		return true
	}
	r.fail()
	return false
}

func getDayOfNNY(r *result, raw *rawInfo) bool {
	if r.flags&pfHaveDate != 0 {
		r.fail()
		return false
	}
	// ymdOrder == 1.
	if setDateYMD(r, raw.year, raw.num[0], raw.num[1]) {
		r.flags |= pfHaveDate
		return true
	}
	r.fail()
	return false
}

func getDayOfYMN(r *result, raw *rawInfo) bool {
	if r.flags&pfHaveDate != 0 {
		r.fail()
		return false
	}
	if setDateYMD(r, raw.year, raw.month, raw.num[0]) {
		r.flags |= pfHaveDate
		return true
	}
	r.fail()
	return false
}

func getDayOfYN(r *result, raw *rawInfo) bool {
	if r.flags&pfHaveDate != 0 {
		r.fail()
		return false
	}
	if setDateYMD(r, raw.year, raw.num[0], 1) {
		r.flags |= pfHaveDate
		return true
	}
	r.fail()
	return false
}

func getDayOfYM(r *result, raw *rawInfo) bool {
	if r.flags&pfHaveDate != 0 {
		r.fail()
		return false
	}
	if setDateYMD(r, raw.year, raw.month, 1) {
		r.flags |= pfHaveDate
		return true
	}
	r.fail()
	return false
}

func adjustHour(hour *int, mark tm) bool {
	switch mark {
	case tmAM:
		if *hour < 0 || *hour > 12 {
			return false
		}
		if *hour == 12 {
			*hour = 0
		}
	case tmNotSet:
	default:
		if *hour < 0 || *hour > 23 {
			return false
		}
		if *hour < 12 {
			*hour += 12
		}
	}
	return true
}

func getTimeOfN(r *result, raw *rawInfo) bool {
	if r.flags&pfHaveTime != 0 || raw.timeMark == tmNotSet {
		r.fail()
		return false
	}
	r.hour = raw.num[0]
	r.flags |= pfHaveTime
	return true
}

func getTimeOfNN(r *result, raw *rawInfo) bool {
	if r.flags&pfHaveTime != 0 {
		r.fail()
		return false
	}
	r.hour, r.minute = raw.num[0], raw.num[1]
	r.flags |= pfHaveTime
	return true
}

func getTimeOfNNN(r *result, raw *rawInfo) bool {
	if r.flags&pfHaveTime != 0 {
		r.fail()
		return false
	}
	r.hour, r.minute, r.second = raw.num[0], raw.num[1], raw.num[2]
	r.flags |= pfHaveTime
	return true
}

func getDateOfDSN(r *result, raw *rawInfo) bool {
	if raw.numCount != 1 || r.day != -1 {
		r.fail()
		return false
	}
	r.day = raw.num[0]
	return true
}

func getDateOfNDS(r *result, raw *rawInfo) bool {
	if r.month == -1 || r.year != -1 {
		r.fail()
		return false
	}
	y, ok := tryAdjustYear(raw.num[0])
	if !ok {
		r.year = -1
		r.fail()
		return false
	}
	r.year = y
	r.day = 1
	return true
}

func getDateOfNNDS(r *result, raw *rawInfo) bool {
	if r.flags&pfHaveYear != 0 {
		if r.flags&pfHaveMonth == 0 && r.flags&pfHaveDay == 0 {
			y, ok := tryAdjustYear(raw.year)
			r.year = y
			if !ok {
				r.year = -1
			}
			if ok && setDateYMD(r, r.year, raw.num[0], raw.num[1]) {
				return true
			}
		}
	} else if r.flags&pfHaveMonth != 0 && r.flags&pfHaveYear == 0 && r.flags&pfHaveDay == 0 {
		// ymdOrder != 0.
		if y, ok := tryAdjustYear(raw.num[1]); ok && setDateYMD(r, y, r.month, raw.num[0]) {
			return true
		}
	}
	r.fail()
	return false
}

func processDateTimeSuffix(r *result, raw *rawInfo, tok *token) bool {
	switch tok.suffix {
	case sepYearSuff:
		if r.flags&pfHaveYear != 0 {
			return false
		}
		r.flags |= pfHaveYear
		raw.year = tok.num
		r.year = tok.num
	case sepMonthSuff:
		if r.flags&pfHaveMonth != 0 {
			return false
		}
		r.flags |= pfHaveMonth
		raw.month = tok.num
		r.month = tok.num
	case sepDaySuff:
		if r.flags&pfHaveDay != 0 {
			return false
		}
		r.flags |= pfHaveDay
		r.day = tok.num
	case sepHourSuff:
		if r.flags&pfHaveHour != 0 {
			return false
		}
		r.flags |= pfHaveHour
		r.hour = tok.num
	case sepMinuteSuff:
		if r.flags&pfHaveMinute != 0 {
			return false
		}
		r.flags |= pfHaveMinute
		r.minute = tok.num
	case sepSecondSuff:
		if r.flags&pfHaveSecond != 0 {
			return false
		}
		r.flags |= pfHaveSecond
		r.second = tok.num
	}
	return true
}

func processTerminalState(dps ds, r *result, styles Styles, raw *rawInfo) bool {
	ok := true
	switch dps {
	case dsDX_NN:
		ok = getDayOfNN(r, styles, raw)
	case dsDX_NNN:
		ok = getDayOfNNN(r, raw)
	case dsDX_MN:
		ok = getDayOfMN(r, styles, raw)
	case dsDX_NM:
		ok = getDayOfNM(r, styles, raw)
	case dsDX_MNN:
		ok = getDayOfMNN(r, raw)
	case dsDX_DS:
	case dsDX_YNN:
		ok = getDayOfYNN(r, raw)
	case dsDX_NNY:
		ok = getDayOfNNY(r, raw)
	case dsDX_YMN:
		ok = getDayOfYMN(r, raw)
	case dsDX_YN:
		ok = getDayOfYN(r, raw)
	case dsDX_YM:
		ok = getDayOfYM(r, raw)
	case dsTX_N:
		ok = getTimeOfN(r, raw)
	case dsTX_NN:
		ok = getTimeOfNN(r, raw)
	case dsTX_NNN:
		ok = getTimeOfNNN(r, raw)
	case dsTX_TS:
	case dsDX_DSN:
		ok = getDateOfDSN(r, raw)
	case dsDX_NDS:
		ok = getDateOfNDS(r, raw)
	case dsDX_NNDS:
		ok = getDateOfNNDS(r, raw)
	}
	if !ok {
		return false
	}
	if dps > dsERROR {
		raw.numCount = 0
	}
	return true
}

func checkDefaultDateTime(r *result, styles Styles) bool {
	if r.flags&pfCaptureOffset != 0 && (r.month != -1 || r.day != -1) && (r.year == -1 || r.flags&pfYearDefault != 0) && r.flags&pfTimeZoneUsed != 0 {
		r.failKind(failMissingIncompleteDate)
		return false
	}
	if r.year == -1 || r.month == -1 || r.day == -1 {
		now := nowTicks(r, styles)
		ny, nm, nd := tzinfo.DateTime{Ticks: now}.Parts()
		if r.month == -1 && r.day == -1 {
			if r.year == -1 {
				if styles&NoCurrentDateDefault != 0 {
					r.year, r.month, r.day = 1, 1, 1
				} else {
					r.year, r.month, r.day = ny, nm, nd
				}
			} else {
				r.month, r.day = 1, 1
			}
		} else {
			if r.year == -1 {
				r.year = ny
			}
			if r.month == -1 {
				r.month = 1
			}
			if r.day == -1 {
				r.day = 1
			}
		}
	}
	if r.hour == -1 {
		r.hour = 0
	}
	if r.minute == -1 {
		r.minute = 0
	}
	if r.second == -1 {
		r.second = 0
	}
	if r.era == -1 {
		r.era = 0
	}
	return true
}

func tryAddTicks(t, d int64) (int64, bool) {
	n := t + d
	if n < 0 || n > maxTicks {
		return 0, false
	}
	return n, true
}

// tryParse is DateTimeParse.TryParse(ReadOnlySpan<char>, DateTimeFormatInfo, DateTimeStyles,
// ref DateTimeResult).
func tryParse(v []uint16, styles Styles, r *result) bool {
	if len(v) == 0 {
		r.fail()
		return false
	}
	dps := dsBEGIN
	reachedTerminal := false
	tok := token{suffix: sepUnk}
	raw := rawInfo{month: -1, year: -1, dayOfWeek: -1, era: -1, timeMark: tmNotSet, fraction: -1}
	raw.hasSameDateAndTimeSeparators = false // "/" vs ":"
	r.era = 0
	s := &dtString{v: v, idx: -1}
	s.getNext()
	for {
		if !lex(dps, s, &tok, &raw, r, styles) {
			return false
		}
		if tok.dtt != dttUnk {
			if tok.suffix != sepUnk {
				if !processDateTimeSuffix(r, &raw, &tok) {
					r.fail()
					return false
				}
				tok.suffix = sepUnk
			}
			if tok.dtt == dttNumLocalTimeMark {
				if dps == dsD_YNd || dps == dsD_YN {
					return parseISO8601(&raw, s, styles, r)
				}
				r.fail()
				return false
			}
			dps = dateParsingStates[dps][tok.dtt]
			if dps == dsERROR {
				r.fail()
				return false
			}
			if dps > dsERROR {
				if !processTerminalState(dps, r, styles, &raw) {
					return false
				}
				reachedTerminal = true
				dps = dsBEGIN
			}
		}
		if tok.dtt == dttEnd || tok.dtt == dttNumEnd || tok.dtt == dttMonthEnd {
			break
		}
	}
	if !reachedTerminal {
		r.fail()
		return false
	}
	// AdjustTimeMark: the invariant AM/PM designators are both non-empty.
	if !adjustHour(&r.hour, raw.timeMark) {
		r.fail()
		return false
	}
	timeOnly := r.year == -1 && r.month == -1 && r.day == -1
	if !checkDefaultDateTime(r, styles) {
		return false
	}
	if r.era != 0 && r.era != 1 {
		r.failKind(failBadDateTimeCalendar)
		return false
	}
	ticks, ok := tryCreate(r.year, r.month, r.day, r.hour, r.minute, r.second)
	if !ok {
		r.failKind(failBadDateTimeCalendar)
		return false
	}
	if raw.fraction > 0 {
		if ticks, ok = tryAddTicks(ticks, int64(math.RoundToEven(raw.fraction*10_000_000))); !ok {
			r.fail()
			return false
		}
	}
	if raw.dayOfWeek != -1 && raw.dayOfWeek != int((ticks/ticksPerDay+1)%7) {
		r.failKind(failBadDayOfWeek)
		return false
	}
	r.parsedDate = ticks
	return determineTimeZoneAdjustments(r, styles, timeOnly)
}

func determineTimeZoneAdjustments(r *result, styles Styles, timeOnly bool) bool {
	if r.flags&pfCaptureOffset != 0 {
		return dateTimeOffsetTimeZonePostProcessing(r, styles)
	}
	if r.tzOffset < -maxOffset || r.tzOffset > maxOffset {
		r.failKind(failOffsetOutOfRange)
		return false
	}
	if r.flags&pfTimeZoneUsed == 0 {
		if styles&AssumeLocal != 0 {
			if styles&AdjustToUniversal == 0 {
				r.kind = tzinfo.Local
				return true
			}
			r.flags |= pfTimeZoneUsed
			r.tzOffset = tzinfo.LocalOffset(r.parsedDate)
		} else {
			if styles&AssumeUniversal == 0 {
				return true
			}
			if styles&AdjustToUniversal != 0 {
				r.kind = tzinfo.Utc
				return true
			}
			r.flags |= pfTimeZoneUsed
			r.tzOffset = 0
		}
	}
	if styles&RoundtripKind != 0 && r.flags&pfTimeZoneUtc != 0 {
		r.kind = tzinfo.Utc
		return true
	}
	if styles&AdjustToUniversal != 0 {
		return adjustTimeZoneToUniversal(r)
	}
	return adjustTimeZoneToLocal(r, timeOnly)
}

func dateTimeOffsetTimeZonePostProcessing(r *result, styles Styles) bool {
	if r.flags&pfTimeZoneUsed == 0 {
		if styles&AssumeUniversal != 0 {
			r.tzOffset = 0
		} else {
			r.tzOffset = tzinfo.LocalOffset(r.parsedDate)
		}
	}
	off := r.tzOffset
	utc := r.parsedDate - off
	if utc < 0 || utc > maxTicks {
		r.failKind(failUTCOutOfRange)
		return false
	}
	if off < -maxOffset || off > maxOffset {
		r.failKind(failOffsetOutOfRange)
		return false
	}
	if styles&AdjustToUniversal != 0 {
		if r.flags&pfTimeZoneUsed == 0 && styles&AssumeUniversal == 0 {
			ok := adjustTimeZoneToUniversal(r)
			r.tzOffset = 0
			return ok
		}
		r.parsedDate = utc
		r.kind = tzinfo.Utc
		r.tzOffset = 0
	}
	return true
}

func adjustTimeZoneToUniversal(r *result) bool {
	t := r.parsedDate - r.tzOffset
	if t < 0 {
		t += ticksPerDay
	}
	if t < 0 || t > maxTicks {
		r.failKind(failDateOutOfRange)
		return false
	}
	r.parsedDate, r.kind = t, tzinfo.Utc
	return true
}

func adjustTimeZoneToLocal(r *result, timeOnly bool) bool {
	t := r.parsedDate
	if t < ticksPerDay {
		t -= r.tzOffset
		at := r.parsedDate
		if timeOnly {
			u := utcNowTicks()
			at = u + tzinfo.LocalOffsetFromUtc(u)
		}
		t += tzinfo.LocalOffset(at)
		if t < 0 {
			t += ticksPerDay
		}
	} else {
		t -= r.tzOffset
		if t < 0 || t > maxTicks {
			t += tzinfo.LocalOffset(r.parsedDate)
		} else {
			t += tzinfo.LocalOffsetFromUtc(t)
		}
	}
	if t < 0 || t > maxTicks {
		r.parsedDate = 0
		r.failKind(failDateOutOfRange)
		return false
	}
	r.parsedDate, r.kind = t, tzinfo.Local
	return true
}

func parseDigits(s *dtString, digitLen int) (int, bool) {
	if digitLen == 1 {
		return parseDigitsRange(s, 1, 2)
	}
	return parseDigitsRange(s, digitLen, digitLen)
}

func parseDigitsRange(s *dtString, minLen, maxLen int) (int, bool) {
	n, start, i := 0, s.idx, 0
	for ; i < maxLen; i++ {
		if !s.getNextDigit() {
			s.idx--
			break
		}
		n = n*10 + s.getDigit()
	}
	if i < minLen {
		s.idx = start
		return n, false
	}
	return n, true
}

func parseISO8601(raw *rawInfo, s *dtString, styles Styles, r *result) bool {
	s.idx--
	second := 0
	frac := 0.0
	s.skipWhiteSpaces()
	hour, ok := parseDigits(s, 2)
	if !ok {
		r.fail()
		return false
	}
	s.skipWhiteSpaces()
	if !s.match(':') {
		r.fail()
		return false
	}
	s.skipWhiteSpaces()
	minute, ok := parseDigits(s, 2)
	if !ok {
		r.fail()
		return false
	}
	s.skipWhiteSpaces()
	if s.match(':') {
		s.skipWhiteSpaces()
		if second, ok = parseDigits(s, 2); !ok {
			r.fail()
			return false
		}
		if s.match('.') || s.match(',') {
			if frac, ok = parseFraction(s); !ok {
				r.fail()
				return false
			}
			s.idx--
		}
		s.skipWhiteSpaces()
	}
	if s.getNext() {
		switch s.getChar() {
		case '+', '-':
			r.flags |= pfTimeZoneUsed
			off, ok := parseTimeZone(s)
			if !ok {
				r.fail()
				return false
			}
			r.tzOffset = off
			s.idx--
		case 'Z', 'z':
			r.flags |= pfTimeZoneUsed | pfTimeZoneUtc
			r.tzOffset = 0
		default:
			s.idx--
		}
		s.skipWhiteSpaces()
		if s.match('#') {
			if !verifyValidPunctuation(s) {
				r.fail()
				return false
			}
			s.skipWhiteSpaces()
		}
		if s.match(0) && !verifyValidPunctuation(s) {
			r.fail()
			return false
		}
		if s.getNext() {
			r.fail()
			return false
		}
	}
	if r.era != 0 && r.era != 1 {
		r.failKind(failBadDateTimeCalendar)
		return false
	}
	ticks, ok := tryCreate(raw.year, raw.num[0], raw.num[1], hour, minute, second)
	if !ok {
		r.failKind(failBadDateTimeCalendar)
		return false
	}
	if ticks, ok = tryAddTicks(ticks, int64(math.RoundToEven(frac*10_000_000))); !ok {
		r.fail()
		return false
	}
	r.parsedDate = ticks
	return determineTimeZoneAdjustments(r, styles, false)
}

// ---- public API ----

func newResult(flags parseFlags) result {
	return result{year: -1, month: -1, day: -1, era: -1, flags: flags}
}

// run calls tryParse, turning the .NET exceptions it can raise (an index past the end of the
// input, a full number buffer) into failures with their exception type.
func run(s string, styles Styles, flags parseFlags) (r result, ok bool, exType string) {
	r = newResult(flags)
	defer func() {
		if p := recover(); p != nil {
			switch p.(type) {
			case indexOutOfRange:
				ok, exType = false, "IndexOutOfRangeException"
			case invalidOperation:
				ok, exType = false, "InvalidOperationException"
			default:
				panic(p)
			}
		}
	}()
	ok = tryParse(utf16.Encode([]rune(s)), styles, &r)
	return r, ok, ""
}

// Offset is a parsed DateTimeOffset: clock ticks and offset ticks.
type Offset struct {
	Ticks, Offset int64
}

// Time converts to a time.Time in a fixed zone with the parsed offset.
func (o Offset) Time() time.Time {
	return ticksToTime(o.Ticks - o.Offset).In(time.FixedZone("", int(o.Offset/10_000_000)))
}

const epochTicks int64 = 621_355_968_000_000_000

func ticksToTime(ticks int64) time.Time {
	d := ticks - epochTicks
	sec, rem := d/10_000_000, d%10_000_000
	if rem < 0 {
		sec--
		rem += 10_000_000
	}
	return time.Unix(sec, rem*100).UTC()
}

func validateOffsetStyles(styles Styles) Styles {
	return styles &^ (RoundtripKind | AssumeLocal)
}

// TryParseOffset is DateTimeOffset.TryParse(s, CultureInfo.InvariantCulture, styles, out _).
func TryParseOffset(s string, styles Styles) (Offset, bool) {
	r, ok, ex := run(s, validateOffsetStyles(styles), pfCaptureOffset)
	if ex != "" || !ok {
		return Offset{}, false
	}
	return Offset{r.parsedDate, r.tzOffset}, true
}

// ParseOffset is DateTimeOffset.Parse(s, CultureInfo.InvariantCulture, styles).
func ParseOffset(s string, styles Styles) (Offset, error) {
	r, ok, ex := run(s, validateOffsetStyles(styles), pfCaptureOffset)
	if ex != "" {
		return Offset{}, dotnet.NewException(ex, exMessage(ex))
	}
	if !ok {
		return Offset{}, parseException(s, &r)
	}
	return Offset{r.parsedDate, r.tzOffset}, nil
}

// DateTime is a parsed System.DateTime.
type DateTime = tzinfo.DateTime

// ParseDateTime is DateTime.Parse(s, CultureInfo.InvariantCulture, styles).
func ParseDateTime(s string, styles Styles) (DateTime, error) {
	r, ok, ex := run(s, styles, 0)
	if ex != "" {
		return DateTime{}, dotnet.NewException(ex, exMessage(ex))
	}
	if !ok {
		return DateTime{}, parseException(s, &r)
	}
	return DateTime{Ticks: r.parsedDate, Kind: r.kind}, nil
}

func exMessage(ex string) string {
	if ex == "IndexOutOfRangeException" {
		return "Index was outside the bounds of the array."
	}
	return "Internal Error in DateTime and Calendar operations."
}

func parseException(s string, r *result) error {
	var msg string
	switch r.failure {
	case failBadDateTimeCalendar:
		msg = "The DateTime represented by the string '" + s + "' is not supported in calendar 'System.Globalization.GregorianCalendar'."
	case failBadDayOfWeek:
		msg = "String '" + s + "' was not recognized as a valid DateTime because the day of week was incorrect."
	case failDateOutOfRange:
		msg = "The DateTime represented by the string '" + s + "' is out of range."
	case failMissingIncompleteDate:
		msg = "There must be at least a partial date with a year present in the input string '" + s + "'."
	case failOffsetOutOfRange:
		msg = "The time zone offset of string '" + s + "' must be within plus or minus 14 hours."
	case failUnknownDateTimeWord:
		msg = "The string '" + s + "' was not recognized as a valid DateTime. There is an unknown word starting at index '" + itoa(r.failureIndex) + "'."
	case failUTCOutOfRange:
		msg = "The UTC representation of the date '" + s + "' falls outside the year range 1-9999."
	default:
		msg = "String '" + s + "' was not recognized as a valid DateTime."
	}
	return dotnet.NewException("FormatException", msg)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}
