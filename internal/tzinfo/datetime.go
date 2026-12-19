// Package tzinfo is a port of the parts of .NET's System.TimeZoneInfo (Unix
// implementation, globalization-invariant mode) that the app relies on:
// FindSystemTimeZoneById over the TZif files in TZDIR or /usr/share/zoneinfo,
// the adjustment rules .NET derives from them, and the offset, ambiguity and
// invalid-time queries Cronos makes. Using Go's own time package would give
// different answers around some transitions, because .NET models a zone as
// a base offset plus per-period adjustment rules rather than as a transition
// list.
package tzinfo

import "fmt"

// Kind is DateTimeKind.
type Kind uint8

const (
	Unspecified Kind = iota
	Utc
	Local
)

// DateTime is System.DateTime: 100 ns ticks since 0001-01-01 plus a kind.
// Comparisons in .NET ignore the kind, so compare Ticks directly.
type DateTime struct {
	Ticks int64
	Kind  Kind
}

const (
	TicksPerMillisecond int64 = 10_000
	TicksPerSecond      int64 = 10_000_000
	TicksPerMinute      int64 = 600_000_000
	TicksPerHour        int64 = 36_000_000_000
	TicksPerDay         int64 = 864_000_000_000
	MaxTicks            int64 = 3_155_378_975_999_999_999
)

var (
	MinValue = DateTime{0, Unspecified}
	MaxValue = DateTime{MaxTicks, Unspecified}
)

var (
	daysToMonth365 = [13]int{0, 31, 59, 90, 120, 151, 181, 212, 243, 273, 304, 334, 365}
	daysToMonth366 = [13]int{0, 31, 60, 91, 121, 152, 182, 213, 244, 274, 305, 335, 366}
)

// Exception is a .NET exception raised inside this package. Class decides
// which catch blocks see it.
type Exception struct {
	Class string // "ArgumentException", "ArgumentOutOfRangeException", "InvalidTimeZoneException", "IndexOutOfRangeException", ...
	Msg   string
}

func (e *Exception) Error() string { return e.Msg }

// IsArgument reports whether a catch (ArgumentException) would catch it.
func (e *Exception) IsArgument() bool {
	return e.Class == "ArgumentException" || e.Class == "ArgumentOutOfRangeException" || e.Class == "ArgumentNullException"
}

type thrown struct{ e *Exception }

func throw(class, msg string) { panic(thrown{&Exception{class, msg}}) }

func throwRange() {
	throw("ArgumentOutOfRangeException", "The added or subtracted value results in an un-representable DateTime.")
}

// catch converts a panic raised by throw into an error; other panics pass.
func catch(errp *error) {
	if r := recover(); r != nil {
		if t, ok := r.(thrown); ok {
			*errp = t.e
			return
		}
		panic(r)
	}
}

// try runs f and reports the exception it threw, if any.
func try(f func()) (ex *Exception) {
	defer func() {
		if r := recover(); r != nil {
			if t, ok := r.(thrown); ok {
				ex = t.e
				return
			}
			panic(r)
		}
	}()
	f()
	return nil
}

func IsLeapYear(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

func DaysInMonth(y, m int) int {
	if IsLeapYear(y) {
		return daysToMonth366[m] - daysToMonth366[m-1]
	}
	return daysToMonth365[m] - daysToMonth365[m-1]
}

func dateToTicks(y, m, d int) int64 {
	dtm := &daysToMonth365
	if IsLeapYear(y) {
		dtm = &daysToMonth366
	}
	n := y - 1
	return int64(n*365+n/4-n/100+n/400+dtm[m-1]+d-1) * TicksPerDay
}

// NewDate is new DateTime(y, m, d) (kind Unspecified).
func NewDate(y, m, d int) DateTime {
	if y < 1 || y > 9999 || m < 1 || m > 12 || d < 1 || d > DaysInMonth(y, m) {
		throw("ArgumentOutOfRangeException", "Year, Month, and Day parameters describe an un-representable DateTime.")
	}
	return DateTime{dateToTicks(y, m, d), Unspecified}
}

// NewDateTime is new DateTime(y, m, d, h, mi, s, kind).
func NewDateTime(y, m, d, h, mi, s int, k Kind) DateTime {
	t := NewDate(y, m, d)
	t.Ticks += int64(h)*TicksPerHour + int64(mi)*TicksPerMinute + int64(s)*TicksPerSecond
	t.Kind = k
	return t
}

// Parts returns the year, month and day.
func (t DateTime) Parts() (year, month, day int) {
	n := int(t.Ticks / TicksPerDay)
	y400 := n / 146097
	n -= y400 * 146097
	y100 := n / 36524
	if y100 == 4 {
		y100 = 3
	}
	n -= y100 * 36524
	y4 := n / 1461
	n -= y4 * 1461
	y1 := n / 365
	if y1 == 4 {
		y1 = 3
	}
	year = y400*400 + y100*100 + y4*4 + y1 + 1
	n -= y1 * 365
	dtm := &daysToMonth365
	if y1 == 3 && (y4 != 24 || y100 == 3) {
		dtm = &daysToMonth366
	}
	month = (n >> 5) + 1
	for n >= dtm[month] {
		month++
	}
	day = n - dtm[month-1] + 1
	return
}

func (t DateTime) Year() int {
	y, _, _ := t.Parts()
	return y
}

func (t DateTime) Hour() int   { return int(t.Ticks / TicksPerHour % 24) }
func (t DateTime) Minute() int { return int(t.Ticks / TicksPerMinute % 60) }
func (t DateTime) Second() int { return int(t.Ticks / TicksPerSecond % 60) }

// Date is DateTime.Date.
func (t DateTime) Date() DateTime { return DateTime{t.Ticks - t.Ticks%TicksPerDay, t.Kind} }

// TimeOfDay is DateTime.TimeOfDay in ticks.
func (t DateTime) TimeOfDay() int64 { return t.Ticks % TicksPerDay }

// DayOfWeek is (int)DateTime.DayOfWeek, Sunday = 0.
func (t DateTime) DayOfWeek() int { return int((t.Ticks/TicksPerDay + 1) % 7) }

// Add is DateTime.AddTicks / operator +(DateTime, TimeSpan); it throws when
// the result is out of range.
func (t DateTime) Add(ticks int64) DateTime {
	if ticks > MaxTicks-t.Ticks || ticks < -t.Ticks {
		throwRange()
	}
	return DateTime{t.Ticks + ticks, t.Kind}
}

// Sub is operator -(DateTime, TimeSpan).
func (t DateTime) Sub(ticks int64) DateTime {
	if ticks == -1<<63 {
		throwRange()
	}
	return t.Add(-ticks)
}

// AddYears is DateTime.AddYears.
func (t DateTime) AddYears(n int) DateTime {
	if n < -10000 || n > 10000 {
		throw("ArgumentOutOfRangeException", "Years value must be between +/-10000.")
	}
	y, m, d := t.Parts()
	y += n
	if y < 1 || y > 9999 {
		throw("ArgumentOutOfRangeException", "The added or subtracted value results in an un-representable DateTime.")
	}
	if dim := DaysInMonth(y, m); d > dim {
		d = dim
	}
	return DateTime{dateToTicks(y, m, d) + t.TimeOfDay(), t.Kind}
}

// AddDays is DateTime.AddDays for whole days.
func (t DateTime) AddDays(n int) DateTime { return t.Add(int64(n) * TicksPerDay) }

// tryAddYears is AddYears inside try { } catch (ArgumentOutOfRangeException) { }.
func (t DateTime) tryAddYears(n int) (DateTime, bool) {
	var r DateTime
	if ex := try(func() { r = t.AddYears(n) }); ex != nil {
		if ex.Class == "ArgumentOutOfRangeException" {
			return DateTime{}, false
		}
		panic(thrown{ex})
	}
	return r, true
}

// clampTicks is the "x <= Max ? (x >= Min ? x : Min) : Max" pattern.
func clampTicks(v int64) int64 {
	if v > MaxTicks {
		return MaxTicks
	}
	if v < 0 {
		return 0
	}
	return v
}

// DateTimeOffset is System.DateTimeOffset: the clock time and its offset.
type DateTimeOffset struct {
	Ticks  int64 // clock ticks (DateTimeOffset.Ticks)
	Offset int64 // ticks
}

// NewDateTimeOffset is new DateTimeOffset(ticks, offset) with its checks.
func NewDateTimeOffset(ticks, offset int64) DateTimeOffset {
	if offset%TicksPerMinute != 0 {
		throw("ArgumentException", "Offset must be specified in whole minutes. (Parameter 'offset')")
	}
	if offset < -14*TicksPerHour || offset > 14*TicksPerHour {
		throw("ArgumentOutOfRangeException", "Offset must be within plus or minus 14 hours. (Parameter 'offset')")
	}
	if ticks < 0 || ticks > MaxTicks {
		throw("ArgumentOutOfRangeException", "Ticks must be between DateTime.MinValue.Ticks and DateTime.MaxValue.Ticks. (Parameter 'ticks')")
	}
	utc := ticks - offset
	if utc < 0 || utc > MaxTicks {
		throw("ArgumentOutOfRangeException", "The UTC time represented when the offset is applied must be between year 0 and 10,000. (Parameter 'offset')")
	}
	return DateTimeOffset{ticks, offset}
}

// UtcTicks is DateTimeOffset.UtcTicks.
func (d DateTimeOffset) UtcTicks() int64 { return d.Ticks - d.Offset }

// DateTime is DateTimeOffset.DateTime (kind Unspecified).
func (d DateTimeOffset) DateTime() DateTime { return DateTime{d.Ticks, Unspecified} }

// UtcDateTime is DateTimeOffset.UtcDateTime.
func (d DateTimeOffset) UtcDateTime() DateTime { return DateTime{d.UtcTicks(), Utc} }

// ToOffset is DateTimeOffset.ToOffset.
func (d DateTimeOffset) ToOffset(offset int64) DateTimeOffset {
	return NewDateTimeOffset(d.UtcTicks()+offset, offset)
}

func (t DateTime) String() string {
	y, m, d := t.Parts()
	return fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02d.%07d", y, m, d, t.Hour(), t.Minute(), t.Second(), t.Ticks%TicksPerSecond)
}

// timeSpanParts returns TimeSpan.Hours, .Minutes and .Seconds (components
// truncated toward zero, so they carry the sign).
func timeSpanParts(ticks int64) (h, m, s int64) {
	return ticks / TicksPerHour % 24, ticks / TicksPerMinute % 60, ticks / TicksPerSecond % 60
}
