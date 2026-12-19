// Package dotnet reproduces .NET formatting and parsing behaviour the original application's
// output depended on (DateTimeOffset round-trip format, number formats).
package dotnet

import (
	"fmt"
	"time"
)

// FormatO is DateTimeOffset.ToString("o"): yyyy-MM-ddTHH:mm:ss.fffffffzzz, 100ns precision.
func FormatO(t time.Time) string {
	_, off := t.Zone()
	sign := '+'
	if off < 0 {
		sign = '-'
		off = -off
	}
	return fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02d.%07d%c%02d:%02d",
		t.Year(), int(t.Month()), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond()/100,
		sign, off/3600, (off%3600)/60)
}

// FormatOUtc formats a UTC DateTime (Kind=Utc) with "o": ...fffffffZ.
func FormatOUtc(t time.Time) string {
	t = t.UTC()
	return fmt.Sprintf("%04d-%02d-%02dT%02d:%02d:%02d.%07dZ",
		t.Year(), int(t.Month()), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond()/100)
}

// TruncateTicks drops precision below .NET's 100ns tick.
func TruncateTicks(t time.Time) time.Time { return t.Truncate(100 * time.Nanosecond) }

// Now is replaceable for tests.
var Now = time.Now

// UtcNow is DateTimeOffset.UtcNow (overridable through Now).
func UtcNow() time.Time { return Now().UTC() }

// unixEpochTicks is DateTime.UnixEpoch.Ticks.
const unixEpochTicks = 621355968000000000

// Ticks is the .NET UtcTicks of t (100ns units since 0001-01-01 UTC).
func Ticks(t time.Time) int64 {
	return unixEpochTicks + t.Unix()*10_000_000 + int64(t.Nanosecond())/100
}

// TicksBetween is (a - b).Ticks without time.Duration's ±292-year saturation.
func TicksBetween(a, b time.Time) int64 { return Ticks(a) - Ticks(b) }

func daysIn(y, m int) int {
	return time.Date(y, time.Month(m)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}
