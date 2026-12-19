package tzinfo

import (
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// TimeZone is a TimeZoneInfo.
type TimeZone struct {
	ID          string
	base        int64
	rules       []*AdjustmentRule
	supportsDST bool
}

// UTC is TimeZoneInfo.Utc. Cronos compares zones against it by reference.
var UTC = &TimeZone{ID: "UTC"}

// BaseUtcOffset is TimeZoneInfo.BaseUtcOffset in ticks.
func (z *TimeZone) BaseUtcOffset() int64 { return z.base }

// SupportsDaylightSavingTime is TimeZoneInfo.SupportsDaylightSavingTime.
func (z *TimeZone) SupportsDaylightSavingTime() bool { return z.supportsDST }

// Rules exposes the adjustment rules (for tests).
func (z *TimeZone) Rules() []*AdjustmentRule { return z.rules }

// utcNow is DateTime.UtcNow as ticks; replaceable in tests.
var utcNow = func() int64 { return dotnet.Ticks(dotnet.UtcNow()) }

func isUtcAlias(id string) bool {
	switch id[0] {
	case 'E', 'e':
		return eqIC(id, "Etc/UTC") || eqIC(id, "Etc/UCT") || eqIC(id, "Etc/Universal") || eqIC(id, "Etc/Zulu")
	case 'U', 'u':
		return eqIC(id, "UCT") || eqIC(id, "UTC") || eqIC(id, "Universal")
	case 'Z', 'z':
		return eqIC(id, "Zulu")
	}
	return false
}

// foldKey is the StringComparer.OrdinalIgnoreCase key: each character
// mapped through simple upper-casing, except that .NET's ordinal casing never
// maps a non-ASCII character to an ASCII one (U+0131 and U+017F stay put).
func foldKey(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x80 {
			if r >= 'a' && r <= 'z' {
				r -= 32
			}
		} else if u := dotnet.UpperRune(r); u >= 0x80 {
			r = u
		}
		b.WriteRune(r)
	}
	return b.String()
}

func eqIC(a, b string) bool { return foldKey(a) == foldKey(b) }

// newFromTZif is the TimeZoneInfo(byte[] data, string id, bool dstDisabled)
// constructor.
func newFromTZif(data []byte, id string, dstDisabled bool) *TimeZone {
	z := &TimeZone{ID: id}
	if isUtcAlias(id) {
		return z
	}
	raw := parseRaw(data)
	now := utcNow()
	for i := 0; i < len(raw.dts) && raw.dts[i].Ticks <= now; i++ {
		t := typeAt(raw.types, raw.typeOfLocal, i)
		raw.checkAbbreviation(t.abbrIndex)
		if !t.isDst {
			z.base = t.utcOffset
		}
	}
	if len(raw.dts) == 0 {
		for _, t := range raw.types {
			raw.checkAbbreviation(t.abbrIndex)
			if !t.isDst {
				z.base = t.utcOffset
			}
		}
	}
	if z.base%TicksPerMinute != 0 {
		h, m, _ := timeSpanParts(z.base)
		z.base = h*TicksPerHour + m*TicksPerMinute
	}
	if !dstDisabled {
		z.rules = generateAdjustmentRules(z.base, raw)
	}
	z.supportsDST = validateTimeZoneInfo(z.base, z.rules)
	return z
}

func validateTimeZoneInfo(base int64, rules []*AdjustmentRule) bool {
	if utcOffsetOutOfRange(base) {
		throw("ArgumentOutOfRangeException", "The TimeSpan parameter must be within plus or minus 14.0 hours. (Parameter 'baseUtcOffset')")
	}
	if base%TicksPerMinute != 0 {
		throw("ArgumentException", "The TimeSpan parameter cannot be specified more precisely than whole minutes. (Parameter 'baseUtcOffset')")
	}
	if len(rules) == 0 {
		return false
	}
	var prev *AdjustmentRule
	for _, r := range rules {
		if !isValidAdjustmentRuleOffset(base, r) {
			throw("InvalidTimeZoneException", "The sum of the BaseUtcOffset and DaylightDelta properties must within plus or minus 14.0 hours.")
		}
		if prev != nil && r.DateStart.Ticks <= prev.DateEnd.Ticks {
			throw("InvalidTimeZoneException", "The elements of the AdjustmentRule array must be in chronological order and must not overlap.")
		}
		prev = r
	}
	return true
}

// fromTzData is GetTimeZoneFromTzData: retry without DST when the rules
// cannot be built; nil when neither works.
func fromTzData(data []byte, id string) *TimeZone {
	for _, dstDisabled := range []bool{false, true} {
		var z *TimeZone
		ex := try(func() { z = newFromTZif(data, id, dstDisabled) })
		if ex == nil {
			return z
		}
		if !ex.IsArgument() && ex.Class != "InvalidTimeZoneException" {
			panic(thrown{ex})
		}
	}
	return nil
}

// ErrNotFound and friends mirror the exceptions FindSystemTimeZoneById
// throws; callers in this app only need "it failed".
var ErrNotFound = errors.New("time zone not found")

type cacheT struct {
	mu     sync.Mutex
	system map[string]*TimeZone
}

var cache cacheT

// ClearCache is TimeZoneInfo.ClearCachedData (for tests).
func ClearCache() {
	cache.mu.Lock()
	cache.system = nil
	cache.mu.Unlock()
}

func timeZoneDirectory() string {
	d, ok := os.LookupEnv("TZDIR")
	if !ok {
		return "/usr/share/zoneinfo/"
	}
	if !strings.HasSuffix(d, "/") {
		d += "/"
	}
	return d
}

var asciiBitmap = [16]byte{0, 0, 0, 0, 0, 168, 255, 3, 254, 255, 255, 135, 254, 255, 255, 7}

func idContainsAnyDisallowedChars(id string) bool {
	for _, r := range id {
		if r > 127 {
			return true
		}
		if asciiBitmap[r>>3]&(1<<(r&7)) == 0 {
			return true
		}
	}
	return false
}

const maxTzFileSize = 20971520

// readTzFile is ReadAllBytesFromSeekableNonZeroSizeFile: any failure means
// the zone is not available.
func readTzFile(path string) ([]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > maxTzFileSize {
		return nil, false
	}
	buf := make([]byte, st.Size())
	if _, err := io.ReadFull(f, buf); err != nil {
		return nil, false
	}
	return buf, true
}

// FindSystemTimeZoneById is TimeZoneInfo.FindSystemTimeZoneById. isNull
// models a null id (ArgumentNullException).
func FindSystemTimeZoneById(id string, isNull bool) (z *TimeZone, err error) {
	if !isNull && eqIC(id, "UTC") {
		return UTC, nil
	}
	if isNull {
		return nil, &Exception{"ArgumentNullException", "Value cannot be null. (Parameter 'id')"}
	}
	if !utf8.ValidString(id) {
		// The id came from a .NET string; Go callers always pass valid UTF-8.
		return nil, ErrNotFound
	}
	if id == "" || dotnet.Len16(id) > 255 || strings.ContainsRune(id, 0) {
		return nil, ErrNotFound
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	key := foldKey(id)
	if cache.system != nil {
		if z, ok := cache.system[key]; ok {
			return z, nil
		}
	}
	if strings.HasPrefix(id, "/") || idContainsAnyDisallowedChars(id) {
		return nil, ErrNotFound
	}
	data, ok := readTzFile(timeZoneDirectory() + id)
	if !ok {
		return nil, ErrNotFound
	}
	defer catch(&err)
	z = fromTzData(data, id)
	if z == nil {
		return nil, ErrNotFound
	}
	if cache.system == nil {
		cache.system = map[string]*TimeZone{foldKey("UTC"): UTC}
	}
	if !eqIC(id, "UTC") {
		if _, dup := cache.system[key]; !dup {
			cache.system[key] = z
		}
	}
	return z, nil
}

// --- rule lookup -----------------------------------------------------------

type daylightTime struct {
	start, end DateTime
	delta      int64
}

func (z *TimeZone) convertToFromUtc(t DateTime, dd, bd int64, toUtc bool) DateTime {
	off := z.base + dd + bd
	if toUtc {
		off = -off
	}
	return DateTime{clampTicks(t.Ticks + off), Unspecified}
}

// adjustmentRuleForTime is GetAdjustmentRuleForTime; idx < 0 is "null".
func (z *TimeZone) adjustmentRuleForTime(t DateTime, isUtc bool) (*AdjustmentRule, int) {
	if len(z.rules) == 0 {
		return nil, -1
	}
	var dateOnly DateTime
	if isUtc {
		dateOnly = t.Add(z.base).Date()
	} else {
		dateOnly = t.Date()
	}
	lo, hi := 0, len(z.rules)-1
	for lo <= hi {
		mid := lo + (hi-lo)>>1
		rule := z.rules[mid]
		prev := rule
		if mid > 0 {
			prev = z.rules[mid-1]
		}
		c := z.compareRule(rule, prev, t, dateOnly, isUtc)
		if c == 0 {
			return rule, mid
		}
		if c < 0 {
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return nil, -1
}

func (z *TimeZone) compareRule(rule, prev *AdjustmentRule, t, dateOnly DateTime, isUtc bool) int {
	var afterStart bool
	if rule.DateStart.Kind != Utc {
		afterStart = dateOnly.Ticks >= rule.DateStart.Ticks
	} else {
		v := t
		if !isUtc {
			v = z.convertToFromUtc(t, prev.DaylightDelta, prev.BaseUtcOffsetDelta, true)
		}
		afterStart = v.Ticks >= rule.DateStart.Ticks
	}
	if !afterStart {
		return 1
	}
	var beforeEnd bool
	if rule.DateEnd.Kind != Utc {
		beforeEnd = dateOnly.Ticks <= rule.DateEnd.Ticks
	} else {
		v := t
		if !isUtc {
			v = z.convertToFromUtc(t, rule.DaylightDelta, rule.BaseUtcOffsetDelta, true)
		}
		beforeEnd = v.Ticks <= rule.DateEnd.Ticks
	}
	if !beforeEnd {
		return -1
	}
	return 0
}

func (z *TimeZone) previousRule(rule *AdjustmentRule, idx int) *AdjustmentRule {
	if idx > 0 && idx < len(z.rules) {
		return z.rules[idx-1]
	}
	for i := 1; i < len(z.rules); i++ {
		if rule == z.rules[i] {
			return z.rules[i-1]
		}
	}
	return rule
}

func (z *TimeZone) daylightTime(year int, rule *AdjustmentRule, idx int) daylightTime {
	var start, end DateTime
	if rule.NoDaylightTransitions {
		prev := z.previousRule(rule, idx)
		start = z.convertToFromUtc(rule.DateStart, prev.DaylightDelta, prev.BaseUtcOffsetDelta, false)
		end = z.convertToFromUtc(rule.DateEnd, rule.DaylightDelta, rule.BaseUtcOffsetDelta, false)
	} else {
		start = TransitionTimeToDateTime(year, rule.TransitionStart)
		end = TransitionTimeToDateTime(year, rule.TransitionEnd)
	}
	return daylightTime{start, end, rule.DaylightDelta}
}

// isDaylightSavings is GetIsDaylightSavings for a non-Local time.
func isDaylightSavings(t DateTime, rule *AdjustmentRule, dt daylightTime) bool {
	if rule == nil {
		return false
	}
	pos := rule.DaylightDelta > 0
	var startTime, endTime DateTime
	if rule.IsStartDateMarkerForBeginningOfYear() {
		startTime = NewDateTime(dt.start.Year(), 1, 1, 0, 0, 0, Unspecified)
	} else if pos {
		startTime = dt.start.Add(rule.DaylightDelta)
	} else {
		startTime = dt.start
	}
	if rule.IsEndDateMarkerForEndOfYear() {
		endTime = NewDateTime(dt.end.Year()+1, 1, 1, 0, 0, 0, Unspecified).Add(-1)
	} else if pos {
		endTime = dt.end.Add(-rule.DaylightDelta)
	} else {
		endTime = dt.end
	}
	return checkIsDst(startTime, t, endTime, false, rule)
}

func checkIsDst(startTime, t, endTime DateTime, ignoreYearAdjustment bool, rule *AdjustmentRule) bool {
	if !ignoreYearAdjustment && !rule.NoDaylightTransitions {
		y1 := startTime.Year()
		y2 := endTime.Year()
		if y1 != y2 {
			endTime = endTime.AddYears(y1 - y2)
		}
		y3 := t.Year()
		if y1 != y3 {
			t = t.AddYears(y1 - y3)
		}
	}
	if startTime.Ticks > endTime.Ticks {
		return t.Ticks < endTime.Ticks || t.Ticks >= startTime.Ticks
	}
	if rule.NoDaylightTransitions {
		return t.Ticks >= startTime.Ticks && t.Ticks <= endTime.Ticks
	}
	return t.Ticks >= startTime.Ticks && t.Ticks < endTime.Ticks
}

func isAmbiguousTime(t DateTime, rule *AdjustmentRule, dt daylightTime) bool {
	if rule == nil || rule.DaylightDelta == 0 {
		return false
	}
	var a, b DateTime // result = t >= b && t < a
	if rule.DaylightDelta > 0 {
		if rule.IsEndDateMarkerForEndOfYear() {
			return false
		}
		a = dt.end
		b = dt.end.Sub(rule.DaylightDelta)
	} else {
		if rule.IsStartDateMarkerForBeginningOfYear() {
			return false
		}
		a = dt.start
		b = dt.start.Add(rule.DaylightDelta)
	}
	res := t.Ticks >= b.Ticks && t.Ticks < a.Ticks
	if !res && a.Year() != b.Year() {
		a1, ok1 := a.tryAddYears(1)
		if ok1 {
			if b1, ok2 := b.tryAddYears(1); ok2 {
				res = t.Ticks >= b1.Ticks && t.Ticks < a1.Ticks
			}
		}
		if !res {
			if a1, ok1 := a.tryAddYears(-1); ok1 {
				if b1, ok2 := b.tryAddYears(-1); ok2 {
					res = t.Ticks >= b1.Ticks && t.Ticks < a1.Ticks
				}
			}
		}
	}
	return res
}

func isInvalidTime(t DateTime, rule *AdjustmentRule, dt daylightTime) bool {
	if rule == nil || rule.DaylightDelta == 0 {
		return false
	}
	var a, b DateTime // result = t >= a && t < b
	if rule.DaylightDelta < 0 {
		if rule.IsEndDateMarkerForEndOfYear() {
			return false
		}
		a = dt.end
		b = dt.end.Sub(rule.DaylightDelta)
	} else {
		if rule.IsStartDateMarkerForBeginningOfYear() {
			return false
		}
		a = dt.start
		b = dt.start.Add(rule.DaylightDelta)
	}
	res := t.Ticks >= a.Ticks && t.Ticks < b.Ticks
	if !res && a.Year() != b.Year() {
		if a1, ok1 := a.tryAddYears(1); ok1 {
			if b1, ok2 := b.tryAddYears(1); ok2 {
				res = t.Ticks >= a1.Ticks && t.Ticks < b1.Ticks
			}
		}
		if !res {
			if a1, ok1 := a.tryAddYears(-1); ok1 {
				if b1, ok2 := b.tryAddYears(-1); ok2 {
					res = t.Ticks >= a1.Ticks && t.Ticks < b1.Ticks
				}
			}
		}
	}
	return res
}

// utcOffsetLocal is the static GetUtcOffset(DateTime time, TimeZoneInfo zone).
func (z *TimeZone) utcOffsetLocal(t DateTime) int64 {
	off := z.base
	rule, idx := z.adjustmentRuleForTime(t, false)
	if rule != nil {
		off += rule.BaseUtcOffsetDelta
		if rule.HasDaylightSaving() {
			dt := z.daylightTime(t.Year(), rule, idx)
			if isDaylightSavings(t, rule, dt) {
				off += rule.DaylightDelta
			}
		}
	}
	return off
}

var (
	maxDateOnly = dateToTicks(9999, 12, 31)
	minDateOnly = dateToTicks(1, 1, 2)
)

// utcOffsetFromUtc is GetUtcOffsetFromUtc.
func (z *TimeZone) utcOffsetFromUtc(t DateTime) int64 {
	off := z.base
	var rule *AdjustmentRule
	var idx, year int
	switch {
	case t.Ticks > maxDateOnly:
		rule, idx = z.adjustmentRuleForTime(MaxValue, false)
		year = 9999
	case t.Ticks < minDateOnly:
		rule, idx = z.adjustmentRuleForTime(MinValue, false)
		year = 1
	default:
		rule, idx = z.adjustmentRuleForTime(t, true)
		year = t.Add(off).Year()
	}
	if rule != nil {
		off += rule.BaseUtcOffsetDelta
		if rule.HasDaylightSaving() {
			if z.isDaylightSavingsFromUtc(t, year, z.base, rule, idx) {
				off += rule.DaylightDelta
			}
		}
	}
	return off
}

func (z *TimeZone) dstStartOffsetFromUtc(base int64, rule *AdjustmentRule, idx int) int64 {
	if rule.NoDaylightTransitions {
		prev := z.previousRule(rule, idx)
		return base + prev.BaseUtcOffsetDelta + prev.DaylightDelta
	}
	return base + rule.BaseUtcOffsetDelta
}

func (z *TimeZone) isDaylightSavingsFromUtc(t DateTime, year int, utc int64, rule *AdjustmentRule, idx int) bool {
	dt := z.daylightTime(year, rule, idx)
	ignore := false
	startOff := z.dstStartOffsetFromUtc(utc, rule, idx)
	var dstStart DateTime
	if rule.IsStartDateMarkerForBeginningOfYear() && dt.start.Year() > 1 {
		if s, ok := z.tryGetStartOfDstIfYearEndWithDst(dt.start.Year()-1, utc); ok {
			dstStart = s
			ignore = true
		} else {
			dstStart = NewDateTime(dt.start.Year(), 1, 1, 0, 0, 0, Unspecified).Sub(startOff)
		}
	} else {
		dstStart = dt.start.Sub(startOff)
	}
	endOff := utc + rule.BaseUtcOffsetDelta + rule.DaylightDelta
	var dstEnd DateTime
	if rule.IsEndDateMarkerForEndOfYear() && dt.end.Year() < 9999 {
		if e, ok := z.tryGetEndOfDstIfYearStartWithDst(dt.end.Year()+1, utc); ok {
			dstEnd = e
			ignore = true
		} else {
			dstEnd = NewDateTime(dt.end.Year()+1, 1, 1, 0, 0, 0, Unspecified).Add(-1).Sub(endOff)
		}
	} else {
		dstEnd = dt.end.Sub(endOff)
	}
	return checkIsDst(dstStart, t, dstEnd, ignore, rule)
}

func (z *TimeZone) tryGetEndOfDstIfYearStartWithDst(nextYear int, utc int64) (DateTime, bool) {
	rule, idx := z.adjustmentRuleForTime(NewDate(nextYear, 1, 1), false)
	if rule == nil {
		return DateTime{}, false
	}
	if rule.IsStartDateMarkerForBeginningOfYear() {
		if rule.IsEndDateMarkerForEndOfYear() {
			return NewDate(nextYear, 12, 31).Sub(utc).Sub(rule.BaseUtcOffsetDelta).Sub(rule.DaylightDelta), true
		}
		return z.daylightTime(nextYear, rule, idx).end.Sub(utc).Sub(rule.BaseUtcOffsetDelta).Sub(rule.DaylightDelta), true
	}
	dt := z.daylightTime(nextYear, rule, idx)
	if dt.end.Ticks < dt.start.Ticks && !rule.IsEndDateMarkerForEndOfYear() {
		return dt.end.Sub(utc).Sub(rule.BaseUtcOffsetDelta).Sub(rule.DaylightDelta), true
	}
	return DateTime{}, false
}

func (z *TimeZone) tryGetStartOfDstIfYearEndWithDst(prevYear int, utc int64) (DateTime, bool) {
	rule, idx := z.adjustmentRuleForTime(NewDate(prevYear, 12, 31), false)
	if rule == nil {
		return DateTime{}, false
	}
	dt := z.daylightTime(prevYear, rule, idx)
	if rule.IsEndDateMarkerForEndOfYear() || dt.start.Ticks > dt.end.Ticks {
		return dt.start.Sub(utc).Sub(rule.BaseUtcOffsetDelta), true
	}
	return DateTime{}, false
}

// --- public queries (each may fail the way the .NET call can throw) --------

// GetUtcOffset is TimeZoneInfo.GetUtcOffset(DateTime) for an Unspecified
// DateTime.
func (z *TimeZone) GetUtcOffset(t DateTime) (off int64, err error) {
	defer catch(&err)
	return z.utcOffsetLocal(t), nil
}

// GetUtcOffsetFromUtc is GetUtcOffset(DateTimeOffset) / the UTC overload.
func (z *TimeZone) GetUtcOffsetFromUtc(utcTicks int64) (off int64, err error) {
	defer catch(&err)
	return z.utcOffsetFromUtc(DateTime{utcTicks, Utc}), nil
}

// IsAmbiguousTime is TimeZoneInfo.IsAmbiguousTime(DateTime) (Unspecified).
func (z *TimeZone) IsAmbiguousTime(t DateTime) (res bool, err error) {
	defer catch(&err)
	if !z.supportsDST {
		return false, nil
	}
	rule, idx := z.adjustmentRuleForTime(t, false)
	if rule != nil && rule.HasDaylightSaving() {
		return isAmbiguousTime(t, rule, z.daylightTime(t.Year(), rule, idx)), nil
	}
	return false, nil
}

// IsInvalidTime is TimeZoneInfo.IsInvalidTime(DateTime) (Unspecified).
func (z *TimeZone) IsInvalidTime(t DateTime) (res bool, err error) {
	defer catch(&err)
	rule, idx := z.adjustmentRuleForTime(t, false)
	if rule != nil && rule.HasDaylightSaving() {
		return isInvalidTime(t, rule, z.daylightTime(t.Year(), rule, idx)), nil
	}
	return false, nil
}

// GetAmbiguousTimeOffsets is TimeZoneInfo.GetAmbiguousTimeOffsets(DateTime)
// (Unspecified).
func (z *TimeZone) GetAmbiguousTimeOffsets(t DateTime) (res [2]int64, err error) {
	defer catch(&err)
	notAmbiguous := func() {
		throw("ArgumentException", "The supplied DateTime is not in an ambiguous time range. (Parameter 'dateTime')")
	}
	if !z.supportsDST {
		notAmbiguous()
	}
	rule, idx := z.adjustmentRuleForTime(t, false)
	if rule != nil && rule.NoDaylightTransitions && !rule.HasDaylightSaving() {
		rule = z.previousRule(rule, idx)
	}
	flag := false
	if rule != nil && rule.HasDaylightSaving() {
		flag = isAmbiguousTime(t, rule, z.daylightTime(t.Year(), rule, idx))
	}
	if !flag {
		notAmbiguous()
	}
	b := z.base + rule.BaseUtcOffsetDelta
	if rule.DaylightDelta > 0 {
		return [2]int64{b, b + rule.DaylightDelta}, nil
	}
	return [2]int64{b + rule.DaylightDelta, b}, nil
}

// ConvertTime is TimeZoneInfo.ConvertTime(DateTimeOffset, TimeZoneInfo).
func ConvertTime(d DateTimeOffset, z *TimeZone) (res DateTimeOffset, err error) {
	defer catch(&err)
	utc := d.UtcTicks()
	off := z.utcOffsetFromUtc(DateTime{utc, Utc})
	n := utc + off
	if n > MaxTicks {
		return DateTimeOffset{MaxTicks, 0}, nil
	}
	if n < 0 {
		return DateTimeOffset{0, 0}, nil
	}
	return NewDateTimeOffset(n, off), nil
}

// Catch exposes catch for sibling packages that call throwing helpers.
func Catch(errp *error) { catch(errp) }

// Rethrow re-raises an exception returned by this package so an enclosing
// Catch sees it (used by package cron, which calls several queries in a row
// the way Cronos does inside one .NET call).
func Rethrow(ex *Exception) { panic(thrown{ex}) }
