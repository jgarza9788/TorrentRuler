package tzinfo

// TransitionTime is TimeZoneInfo.TransitionTime.
type TransitionTime struct {
	TimeOfDay DateTime // a time on 0001-01-01
	Month     int
	Week      int
	Day       int
	DayOfWeek int
	IsFixed   bool
}

func (a TransitionTime) Equals(b TransitionTime) bool {
	if a.IsFixed != b.IsFixed || a.TimeOfDay.Ticks != b.TimeOfDay.Ticks || a.Month != b.Month {
		return false
	}
	if !b.IsFixed {
		return a.Week == b.Week && a.DayOfWeek == b.DayOfWeek
	}
	return a.Day == b.Day
}

var defaultTransition TransitionTime

func validateTransitionTime(tod DateTime, month, week, day, dow int) {
	if month < 1 || month > 12 {
		throw("ArgumentOutOfRangeException", "Month must be between one and twelve.")
	}
	if day < 1 || day > 31 {
		throw("ArgumentOutOfRangeException", "Day must be between 1 and 31.")
	}
	if week < 1 || week > 5 {
		throw("ArgumentOutOfRangeException", "The Week parameter must be in the range 1 through 5.")
	}
	if dow < 0 || dow > 6 {
		throw("ArgumentOutOfRangeException", "The DayOfWeek enumeration must be in the range 0 through 6.")
	}
	y, m, d := tod.Parts()
	if y != 1 || m != 1 || d != 1 || tod.Ticks%TicksPerMillisecond != 0 {
		throw("ArgumentException", "The supplied DateTime includes a TimeOfDay setting.   This is not supported.")
	}
}

// CreateFixedDateRule is TransitionTime.CreateFixedDateRule.
func CreateFixedDateRule(tod DateTime, month, day int) TransitionTime {
	validateTransitionTime(tod, month, 1, day, 0)
	return TransitionTime{tod, month, 1, day, 0, true}
}

// CreateFloatingDateRule is TransitionTime.CreateFloatingDateRule.
func CreateFloatingDateRule(tod DateTime, month, week, dow int) TransitionTime {
	validateTransitionTime(tod, month, week, 1, dow)
	return TransitionTime{tod, month, week, 1, dow, false}
}

// daylightRuleMarker is s_daylightRuleMarker.
var daylightRuleMarker = TransitionTime{DateTime{2 * TicksPerMillisecond, Unspecified}, 1, 1, 1, 0, true}

// AdjustmentRule is TimeZoneInfo.AdjustmentRule.
type AdjustmentRule struct {
	DateStart, DateEnd    DateTime
	DaylightDelta         int64
	TransitionStart       TransitionTime
	TransitionEnd         TransitionTime
	BaseUtcOffsetDelta    int64
	NoDaylightTransitions bool
}

const (
	maxDaylightDelta        = 12 * TicksPerHour
	daylightDeltaAdjustment = 24 * TicksPerHour
	maxOffset               = 14 * TicksPerHour
	minOffset               = -maxOffset
)

// createAdjustmentRule is the internal AdjustmentRule.CreateAdjustmentRule.
func createAdjustmentRule(start, end DateTime, dd int64, ts, te TransitionTime, bd int64, noDT bool) *AdjustmentRule {
	if dd > maxDaylightDelta {
		dd -= daylightDeltaAdjustment
		bd += daylightDeltaAdjustment
	} else if dd < -maxDaylightDelta {
		dd += daylightDeltaAdjustment
		bd -= daylightDeltaAdjustment
	}
	if ts.Equals(te) && !noDT {
		throw("ArgumentException", "The DaylightTransitionStart property must not equal the DaylightTransitionEnd property. (Parameter 'daylightTransitionEnd')")
	}
	if start.Ticks > end.Ticks {
		throw("ArgumentException", "The DateStart property must come before the DateEnd property. (Parameter 'dateStart')")
	}
	// TimeSpan.TotalHours < -23 || > 14
	if dd < -23*TicksPerHour || dd > 14*TicksPerHour {
		throw("ArgumentOutOfRangeException", "The TimeSpan parameter must be within plus or minus 14.0 hours. (Parameter 'daylightDelta')")
	}
	if dd%TicksPerMinute != 0 {
		throw("ArgumentException", "The TimeSpan parameter cannot be specified more precisely than whole minutes. (Parameter 'daylightDelta')")
	}
	if start.Ticks != MinValue.Ticks && start.Kind == Unspecified && start.TimeOfDay() != 0 {
		throw("ArgumentException", "The supplied DateTime includes a TimeOfDay setting.   This is not supported. (Parameter 'dateStart')")
	}
	if end.Ticks != MaxValue.Ticks && end.Kind == Unspecified && end.TimeOfDay() != 0 {
		throw("ArgumentException", "The supplied DateTime includes a TimeOfDay setting.   This is not supported. (Parameter 'dateEnd')")
	}
	return &AdjustmentRule{start, end, dd, ts, te, bd, noDT}
}

// HasDaylightSaving is AdjustmentRule.HasDaylightSaving.
func (r *AdjustmentRule) HasDaylightSaving() bool {
	if r.DaylightDelta != 0 {
		return true
	}
	if !r.TransitionStart.Equals(defaultTransition) && r.TransitionStart.TimeOfDay.Ticks != MinValue.Ticks {
		return true
	}
	if !r.TransitionEnd.Equals(defaultTransition) {
		return r.TransitionEnd.TimeOfDay.Ticks != TicksPerMillisecond
	}
	return false
}

func (r *AdjustmentRule) IsStartDateMarkerForBeginningOfYear() bool {
	return !r.NoDaylightTransitions && r.TransitionStart.Month == 1 && r.TransitionStart.Day == 1 &&
		r.TransitionStart.TimeOfDay.TimeOfDay() < TicksPerSecond
}

func (r *AdjustmentRule) IsEndDateMarkerForEndOfYear() bool {
	return !r.NoDaylightTransitions && r.TransitionEnd.Month == 1 && r.TransitionEnd.Day == 1 &&
		r.TransitionEnd.TimeOfDay.TimeOfDay() < TicksPerSecond
}

func utcOffsetOutOfRange(o int64) bool { return o < minOffset || o > maxOffset }

func ruleUtcOffset(base int64, r *AdjustmentRule) int64 {
	o := base + r.BaseUtcOffsetDelta
	if r.HasDaylightSaving() {
		o += r.DaylightDelta
	}
	return o
}

func isValidAdjustmentRuleOffset(base int64, r *AdjustmentRule) bool {
	return !utcOffsetOutOfRange(ruleUtcOffset(base, r))
}

func normalizeAdjustmentRuleOffset(base int64, r *AdjustmentRule) *AdjustmentRule {
	o := ruleUtcOffset(base, r)
	var adj int64
	if o > maxOffset {
		adj = maxOffset - o
	} else if o < minOffset {
		adj = minOffset - o
	}
	if adj != 0 {
		return createAdjustmentRule(r.DateStart, r.DateEnd, r.DaylightDelta, r.TransitionStart, r.TransitionEnd, r.BaseUtcOffsetDelta+adj, r.NoDaylightTransitions)
	}
	return r
}

// TransitionTimeToDateTime is TimeZoneInfo.TransitionTimeToDateTime.
func TransitionTimeToDateTime(year int, tt TransitionTime) DateTime {
	tod := tt.TimeOfDay.TimeOfDay()
	if tt.IsFixed {
		d := tt.Day
		if d > 28 {
			if dim := DaysInMonth(year, tt.Month); d > dim {
				d = dim
			}
		}
		return NewDate(year, tt.Month, d).Add(tod)
	}
	if tt.Week <= 4 {
		r := NewDate(year, tt.Month, 1).Add(tod)
		delta := tt.DayOfWeek - r.DayOfWeek()
		if delta < 0 {
			delta += 7
		}
		delta += 7 * (tt.Week - 1)
		if delta > 0 {
			r = r.AddDays(delta)
		}
		return r
	}
	r := NewDate(year, tt.Month, DaysInMonth(year, tt.Month)).Add(tod)
	delta := r.DayOfWeek() - tt.DayOfWeek
	if delta < 0 {
		delta += 7
	}
	if delta > 0 {
		r = r.AddDays(-delta)
	}
	return r
}
