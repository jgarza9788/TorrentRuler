// Package cron is a port of Cronos 0.10.0 (CronExpression.Parse with
// CronFormat.Standard and GetNextOccurrence(DateTime, TimeZoneInfo)),
// including its handling of daylight-saving transitions through the .NET
// TimeZoneInfo semantics in package tzinfo.
package cron

import (
	"fmt"
	"strconv"
	"unicode/utf16"

	"github.com/jgarza9788/torrentruler/internal/tzinfo"
)

type flag uint8

const (
	flagDayOfMonthLast flag = 1
	flagDayOfWeekLast  flag = 2
	flagInterval       flag = 4
	flagNearestWeekday flag = 8
	flagNthDayOfWeek   flag = 0x10
)

// Expression is a parsed CronExpression.
type Expression struct {
	second          int64
	minute          int64
	hour            int32
	dayOfMonth      int32
	month           int16
	dayOfWeek       uint8
	nthDayOfWeek    uint8
	lastMonthOffset uint8
	flags           flag
}

// FormatError is CronFormatException.
type FormatError struct{ Msg string }

func (e *FormatError) Error() string { return e.Msg }

const baseMessage = "The given cron expression has an invalid format."

type field struct {
	name              string
	first, last       int
	names             []int
	canDefineInterval bool
	allBits           int64
}

func newField(name string, first, last int, names []int, interval bool) *field {
	f := &field{name: name, first: first, last: last, names: names, canDefineInterval: interval}
	for i := first; i <= last; i++ {
		f.allBits |= 1 << i
	}
	return f
}

func packName(s string) int { return int(s[0]) | int(s[1])<<8 | int(s[2])<<16 }

var (
	monthNames     = []int{0, packName("JAN"), packName("FEB"), packName("MAR"), packName("APR"), packName("MAY"), packName("JUN"), packName("JUL"), packName("AUG"), packName("SEP"), packName("OCT"), packName("NOV"), packName("DEC")}
	dayOfWeekNames = []int{packName("SUN"), packName("MON"), packName("TUE"), packName("WED"), packName("THU"), packName("FRI"), packName("SAT"), packName("SUN")}

	fDaysOfWeek  = newField("Days of week", 0, 7, dayOfWeekNames, false)
	fMonths      = newField("Months", 1, 12, monthNames, false)
	fDaysOfMonth = newField("Days of month", 1, 31, nil, false)
	fHours       = newField("Hours", 0, 23, nil, true)
	fMinutes     = newField("Minutes", 0, 59, nil, true)
	fSeconds     = newField("Seconds", 0, 59, nil, true)
)

var yearly, weekly, monthly, daily, hourly, everyMinute, everySecond *Expression

func init() {
	yearly = mustParse("0 0 1 1 *")
	weekly = mustParse("0 0 * * 0")
	monthly = mustParse("0 0 1 * *")
	daily = mustParse("0 0 * * *")
	hourly = mustParse("0 * * * *")
	everyMinute = mustParse("* * * * *")
	everySecond = &Expression{second: fSeconds.allBits, minute: fMinutes.allBits, hour: int32(fHours.allBits), dayOfMonth: int32(fDaysOfMonth.allBits), month: int16(fMonths.allBits), dayOfWeek: uint8(fDaysOfWeek.allBits), flags: flagInterval}
}

func mustParse(s string) *Expression {
	e, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return e
}

type parser struct {
	s []uint16
	p int
}

func (p *parser) cur() uint16 {
	if p.p < len(p.s) {
		return p.s[p.p]
	}
	return 0
}

func (p *parser) at(i int) uint16 {
	if i >= 0 && i < len(p.s) {
		return p.s[i]
	}
	return 0
}

type parsePanic struct{ err *FormatError }

func charString(c uint16) string { return string(utf16.Decode([]uint16{c})) }

func throwField(f *field, format string, args ...any) {
	panic(parsePanic{&FormatError{baseMessage + " " + f.name + ": " + fmt.Sprintf(format, args...)}})
}

func throwPlain(format string, args ...any) {
	panic(parsePanic{&FormatError{baseMessage + " " + fmt.Sprintf(format, args...)}})
}

// Parse is CronExpression.Parse(expression, CronFormat.Standard).
func Parse(expression string) (e *Expression, err error) {
	defer func() {
		if r := recover(); r != nil {
			if pp, ok := r.(parsePanic); ok {
				e, err = nil, pp.err
				return
			}
			panic(r)
		}
	}()
	p := &parser{s: utf16.Encode([]rune(expression))}
	return p.parse(), nil
}

func (p *parser) parse() *Expression {
	p.skipWS()
	if p.accept('@') {
		e := p.parseMacro()
		p.skipWS()
		if e == nil || p.cur() != 0 {
			throwPlain("Macro: Unexpected character '%s' on position %d.", charString(p.cur()), p.p)
		}
		return e
	}
	var second int64
	var nth, lastOffset uint8
	var flags flag
	second |= 1 << fSeconds.first
	minute := p.parseField(fMinutes, &flags)
	p.parseWhiteSpace(fMinutes)
	hour := int32(p.parseField(fHours, &flags))
	p.parseWhiteSpace(fHours)
	dom := int32(p.parseDayOfMonth(&flags, &lastOffset))
	p.parseWhiteSpace(fDaysOfMonth)
	month := int16(p.parseField(fMonths, &flags))
	p.parseWhiteSpace(fMonths)
	dow := uint8(p.parseDayOfWeek(&flags, &nth))
	p.parseEndOfString()
	if dow&0x81 != 0 {
		dow |= 0x81
	}
	return &Expression{second, minute, hour, dom, month, dow, nth, lastOffset, flags}
}

func isWhiteSpace(c uint16) bool { return c == 9 || c == 32 }
func isDigit(c uint16) bool      { return c >= '0' && c <= '9' }
func isLetter(c uint16) bool     { return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') }
func toUpper(c uint16) int {
	if c >= 'a' && c <= 'z' {
		return int(c) - 32
	}
	return int(c)
}

func (p *parser) skipWS() {
	for isWhiteSpace(p.cur()) {
		p.p++
	}
}

func (p *parser) parseWhiteSpace(prev *field) {
	if !isWhiteSpace(p.cur()) {
		throwField(prev, "Unexpected character '%s'.", charString(p.cur()))
	}
	p.skipWS()
}

func (p *parser) parseEndOfString() {
	if !isWhiteSpace(p.cur()) && p.cur() != 0 {
		throwField(fDaysOfWeek, "Unexpected character '%s'.", charString(p.cur()))
	}
	p.skipWS()
	if p.cur() != 0 {
		throwPlain("Unexpected character '%s'.", charString(p.cur()))
	}
}

func (p *parser) accept(c uint16) bool {
	if p.cur() == c {
		p.p++
		return true
	}
	return false
}

func (p *parser) acceptCharacter(c uint16) bool {
	if toUpper(p.cur()) == int(c) {
		p.p++
		return true
	}
	return false
}

func (p *parser) acceptWord(w string) bool {
	for i := 0; i < len(w); i++ {
		if !p.acceptCharacter(uint16(w[i])) {
			return false
		}
	}
	return true
}

func (p *parser) parseMacro() *Expression {
	c := toUpper(p.cur())
	p.p++
	switch c {
	case 'A':
		if p.acceptWord("NNUALLY") {
			return yearly
		}
		return nil
	case 'D':
		if p.acceptWord("AILY") {
			return daily
		}
		return nil
	case 'E':
		if p.acceptWord("VERY") && p.accept('_') {
			if p.acceptWord("MINUTE") {
				return everyMinute
			}
			if p.at(p.p-1) != '_' {
				return nil
			}
			if p.acceptWord("SECOND") {
				return everySecond
			}
		}
		return nil
	case 'H':
		if p.acceptWord("OURLY") {
			return hourly
		}
		return nil
	case 'M':
		if p.acceptWord("ONTHLY") {
			return monthly
		}
		if toUpper(p.at(p.p-1)) == 'M' && p.acceptWord("IDNIGHT") {
			return daily
		}
		return nil
	case 'W':
		if p.acceptWord("EEKLY") {
			return weekly
		}
		return nil
	case 'Y':
		if p.acceptWord("EARLY") {
			return yearly
		}
		return nil
	default:
		p.p--
		return nil
	}
}

func (p *parser) parseField(f *field, flags *flag) int64 {
	if p.accept('*') || p.accept('?') {
		if f.canDefineInterval {
			*flags |= flagInterval
		}
		return p.parseStar(f)
	}
	low := p.parseValue(f)
	n := p.parseRange(f, low, flags)
	if p.accept(',') {
		n |= p.parseList(f, flags)
	}
	return n
}

func (p *parser) parseDayOfMonth(flags *flag, lastOffset *uint8) int64 {
	f := fDaysOfMonth
	if p.accept('*') || p.accept('?') {
		return p.parseStar(f)
	}
	if p.acceptCharacter('L') {
		*flags |= flagDayOfMonthLast
		if p.accept('-') {
			*lastOffset = uint8(p.parseNumber(f, 0, f.last-1))
		}
		if p.acceptCharacter('W') {
			*flags |= flagNearestWeekday
		}
		return f.allBits
	}
	n := p.parseValue(f)
	if p.acceptCharacter('W') {
		*flags |= flagNearestWeekday
		return 1 << n
	}
	bits := p.parseRange(f, n, flags)
	if p.accept(',') {
		bits |= p.parseList(f, flags)
	}
	return bits
}

func (p *parser) parseDayOfWeek(flags *flag, nth *uint8) int64 {
	f := fDaysOfWeek
	if p.accept('*') || p.accept('?') {
		return p.parseStar(f)
	}
	n := p.parseValue(f)
	if p.acceptCharacter('L') {
		*flags |= flagDayOfWeekLast
		return 1 << n
	}
	if p.accept('#') {
		*nth = uint8(p.parseNumber(f, 1, 5))
		*flags |= flagNthDayOfWeek
		return 1 << n
	}
	bits := p.parseRange(f, n, flags)
	if p.accept(',') {
		bits |= p.parseList(f, flags)
	}
	return bits
}

func (p *parser) parseStar(f *field) int64 {
	if !p.accept('/') {
		return f.allBits
	}
	return p.parseStep(f, f.first, f.last)
}

func (p *parser) parseList(f *field, flags *flag) int64 {
	low := p.parseValue(f)
	n := p.parseRange(f, low, flags)
	for p.accept(',') {
		n |= p.parseList(f, flags)
	}
	return n
}

func (p *parser) parseRange(f *field, low int, flags *flag) int64 {
	if !p.accept('-') {
		if !p.accept('/') {
			return 1 << low
		}
		if f.canDefineInterval {
			*flags |= flagInterval
		}
		return p.parseStep(f, low, f.last)
	}
	if f.canDefineInterval {
		*flags |= flagInterval
	}
	high := p.parseValue(f)
	if p.accept('/') {
		return p.parseStep(f, low, high)
	}
	return getBits(f, low, high, 1)
}

func (p *parser) parseStep(f *field, low, high int) int64 {
	step := p.parseNumber(f, 1, f.last)
	return getBits(f, low, high, step)
}

func (p *parser) parseNumber(f *field, low, high int) int {
	n := p.getNumber(nil)
	if n == -1 || n < low || n > high {
		throwField(f, "Value must be a number between %d and %d (all inclusive).", low, high)
	}
	return n
}

func (p *parser) parseValue(f *field) int {
	n := p.getNumber(f.names)
	if n == -1 || n < f.first || n > f.last {
		throwField(f, "Value must be a number between %d and %d (all inclusive).", f.first, f.last)
	}
	return n
}

func getBits(f *field, n1, n2, step int) int64 {
	if n2 < n1 {
		last := f.last
		if f == fDaysOfWeek {
			last--
		}
		bits := getRangeBits(n1, last, step)
		n1 = f.first + step - (last-n1)%step - 1
		return bits | getRangeBits(n1, n2, step)
	}
	if step == 1 {
		return (1 << (n2 + 1)) - (1 << n1)
	}
	return getRangeBits(n1, n2, step)
}

func getRangeBits(low, high, step int) int64 {
	var v int64
	for i := low; i <= high; i += step {
		v |= shl(1, i)
	}
	return v
}

func (p *parser) getNumber(names []int) int {
	if isDigit(p.cur()) {
		n := int(p.cur() - '0')
		p.p++
		if !isDigit(p.cur()) {
			return n
		}
		n = n*10 + int(p.cur()-'0')
		p.p++
		if !isDigit(p.cur()) {
			return n
		}
		return -1
	}
	if names == nil || !isLetter(p.cur()) {
		return -1
	}
	v := toUpper(p.cur())
	p.p++
	if !isLetter(p.cur()) {
		return -1
	}
	v |= toUpper(p.cur()) << 8
	p.p++
	if !isLetter(p.cur()) {
		return -1
	}
	v |= toUpper(p.cur()) << 16
	p.p++
	for i, n := range names {
		if v == n {
			return i
		}
	}
	return -1
}

// --- occurrence search -----------------------------------------------------

// C# masks shift counts to the low 6 bits for long operands.
func shl(v int64, n int) int64 { return v << (uint(n) & 63) }
func shr(v int64, n int) int64 { return v >> (uint(n) & 63) }

var deBruijn = [64]int{0, 1, 2, 53, 3, 7, 54, 27, 4, 38, 41, 8, 34, 55, 48, 28, 62, 5, 39, 46, 44, 42, 22, 9, 24, 35, 59, 56, 49, 18, 29, 11, 63, 52, 6, 26, 37, 40, 33, 47, 61, 45, 43, 21, 23, 58, 17, 10, 51, 25, 36, 32, 60, 20, 57, 16, 50, 31, 19, 15, 30, 14, 13, 12}

func firstSet(v int64) int {
	return deBruijn[uint64((v&-v)*0x022FDD63CC95386D)>>58]
}

func getBit(v int64, i int) bool { return v&shl(1, i) != 0 }

func move(bits int64, v *int) bool {
	*v++
	if shr(bits, *v) == 0 {
		*v = firstSet(bits)
		return false
	}
	*v += firstSet(shr(bits, *v))
	return true
}

func (e *Expression) has(f flag) bool { return e.flags&f != 0 }

var daysInMonth = [13]int{-1, 31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}

func calDaysInMonth(y, m int) int {
	if m != 2 || y%4 != 0 {
		return daysInMonth[m]
	}
	if y%100 == 0 && y%400 != 0 {
		return 28
	}
	return 29
}

var (
	dtm365 = [13]int{0, 31, 59, 90, 120, 151, 181, 212, 243, 273, 304, 334, 365}
	dtm366 = [13]int{0, 31, 60, 91, 121, 152, 182, 213, 244, 274, 305, 335, 366}
)

func dateTimeToTicks(y, m, d, h, mi, s int) int64 {
	a := &dtm365
	if y%4 == 0 && (y%100 != 0 || y%400 == 0) {
		a = &dtm366
	}
	n := y - 1
	return int64(n*365+n/4-n/100+n/400+a[m-1]+d-1)*tzinfo.TicksPerDay + (int64(h)*3600+int64(mi)*60+int64(s))*tzinfo.TicksPerSecond
}

func fillParts(ticks int64) (second, minute, hour, day, month, year int) {
	second = int(ticks / tzinfo.TicksPerSecond % 60)
	if ticks%tzinfo.TicksPerSecond != 0 {
		second++
	}
	minute = int(ticks / tzinfo.TicksPerMinute % 60)
	hour = int(ticks / tzinfo.TicksPerHour % 24)
	y, m, d := tzinfo.DateTime{Ticks: ticks}.Parts()
	return second, minute, hour, d, m, y
}

func calDayOfWeek(y, m, d int) int {
	return int((dateTimeToTicks(y, m, d, 0, 0, 0)/tzinfo.TicksPerDay + 1) % 7)
}

func moveToNearestWeekDay(y, m, d int) int {
	dow := calDayOfWeek(y, m, d)
	if dow != 6 && dow != 0 {
		return d
	}
	if dow != 0 {
		if d != fDaysOfMonth.first {
			return d - 1
		}
		return d + 2
	}
	if d != calDaysInMonth(y, m) {
		return d + 1
	}
	return d - 2
}

func isGreaterThan(y1, m1, d1, y2, m2, d2 int) bool {
	if y1 != y2 {
		return y1 > y2
	}
	if m1 != m2 {
		return m1 > m2
	}
	if d2 != d1 {
		return d1 > d2
	}
	return false
}

func (e *Expression) lastDayOfMonth(y, m int) int {
	return calDaysInMonth(y, m) - int(e.lastMonthOffset)
}

func (e *Expression) isDayOfWeekMatch(y, m, d int) bool {
	if e.has(flagDayOfWeekLast) && !(d+7 > calDaysInMonth(y, m)) {
		return false
	}
	if e.has(flagNthDayOfWeek) {
		n := int(e.nthDayOfWeek)
		if !(d-7*n < fDaysOfMonth.first && d-7*(n-1) >= fDaysOfMonth.first) {
			return false
		}
	}
	if int64(e.dayOfWeek) == fDaysOfWeek.allBits {
		return true
	}
	return (e.dayOfWeek>>calDayOfWeek(y, m, d))&1 != 0
}

const notFound int64 = -1

// findOccurrence is the core search, transcribed from the IL (gotos kept).
func (e *Expression) findOccurrence(ticks int64, startInclusive bool) int64 {
	if !startInclusive {
		ticks++
	}
	startSecond, startMinute, startHour, startDay, startMonth, startYear := fillParts(ticks)
	dom := int64(e.dayOfMonth)
	hourBits := int64(e.hour)
	monthBits := int64(e.month)
	minMatchedDay := firstSet(dom)

	second, minute, hour, day, month, year := startSecond, startMinute, startHour, startDay, startMonth, startYear

	if !getBit(e.second, second) && !move(e.second, &second) {
		minute++
	}
	if !getBit(e.minute, minute) && !move(e.minute, &minute) {
		hour++
	}
	if !getBit(hourBits, hour) && !move(hourBits, &hour) {
		day++
	}
	if e.has(flagNearestWeekday) {
		day = fDaysOfMonth.first
	}
	if !getBit(dom, day) && !move(dom, &day) {
		goto retryMonth
	}
	if !getBit(monthBits, month) {
		goto retryMonth
	}

retry:
	if day > e.lastDayOfMonth(year, month) {
		goto retryMonth
	}
	{
		if e.has(flagDayOfMonthLast) {
			day = e.lastDayOfMonth(year, month)
		}
		lastCheckedDay := day
		if e.has(flagNearestWeekday) {
			day = moveToNearestWeekDay(year, month, day)
		}
		if e.isDayOfWeekMatch(year, month, day) {
			switch {
			case isGreaterThan(year, month, day, startYear, startMonth, startDay):
				hour = firstSet(hourBits)
				minute = firstSet(e.minute)
				second = firstSet(e.second)
			case hour > startHour:
				minute = firstSet(e.minute)
				second = firstSet(e.second)
			case minute > startMinute:
				second = firstSet(e.second)
			}
			found := dateTimeToTicks(year, month, day, hour, minute, second)
			if found >= ticks {
				return found
			}
		}
		day = lastCheckedDay
		if move(dom, &day) {
			goto retry
		}
	}

retryMonth:
	if !move(monthBits, &month) {
		year++
		if year > 9999 {
			return notFound
		}
	}
	day = minMatchedDay
	goto retry
}

func (e *Expression) findOccurrenceUntil(start, end int64, inclusive bool) int64 {
	n := e.findOccurrence(start, inclusive)
	if n == notFound || n > end {
		return notFound
	}
	return n
}

// HasInterval reports the Interval flag (for tests).
func (e *Expression) HasInterval() bool { return e.has(flagInterval) }

// String is CronExpression.ToString (for tests).
func (e *Expression) String() string {
	s := ""
	if e.second != 1 {
		s += appendField(fSeconds, e.second) + " "
	}
	s += appendField(fMinutes, e.minute) + " "
	s += appendField(fHours, int64(e.hour)) + " "
	if e.has(flagDayOfMonthLast) {
		s += "L"
		if e.lastMonthOffset != 0 {
			s += "-" + strconv.Itoa(int(e.lastMonthOffset))
		}
	} else {
		s += appendField(fDaysOfMonth, int64(uint32(e.dayOfMonth)))
	}
	if e.has(flagNearestWeekday) {
		s += "W"
	}
	s += " " + appendField(fMonths, int64(e.month)) + " "
	s += appendField(fDaysOfWeek, int64(e.dayOfWeek))
	if e.has(flagDayOfWeekLast) {
		s += "L"
	} else if e.has(flagNthDayOfWeek) {
		s += "#" + strconv.Itoa(int(e.nthDayOfWeek))
	}
	return s
}

func appendField(f *field, v int64) string {
	if f.allBits == v {
		return "*"
	}
	if f == fDaysOfWeek {
		v &= ^int64(int32(1) << f.last)
	}
	s := ""
	i := firstSet(v)
	for {
		s += strconv.Itoa(i)
		i++
		if shr(v, i) == 0 {
			break
		}
		s += ","
		i = firstSet(shl(shr(v, i), i))
	}
	return s
}
