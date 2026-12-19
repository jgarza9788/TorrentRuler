package cron

import (
	"errors"

	"github.com/jgarza9788/torrentruler/internal/tzinfo"
)

// NextOccurrence is CronExpression.GetNextOccurrence(DateTime fromUtc,
// TimeZoneInfo zone, inclusive: false). The result is UTC ticks; ok=false
// is null. err is an exception escaping from the TimeZoneInfo calls.
func (e *Expression) NextOccurrence(fromUtcTicks int64, zone *tzinfo.TimeZone) (utcTicks int64, ok bool, err error) {
	if zone == nil {
		return 0, false, errors.New("Value cannot be null. (Parameter 'zone')")
	}
	if zone == tzinfo.UTC {
		n := e.findOccurrence(fromUtcTicks, false)
		if n == notFound {
			return 0, false, nil
		}
		return n, true, nil
	}
	defer tzinfo.Catch(&err)
	d, found := e.occurrenceConsideringTimeZone(tzinfo.DateTimeOffset{Ticks: fromUtcTicks}, zone, false)
	if !found {
		return 0, false, nil
	}
	return d.UtcTicks(), true, nil
}

// must unwraps a tzinfo result, rethrowing its exception into the
// surrounding Catch.
func must[T any](v T, err error) T {
	if err != nil {
		var ex *tzinfo.Exception
		if errors.As(err, &ex) {
			tzinfo.Rethrow(ex)
		}
		panic(err)
	}
	return v
}

func (e *Expression) occurrenceConsideringTimeZone(fromUtc tzinfo.DateTimeOffset, zone *tzinfo.TimeZone, inclusive bool) (tzinfo.DateTimeOffset, bool) {
	if fromUtc.Ticks%tzinfo.TicksPerSecond != 0 {
		fromUtc = tzinfo.NewDateTimeOffset(fromUtc.Ticks-fromUtc.Ticks%tzinfo.TicksPerSecond, fromUtc.Offset)
		inclusive = false
	}
	val := must(tzinfo.ConvertTime(fromUtc, zone))
	dateTime := val.DateTime()
	if isAmbiguous(zone, dateTime) {
		offset := val.Offset
		utcOffset := must(zone.GetUtcOffset(dateTime))
		if utcOffset != offset {
			daylightOffset := daylightOffset(zone, dateTime)
			end := daylightTimeEnd(zone, dateTime, daylightOffset).DateTime()
			if n := e.findOccurrenceUntil(dateTime.Ticks, end.Ticks, inclusive); n != notFound {
				return tzinfo.NewDateTimeOffset(n, daylightOffset), true
			}
			dateTime = standardTimeStart(zone, dateTime, daylightOffset).DateTime()
			inclusive = true
		}
		end3 := ambiguousIntervalEnd(zone, dateTime).DateTime()
		if e.has(flagInterval) {
			if n := e.findOccurrenceUntil(dateTime.Ticks, end3.Ticks-1, inclusive); n != notFound {
				return tzinfo.NewDateTimeOffset(n, utcOffset), true
			}
		}
		dateTime = end3
		inclusive = true
	}
	n := e.findOccurrence(dateTime.Ticks, inclusive)
	if n == notFound {
		return tzinfo.DateTimeOffset{}, false
	}
	dt4 := tzinfo.DateTime{Ticks: n}
	if must(zone.IsInvalidTime(dt4)) {
		return daylightTimeStart(zone, dt4), true
	}
	if isAmbiguous(zone, dt4) {
		return tzinfo.NewDateTimeOffset(dt4.Ticks, daylightOffset(zone, dt4)), true
	}
	return tzinfo.NewDateTimeOffset(dt4.Ticks, must(zone.GetUtcOffset(dt4))), true
}

// --- TimeZoneHelper --------------------------------------------------------

func isAmbiguous(zone *tzinfo.TimeZone, t tzinfo.DateTime) bool {
	return must(zone.IsAmbiguousTime(t.Add(1)))
}

func daylightOffset(zone *tzinfo.TimeZone, t tzinfo.DateTime) int64 {
	offs := must(zone.GetAmbiguousTimeOffsets(t.Add(1)))
	utc := must(zone.GetUtcOffset(t))
	if offs[0] != utc {
		return offs[0]
	}
	return offs[1]
}

func truncMinute(t tzinfo.DateTime) tzinfo.DateTime {
	return tzinfo.DateTime{Ticks: t.Ticks - t.Ticks%tzinfo.TicksPerMinute, Kind: t.Kind}
}

func daylightTimeStart(zone *tzinfo.TimeZone, invalid tzinfo.DateTime) tzinfo.DateTimeOffset {
	dt := truncMinute(invalid)
	for must(zone.IsInvalidTime(dt)) {
		dt = dt.Add(tzinfo.TicksPerMinute)
	}
	return tzinfo.NewDateTimeOffset(dt.Ticks, must(zone.GetUtcOffset(dt)))
}

func standardTimeStart(zone *tzinfo.TimeZone, ambiguous tzinfo.DateTime, dOff int64) tzinfo.DateTimeOffset {
	end := dstTransitionEnd(zone, ambiguous)
	utc := must(zone.GetUtcOffset(ambiguous))
	return tzinfo.NewDateTimeOffset(end.Ticks, dOff).ToOffset(utc)
}

func ambiguousIntervalEnd(zone *tzinfo.TimeZone, ambiguous tzinfo.DateTime) tzinfo.DateTimeOffset {
	end := dstTransitionEnd(zone, ambiguous)
	utc := must(zone.GetUtcOffset(ambiguous))
	return tzinfo.NewDateTimeOffset(end.Ticks, utc)
}

func daylightTimeEnd(zone *tzinfo.TimeZone, ambiguous tzinfo.DateTime, dOff int64) tzinfo.DateTimeOffset {
	return tzinfo.NewDateTimeOffset(dstTransitionEnd(zone, ambiguous).Add(-1).Ticks, dOff)
}

func dstTransitionEnd(zone *tzinfo.TimeZone, ambiguous tzinfo.DateTime) tzinfo.DateTime {
	dt := truncMinute(ambiguous)
	for must(zone.IsAmbiguousTime(dt)) {
		dt = dt.Add(tzinfo.TicksPerMinute)
	}
	return dt
}
