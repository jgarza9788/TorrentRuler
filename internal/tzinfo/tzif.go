package tzinfo

import (
	"encoding/binary"
	"unicode"
	"unicode/utf16"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

type tzifType struct {
	utcOffset int64 // ticks
	isDst     bool
	abbrIndex int
}

type tzifRaw struct {
	dts         []DateTime
	typeOfLocal []byte
	types       []tzifType
	abbrevLen16 int      // UTF-16 length of the decoded abbreviation block
	abbrevs     []uint16 // decoded abbreviation block
	posix       string   // footer; "" when absent
	hasPosix    bool
}

func indexOutOfRange() {
	throw("IndexOutOfRangeException", "Index was outside the bounds of the array.")
}

func argOutOfRange() {
	throw("ArgumentOutOfRangeException", "Specified argument was out of the range of valid values.")
}

// readInt32 is TZif_ToInt32: AsSpan(start) then ReadInt32BigEndian, both of
// which throw ArgumentOutOfRangeException when out of bounds.
func readInt32(data []byte, start int) int32 {
	if start < 0 || start > len(data) || len(data)-start < 4 {
		argOutOfRange()
	}
	return int32(binary.BigEndian.Uint32(data[start:]))
}

func readInt64(data []byte, start int) int64 {
	if start < 0 || start > len(data) || len(data)-start < 8 {
		argOutOfRange()
	}
	return int64(binary.BigEndian.Uint64(data[start:]))
}

const (
	tzV1 = 0
	tzV2 = 2
	tzV3 = 3
)

type tzifHead struct {
	version                                                            int
	isGmtCount, isStdCount, leapCount, timeCount, typeCount, charCount uint32
}

func newTzifHead(data []byte, index int) tzifHead {
	if len(data) < 44 {
		throw("ArgumentException", "bad data (Parameter 'data')")
	}
	if uint32(readInt32(data, index)) != 0x545A6966 {
		throw("ArgumentException", "Bad data in TZif file. (Parameter 'data')")
	}
	var h tzifHead
	if index+4 >= len(data) || index+4 < 0 {
		indexOutOfRange()
	}
	switch data[index+4] {
	case '3':
		h.version = tzV3
	case '2':
		h.version = tzV2
	default:
		h.version = tzV1
	}
	h.isGmtCount = uint32(readInt32(data, index+20))
	h.isStdCount = uint32(readInt32(data, index+24))
	h.leapCount = uint32(readInt32(data, index+28))
	h.timeCount = uint32(readInt32(data, index+32))
	h.typeCount = uint32(readInt32(data, index+36))
	h.charCount = uint32(readInt32(data, index+40))
	return h
}

// unixTimeToDateTime is TZif_UnixTimeToDateTime.
func unixTimeToDateTime(unix int64) DateTime {
	if unix < -62135596800 {
		return MinValue
	}
	if unix > 253402300799 {
		return MaxValue
	}
	return DateTime{(unix + 62135596800) * TicksPerSecond, Utc}
}

func at(data []byte, i int) byte {
	if i < 0 || i >= len(data) {
		indexOutOfRange()
	}
	return data[i]
}

// parseRaw is TZif_ParseRaw.
func parseRaw(data []byte) *tzifRaw {
	num := 0
	h := newTzifHead(data, num)
	num += 44
	size := 4
	if h.version != tzV1 {
		num += int(int32(uint32(size)*h.timeCount + h.timeCount + 6*h.typeCount + uint32(size+4)*h.leapCount + h.isStdCount + h.isGmtCount + h.charCount))
		h = newTzifHead(data, num)
		num += 44
		size = 8
	}
	if int32(h.timeCount) < 0 || int32(h.typeCount) < 0 {
		throw("OverflowException", "Arithmetic operation resulted in an overflow.")
	}
	r := &tzifRaw{
		dts:         make([]DateTime, h.timeCount),
		typeOfLocal: make([]byte, h.timeCount),
		types:       make([]tzifType, h.typeCount),
	}
	for i := range r.dts {
		var unix int64
		if h.version == tzV1 {
			unix = int64(readInt32(data, num))
		} else {
			unix = readInt64(data, num)
		}
		r.dts[i] = unixTimeToDateTime(unix)
		num += size
	}
	for i := range r.typeOfLocal {
		r.typeOfLocal[i] = at(data, num)
		num++
	}
	for k := range r.types {
		if num < 0 || len(data) < num+6 {
			throw("ArgumentException", "Invalid TZif file. (Parameter 'data')")
		}
		r.types[k] = tzifType{
			utcOffset: int64(readInt32(data, num)) * TicksPerSecond,
			isDst:     data[num+4] != 0,
			abbrIndex: int(data[num+5]),
		}
		num += 6
	}
	cc := int(int32(h.charCount))
	if cc < 0 || num < 0 || num > len(data) || len(data)-num < cc {
		argOutOfRange()
	}
	r.abbrevs = utf16.Encode([]rune(dotnet.DecodeUTF8(data[num:num+cc], false)))
	r.abbrevLen16 = len(r.abbrevs)
	num += cc
	num += int(h.leapCount) * (size + 4)
	num += int(min(h.isStdCount, h.typeCount))
	num += int(min(h.isGmtCount, h.typeCount))
	if h.version != tzV1 {
		b := at(data, num)
		num++
		if b == '\n' && at(data, len(data)-1) == '\n' {
			n := len(data) - num - 1
			if n < 0 || num > len(data) {
				argOutOfRange()
			}
			r.posix = dotnet.DecodeUTF8(data[num:num+n], false)
			r.hasPosix = true
		}
	}
	return r
}

// checkAbbreviation mirrors TZif_GetZoneAbbreviation's bounds behaviour:
// string.IndexOf('\0', index) throws when index > Length.
func (r *tzifRaw) checkAbbreviation(index int) {
	if index > r.abbrevLen16 {
		argOutOfRange()
	}
}

func calculateTransitionOffsetFromBase(transition, base int64) int64 {
	res := transition - base
	if res%TicksPerMinute != 0 {
		h, m, _ := timeSpanParts(res)
		res = h*TicksPerHour + m*TicksPerMinute
	}
	return res
}

func earlyDateTransitionType(types []tzifType) tzifType {
	for _, t := range types {
		if !t.isDst {
			return t
		}
	}
	if len(types) != 0 {
		return types[0]
	}
	throw("InvalidTimeZoneException", "There are no ttinfo structures in the tzfile.  At least one ttinfo structure is required in order to construct a TimeZoneInfo object.")
	return tzifType{}
}

func typeAt(types []tzifType, typeOfLocal []byte, i int) tzifType {
	if i < 0 || i >= len(typeOfLocal) {
		indexOutOfRange()
	}
	k := int(typeOfLocal[i])
	if k >= len(types) {
		indexOutOfRange()
	}
	return types[k]
}

// generateAdjustmentRules is TZif_GenerateAdjustmentRules.
func generateAdjustmentRules(base int64, r *tzifRaw) []*AdjustmentRule {
	dts := r.dts
	if len(dts) == 0 {
		return nil
	}
	var list []*AdjustmentRule
	index := 0
	for index <= len(dts) {
		for index < len(dts) && dts[index].Ticks == MinValue.Ticks {
			index++
		}
		var rule *AdjustmentRule
		if len(list) == 0 && index < len(dts) {
			t := earlyDateTransitionType(r.types)
			off := calculateTransitionOffsetFromBase(t.utcOffset, base)
			var dd, bd int64
			if t.isDst {
				dd = off
			} else {
				bd = off
			}
			rule = createAdjustmentRule(MinValue, dts[index].Add(-1), dd, defaultTransition, defaultTransition, bd, true)
		} else if index < len(dts) {
			start := dts[index-1]
			t := typeAt(r.types, r.typeOfLocal, index-1)
			end := dts[index]
			off := calculateTransitionOffsetFromBase(t.utcOffset, base)
			var dd, bd int64
			ts := defaultTransition
			if t.isDst {
				dd = off
				ts = daylightRuleMarker
			} else {
				bd = off
			}
			rule = createAdjustmentRule(start, end.Add(-1), dd, ts, defaultTransition, bd, true)
		} else {
			if index-1 < 0 || index-1 >= len(dts) {
				indexOutOfRange()
			}
			start := dts[index-1]
			if r.hasPosix && r.posix != "" {
				rule = createAdjustmentRuleForPosixFormat(r.posix, start, base)
			}
			if rule == nil {
				t := typeAt(r.types, r.typeOfLocal, index-1)
				off := calculateTransitionOffsetFromBase(t.utcOffset, base)
				var dd, bd int64
				if t.isDst {
					dd = off
				} else {
					bd = off
				}
				rule = createAdjustmentRule(start, MaxValue, dd, defaultTransition, defaultTransition, bd, true)
			}
		}
		if !isValidAdjustmentRuleOffset(base, rule) {
			rule = normalizeAdjustmentRuleOffset(base, rule)
		}
		list = append(list, rule)
		index++
	}
	if len(list) == 0 {
		return nil
	}
	return list
}

// --- POSIX TZ footer -------------------------------------------------------

type span = []uint16

func toSpan(s string) span { return utf16.Encode([]rune(s)) }

func spanString(s span) string { return string(utf16.Decode(s)) }

func isDigitChar(c uint16) bool { return unicode.IsDigit(rune(c)) && !(c >= 0xD800 && c <= 0xDFFF) }

func parsePosixString(p span, index *int, brk func(uint16) bool) span {
	start := *index
	for *index < len(p) {
		if brk(p[*index]) {
			break
		}
		*index++
	}
	return p[start:*index]
}

func parsePosixName(p span, index *int) span {
	if *index < len(p) && p[*index] == '<' {
		*index++
		r := parsePosixString(p, index, func(c uint16) bool { return c == '>' })
		if *index < len(p) && p[*index] == '>' {
			*index++
		}
		return r
	}
	return parsePosixString(p, index, func(c uint16) bool { return isDigitChar(c) || c == '+' || c == '-' || c == ',' })
}

func parsePosixOffset(p span, index *int) span {
	return parsePosixString(p, index, func(c uint16) bool { return !isDigitChar(c) && c != '+' && c != '-' && c != ':' })
}

func parsePosixDateTime(p span, index *int) (date, time span) {
	date = parsePosixString(p, index, func(c uint16) bool { return c == '/' || c == ',' })
	if *index < len(p) && p[*index] == '/' {
		*index++
		time = parsePosixString(p, index, func(c uint16) bool { return c == ',' })
	}
	return
}

type posixParts struct {
	stdName, stdOffset, dstName, dstOffset, start, startTime, end, endTime span
}

func parsePosixFormat(s string) (posixParts, bool) {
	p := toSpan(s)
	var r posixParts
	index := 0
	r.stdName = parsePosixName(p, &index)
	r.stdOffset = parsePosixOffset(p, &index)
	r.dstName = parsePosixName(p, &index)
	if len(r.dstName) != 0 {
		r.dstOffset = parsePosixOffset(p, &index)
		if index < len(p) && p[index] == ',' {
			index++
			r.start, r.startTime = parsePosixDateTime(p, &index)
			if index < len(p) && p[index] == ',' {
				index++
				r.end, r.endTime = parsePosixDateTime(p, &index)
			}
		}
	}
	return r, len(r.stdName) != 0 && len(r.stdOffset) != 0
}

// parseOffsetString is TZif_ParseOffsetString; ok=false is "null".
func parseOffsetString(off span) (int64, bool) {
	if len(off) == 0 {
		return 0, false
	}
	neg := off[0] == '-'
	if neg || off[0] == '+' {
		off = off[1:]
	}
	var v int64
	ok := false
	if n, good := dotnet.ParseInt32(spanString(off)); good && isASCIISpan(off) {
		v, ok = int64(n)*TicksPerHour, true
	} else if t, good := parseTimeSpanG(off); good {
		v, ok = t, true
	}
	if ok && neg {
		v = -v
	}
	return v, ok
}

func isASCIISpan(s span) bool {
	for _, c := range s {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// parseTimeSpanG approximates TimeSpan.TryParseExact(s, "g", Invariant):
// [ws][-][d.]h:mm[:ss[.fffffff]][ws] or [ws][-]d[ws] (days), components in
// range. POSIX TZ strings only ever carry the h:mm[:ss] forms.
func parseTimeSpanG(s span) (int64, bool) {
	str := spanString(s)
	i, n := 0, len(str)
	for i < n && isWS(str[i]) {
		i++
	}
	for n > i && isWS(str[n-1]) {
		n--
	}
	str = str[i:n]
	neg := false
	if len(str) > 0 && str[0] == '-' {
		neg = true
		str = str[1:]
	}
	num := func() (int64, int, bool) {
		j := 0
		var v int64
		for j < len(str) && str[j] >= '0' && str[j] <= '9' {
			v = v*10 + int64(str[j]-'0')
			if v > 1<<40 {
				return 0, 0, false
			}
			j++
		}
		if j == 0 {
			return 0, 0, false
		}
		str = str[j:]
		return v, j, true
	}
	first, _, ok := num()
	if !ok {
		return 0, false
	}
	if len(str) == 0 {
		// days only
		if first > 10675199 {
			return 0, false
		}
		v := first * TicksPerDay
		if neg {
			v = -v
		}
		return v, true
	}
	var days, hours int64
	if str[0] == '.' {
		str = str[1:]
		days = first
		h, _, ok := num()
		if !ok {
			return 0, false
		}
		hours = h
	} else {
		hours = first
	}
	if len(str) == 0 || str[0] != ':' {
		return 0, false
	}
	str = str[1:]
	mins, _, ok := num()
	if !ok {
		return 0, false
	}
	var secs, frac int64
	if len(str) > 0 && str[0] == ':' {
		str = str[1:]
		s2, _, ok := num()
		if !ok {
			return 0, false
		}
		secs = s2
		if len(str) > 0 && str[0] == '.' {
			str = str[1:]
			f, digits, ok := num()
			if !ok || digits > 7 {
				return 0, false
			}
			for k := digits; k < 7; k++ {
				f *= 10
			}
			frac = f
		}
	}
	if len(str) != 0 || hours > 23 || mins > 59 || secs > 59 || days > 10675199 {
		return 0, false
	}
	v := days*TicksPerDay + hours*TicksPerHour + mins*TicksPerMinute + secs*TicksPerSecond + frac
	if neg {
		v = -v
	}
	return v, true
}

func isWS(c byte) bool { return c == ' ' || (c >= '\t' && c <= '\r') }

// parseTimeOfDay is ParseTimeOfDay.
func parseTimeOfDay(time span) DateTime {
	if ts, ok := parseOffsetString(time); ok {
		h, m, s := timeSpanParts(ts)
		ts = h*TicksPerHour + m*TicksPerMinute + s*TicksPerSecond
		base := DateTime{0, Unspecified}
		if ts < 0 {
			base = DateTime{TicksPerDay, Unspecified}
		}
		return base.Add(ts)
	}
	return DateTime{2 * TicksPerHour, Unspecified}
}

func parseMDateRule(r span) (month, week, dow int, ok bool) {
	if r[0] == 'M' {
		dot := indexOf(r, '.')
		if dot > 0 {
			rest := r[dot+1:]
			dot2 := indexOf(rest, '.')
			if dot2 > 0 {
				m, ok1 := parseIntSpan(r[1:dot])
				if ok1 {
					w, ok2 := parseIntSpan(rest[:dot2])
					if ok2 {
						d, ok3 := parseIntSpan(rest[dot2+1:])
						if ok3 {
							return m, w, d, true
						}
					}
				}
			}
		}
	}
	return 0, 0, 0, false
}

func parseIntSpan(s span) (int, bool) {
	if !isASCIISpan(s) {
		return 0, false
	}
	v, ok := dotnet.ParseInt32(spanString(s))
	return int(v), ok
}

func indexOf(s span, c uint16) int {
	for i, x := range s {
		if x == c {
			return i
		}
	}
	return -1
}

// createTransitionTimeFromPosixRule; ok=false is "null".
func createTransitionTimeFromPosixRule(date, time span) (TransitionTime, bool) {
	if len(date) == 0 {
		return TransitionTime{}, false
	}
	if date[0] == 'M' {
		month, week, dow, ok := parseMDateRule(date)
		if !ok {
			throw("InvalidTimeZoneException", "'"+spanString(date)+"' is not a valid POSIX-TZ-environment-variable MDate rule.  A valid rule has the format 'Mm.w.d'.")
		}
		return CreateFloatingDateRule(parseTimeOfDay(time), month, week, dow), true
	}
	if date[0] != 'J' {
		if n, ok := parseIntSpan(date); ok && n < 59 {
			var month, day int
			if n <= 30 {
				month, day = 1, n+1
			} else {
				month, day = 2, n-30
			}
			return CreateFixedDateRule(parseTimeOfDay(time), month, day), true
		}
		return TransitionTime{}, false
	}
	month, day := parseJulianDay(date)
	return CreateFixedDateRule(parseTimeOfDay(time), month, day), true
}

func parseJulianDay(date span) (int, int) {
	i := 1
	if i >= len(date) || date[i] < '0' || date[i] > '9' {
		throw("InvalidTimeZoneException", "Invalid Julian day in POSIX strings.")
	}
	n := 0
	for i < len(date) && date[i] >= '0' && date[i] <= '9' {
		n = n*10 + int(date[i]-'0')
		if n > 1<<30 {
			n = 1 << 30
		}
		i++
	}
	if n == 0 || n > daysToMonth365[12] {
		throw("InvalidTimeZoneException", "Invalid Julian day in POSIX strings.")
	}
	m := 1
	for m < len(daysToMonth365) && n > daysToMonth365[m] {
		m++
	}
	return m, n - daysToMonth365[m-1]
}

// createAdjustmentRuleForPosixFormat; nil is "null".
func createAdjustmentRuleForPosixFormat(posix string, start DateTime, base int64) *AdjustmentRule {
	p, ok := parsePosixFormat(posix)
	if !ok {
		return nil
	}
	std, ok := parseOffsetString(p.stdOffset)
	if !ok {
		return nil
	}
	off := calculateTransitionOffsetFromBase(-std, base)
	if len(p.dstName) != 0 {
		var dd int64
		if d, ok := parseOffsetString(p.dstOffset); !ok {
			dd = TicksPerHour
		} else {
			dd = calculateTransitionOffsetFromBase(-d, base)
			dd = calculateTransitionOffsetFromBase(dd, off)
		}
		ts, ok1 := createTransitionTimeFromPosixRule(p.start, p.startTime)
		te, ok2 := createTransitionTimeFromPosixRule(p.end, p.endTime)
		if !ok1 || !ok2 {
			return nil
		}
		return createAdjustmentRule(start, MaxValue, dd, ts, te, off, false)
	}
	return createAdjustmentRule(start, MaxValue, 0, defaultTransition, defaultTransition, off, true)
}
