package dotnet

import (
	"strconv"
	"strings"
	"time"
)

var (
	invDayAbbr   = []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	invDayFull   = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
	invMonthAbbr = []string{"", "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
	invMonthFull = []string{"", "January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}
)

func pad(v, n int) string {
	s := strconv.Itoa(v)
	for len(s) < n {
		s = "0" + s
	}
	return s
}

// FormatDateTimeOffset is DateTimeOffset.ToString(format, InvariantCulture) for a custom
// pattern (or the standard "u"); t carries the value's own offset.
func FormatDateTimeOffset(t time.Time, format string) string {
	if format == "u" {
		t = t.UTC()
		format = "yyyy'-'MM'-'dd HH':'mm':'ss'Z'"
	}
	_, off := t.Zone()
	var b strings.Builder
	rs := []rune(format)
	run := func(i int) int {
		n := 1
		for i+n < len(rs) && rs[i+n] == rs[i] {
			n++
		}
		return n
	}
	for i := 0; i < len(rs); {
		c := rs[i]
		switch c {
		case 'd':
			n := run(i)
			switch {
			case n == 1:
				b.WriteString(strconv.Itoa(t.Day()))
			case n == 2:
				b.WriteString(pad(t.Day(), 2))
			case n == 3:
				b.WriteString(invDayAbbr[t.Weekday()])
			default:
				b.WriteString(invDayFull[t.Weekday()])
			}
			i += n
		case 'M':
			n := run(i)
			switch {
			case n == 1:
				b.WriteString(strconv.Itoa(int(t.Month())))
			case n == 2:
				b.WriteString(pad(int(t.Month()), 2))
			case n == 3:
				b.WriteString(invMonthAbbr[t.Month()])
			default:
				b.WriteString(invMonthFull[t.Month()])
			}
			i += n
		case 'y':
			n := run(i)
			y := t.Year()
			if n <= 2 {
				b.WriteString(pad(y%100, n))
			} else {
				b.WriteString(pad(y, n))
			}
			i += n
		case 'H':
			n := run(i)
			b.WriteString(pad(t.Hour(), min(n, 2)))
			i += n
		case 'h':
			n := run(i)
			h := t.Hour() % 12
			if h == 0 {
				h = 12
			}
			b.WriteString(pad(h, min(n, 2)))
			i += n
		case 'm':
			n := run(i)
			b.WriteString(pad(t.Minute(), min(n, 2)))
			i += n
		case 's':
			n := run(i)
			b.WriteString(pad(t.Second(), min(n, 2)))
			i += n
		case 't':
			n := run(i)
			ap := "AM"
			if t.Hour() >= 12 {
				ap = "PM"
			}
			if n == 1 {
				ap = ap[:1]
			}
			b.WriteString(ap)
			i += n
		case 'f', 'F':
			n := run(i)
			frac := pad(t.Nanosecond()/100, 7)[:min(n, 7)]
			if c == 'F' {
				frac = strings.TrimRight(frac, "0")
			}
			b.WriteString(frac)
			i += n
		case 'z':
			n := run(i)
			sign := "+"
			o := off
			if o < 0 {
				sign, o = "-", -o
			}
			switch {
			case n == 1:
				b.WriteString(sign + strconv.Itoa(o/3600))
			case n == 2:
				b.WriteString(sign + pad(o/3600, 2))
			default:
				b.WriteString(sign + pad(o/3600, 2) + ":" + pad(o%3600/60, 2))
			}
			i += n
		case 'K':
			sign := "+"
			o := off
			if o < 0 {
				sign, o = "-", -o
			}
			b.WriteString(sign + pad(o/3600, 2) + ":" + pad(o%3600/60, 2))
			i++
		case '\'', '"':
			j := i + 1
			for j < len(rs) && rs[j] != c {
				if rs[j] == '\\' && j+1 < len(rs) {
					j++
				}
				b.WriteRune(rs[j])
				j++
			}
			i = j + 1
		case '\\':
			if i+1 < len(rs) {
				b.WriteRune(rs[i+1])
			}
			i += 2
		case '%':
			i++
		default:
			b.WriteRune(c)
			i++
		}
	}
	return b.String()
}
