package dotnet

import (
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func isNumWhite(c byte) bool { return c == ' ' || (c >= 0x09 && c <= 0x0D) }

// ParseDouble is double.TryParse with invariant culture and NumberStyles.Float
// (allowThousands false) or the default Float|AllowThousands (allowThousands true).
func ParseDouble(s string, allowThousands bool) (float64, bool) {
	i, j := 0, len(s)
	for i < j && isNumWhite(s[i]) {
		i++
	}
	for j > i && isNumWhite(s[j-1]) {
		j--
	}
	t := s[i:j]
	if t == "" {
		return 0, false
	}
	if f, ok := parseNumberBody(t, allowThousands); ok {
		return f, true
	}
	body := t
	neg := false
	if body[0] == '+' || body[0] == '-' {
		neg = body[0] == '-'
		body = body[1:]
	}
	switch {
	case EqualsIgnoreCase(body, "Infinity"):
		if neg {
			return math.Inf(-1), true
		}
		return math.Inf(1), true
	case EqualsIgnoreCase(body, "NaN"):
		return math.NaN(), true
	}
	return 0, false
}

func parseNumberBody(t string, allowThousands bool) (float64, bool) {
	var b strings.Builder
	k := 0
	if t[k] == '+' || t[k] == '-' {
		b.WriteByte(t[k])
		k++
	}
	digits := 0
	for k < len(t) {
		c := t[k]
		if c >= '0' && c <= '9' {
			b.WriteByte(c)
			digits++
			k++
		} else if c == ',' && allowThousands && digits > 0 {
			k++
		} else {
			break
		}
	}
	if k < len(t) && t[k] == '.' {
		b.WriteByte('.')
		k++
		for k < len(t) && t[k] >= '0' && t[k] <= '9' {
			b.WriteByte(t[k])
			digits++
			k++
		}
	}
	if digits == 0 {
		return 0, false
	}
	if k < len(t) && (t[k] == 'e' || t[k] == 'E') {
		e := k + 1
		if e < len(t) && (t[e] == '+' || t[e] == '-') {
			e++
		}
		start := e
		for e < len(t) && t[e] >= '0' && t[e] <= '9' {
			e++
		}
		if e == start {
			return 0, false
		}
		b.WriteString("e")
		b.WriteString(t[k+1 : e])
		k = e
	}
	if k != len(t) {
		return 0, false
	}
	f, err := strconv.ParseFloat(b.String(), 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f, true // ±Inf or 0, as .NET
		}
		return 0, false
	}
	return f, true
}

// RoundToEven is Math.Round(double) (banker's rounding).
func RoundToEven(f float64) float64 { return math.RoundToEven(f) }

// SaturatingInt32 is .NET 9's (int) conversion of a double: saturating, NaN to 0.
func SaturatingInt32(f float64) int {
	switch {
	case f != f:
		return 0
	case f >= math.MaxInt32:
		return math.MaxInt32
	case f <= math.MinInt32:
		return math.MinInt32
	}
	return int(int32(f))
}

// SaturatingInt64 is .NET 9's (long) conversion of a double.
func SaturatingInt64(f float64) int64 {
	switch {
	case f != f:
		return 0
	case f >= 9.223372036854775807e18:
		return math.MaxInt64
	case f <= -9.223372036854775808e18:
		return math.MinInt64
	}
	return int64(f)
}

// ArgumentOutOfRangeError is ArgumentOutOfRangeException.
type ArgumentOutOfRangeError struct{ Msg string }

func (e *ArgumentOutOfRangeError) Error() string { return e.Msg }

// FromUnixTimeSeconds is DateTimeOffset.FromUnixTimeSeconds.
func FromUnixTimeSeconds(sec int64) (time.Time, error) {
	if sec < -62135596800 || sec > 253402300799 {
		return time.Time{}, &ArgumentOutOfRangeError{Msg: "Valid values are between -62135596800 and 253402300799, inclusive. (Parameter 'seconds')"}
	}
	return time.Unix(sec, 0).UTC(), nil
}

// DecodeUTF8 decodes bytes the way .NET's UTF8Encoding does: a leading BOM is dropped when
// stripBOM is set, and each maximal invalid subsequence becomes one U+FFFD.
func DecodeUTF8(b []byte, stripBOM bool) string {
	if stripBOM && len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		b = b[3:]
	}
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b))
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		if r != utf8.RuneError || size > 1 {
			sb.WriteRune(r)
			i += size
			continue
		}
		// Invalid: consume the maximal subpart of a well-formed sequence.
		sb.WriteRune(utf8.RuneError)
		i += maximalSubpart(b[i:])
	}
	return sb.String()
}

func maximalSubpart(b []byte) int {
	c := b[0]
	var need int
	lo, hi := byte(0x80), byte(0xBF)
	switch {
	case c >= 0xC2 && c <= 0xDF:
		need = 1
	case c == 0xE0:
		need, lo = 2, 0xA0
	case c >= 0xE1 && c <= 0xEC, c == 0xEE, c == 0xEF:
		need = 2
	case c == 0xED:
		need, hi = 2, 0x9F
	case c == 0xF0:
		need, lo = 3, 0x90
	case c >= 0xF1 && c <= 0xF3:
		need = 3
	case c == 0xF4:
		need, hi = 3, 0x8F
	default:
		return 1
	}
	n := 1
	for k := 0; k < need && n < len(b); k++ {
		x := b[n]
		if k == 0 {
			if x < lo || x > hi {
				return n
			}
		} else if x < 0x80 || x > 0xBF {
			return n
		}
		n++
	}
	return n
}

func (e *ArgumentOutOfRangeError) ExceptionType() string { return "ArgumentOutOfRangeException" }
