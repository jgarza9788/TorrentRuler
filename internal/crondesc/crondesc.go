// Package crondesc is a port of CronExpressionDescriptor 2.42.0's
// ExpressionDescriptor.GetDescription(expression) with default Options, as
// it behaves in globalization-invariant mode: the neutral (English)
// resources, invariant day and month names, and the 12-hour clock (the
// invariant culture's two-letter language name "iv" is not one of the
// 24-hour cultures).
package crondesc

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/jgarza9788/torrentruler/internal/third_party/regexp2"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

var resources = map[string]string{
	"EveryMinuteBetweenX0AndX1": "Every minute between {0} and {1}",
	"Fourth":                    "fourth",
	"ComaOnDayX0OfTheMonth":     ", on day {0} of the month",
	"AnErrorOccurredWhenGeneratingTheExpressionD": "An error occured when generating the expression description.  Check the cron expression syntax.",
	"ComaOnTheLastDayOfTheMonth":                  ", on the last day of the month",
	"FirstWeekday":                                "first weekday",
	"ComaEveryMinute":                             ", every minute",
	"EverySecond":                                 "every second",
	"AtX0SecondsPastTheMinute":                    "at {0} seconds past the minute",
	"CommaStartingX0":                             ", starting {0}",
	"EveryMinute":                                 "every minute",
	"EveryHour":                                   "every hour",
	"PMPeriod":                                    "PM",
	"Second":                                      "second",
	"SpaceAnd":                                    " and",
	"ComaEveryX0DaysOfTheWeek":                    ", every {0} days of the week",
	"ComaOnlyInYearX0":                            ", only in {0}",
	"SecondsX0ThroughX1PastTheMinute":             "seconds {0} through {1} past the minute",
	"WeekdayNearestDayX0":                         "weekday nearest day {0}",
	"EveryX0Minutes":                              "every {0} minutes",
	"ComaX0ThroughX1":                             ", {0} through {1}",
	"At":                                          "At",
	"ComaEveryHour":                               ", every hour",
	"ComaBetweenDayX0AndX1OfTheMonth":             ", between day {0} and {1} of the month",
	"Fifth":                                       "fifth",
	"First":                                       "first",
	"Third":                                       "third",
	"ComaEveryDay":                                ", every day",
	"BetweenX0AndX1":                              "between {0} and {1}",
	"SpaceX0OfTheMonth":                           " {0} of the month",
	"MinutesX0ThroughX1PastTheHour":               "minutes {0} through {1} past the hour",
	"AtSpace":                                     "At ",
	"ComaEveryX0Years":                            ", every {0} years",
	"EveryX0Hours":                                "every {0} hours",
	"ComaOnThe":                                   ", on the ",
	"CommaDaysBeforeTheLastDayOfTheMonth":         ", {0} days before the last day of the month",
	"ComaOnTheX0OfTheMonth":                       ", on the {0} of the month",
	"ComaEveryX0Months":                           ", every {0} months",
	"ComaOnTheLastX0OfTheMonth":                   ", on the last {0} of the month",
	"EveryX0Seconds":                              "every {0} seconds",
	"AMPeriod":                                    "AM",
	"ComaEveryX0Days":                             ", every {0} days",
	"AtX0MinutesPastTheHour":                      "at {0} minutes past the hour",
	"SpaceAndSpace":                               " and ",
	"ComaOnlyInX0":                                ", only in {0}",
	"ComaOnlyOnX0":                                ", only on {0}",
	"ComaOnTheLastWeekdayOfTheMonth":              ", on the last weekday of the month",
	"AtX0":                                        "at {0}",
}

// getString is ResourceManager.GetString; a missing name is null, which
// every caller in the library replaces through ?? or treats as "".
func getString(name string) string { return resources[name] }

// Error is the exception GetDescription throws.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

type fail struct{}

func throw() { panic(fail{}) }

var dayNames = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
var monthNames = []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}

// now is DateTime.Now (only its year is used, for validating month numbers,
// which every year accepts alike).
var now = time.Now

// GetDescription is ExpressionDescriptor.GetDescription(expression).
// isNull models a null expression.
func GetDescription(expression string, isNull bool) (string, error) {
	parts, err := parse(expression, isNull)
	if err != nil {
		return "", err
	}
	d := &descriptor{parts: parts}
	desc, ok := d.full()
	if !ok {
		return "", &Error{getString("AnErrorOccurredWhenGeneratingTheExpressionD")}
	}
	if len(desc) > 0 {
		u := utf16.Encode([]rune(desc))
		u[0] = toUpper16(u[0])
		desc = string(utf16.Decode(u))
	}
	return desc, nil
}

func toUpper16(c uint16) uint16 {
	if c >= 0xD800 && c <= 0xDFFF {
		return c
	}
	r := dotnet.UpperRune(rune(c))
	if r > 0xFFFF {
		return c
	}
	return uint16(r)
}

// --- ExpressionParser ------------------------------------------------------

func rx(p string, opts regexp2.RegexOptions) *regexp2.Regexp {
	return regexp2.MustCompile(p, opts)
}

var (
	reYear4      = rx(`\d{4}$`, regexp2.None)
	reDowDigit   = rx(`(^\d)|([^#/\s]\d)`, regexp2.None)
	reNonDigit   = rx(`\D`, regexp2.None)
	reStarSlash  = rx(`\*|\/`, regexp2.None)
	reAllDigits  = rx(`^\d+$`, regexp2.None)
	reWeekday    = rx(`(\d{1,2}W)|(W\d{1,2})`, regexp2.None)
	reLastMinus  = rx(`L-(\d{1,2})`, regexp2.None)
	reTrailComma = rx(`\, ?$`, regexp2.None)
	reDayNames   [7]*regexp2.Regexp
	reMonNames   [12]*regexp2.Regexp
)

func init() {
	for i, n := range []string{"SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"} {
		reDayNames[i] = rx(n, regexp2.IgnoreCase)
	}
	for i, n := range []string{"JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"} {
		reMonNames[i] = rx(n, regexp2.IgnoreCase)
	}
}

func isMatch(re *regexp2.Regexp, s string) bool {
	ok, err := re.MatchString(s)
	if err != nil {
		throw()
	}
	return ok
}

func replace(re *regexp2.Regexp, s, with string) string {
	r, err := re.Replace(s, with, -1, -1)
	if err != nil {
		throw()
	}
	return r
}

// splitSpaceRemoveEmpty is Split(new[] {' '}, RemoveEmptyEntries).
func splitSpaceRemoveEmpty(s string) []string {
	var out []string
	for _, p := range strings.Split(s, " ") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parse(expr string, isNull bool) (parts []string, err error) {
	if isNull || expr == "" {
		return nil, &Error{"Field 'expression' not found."}
	}
	parts = make([]string, 7)
	a := splitSpaceRemoveEmpty(expr)
	switch {
	case len(a) < 5:
		return nil, &Error{"Error: Expression only has " + strconv.Itoa(len(a)) + " parts.  At least 5 part are required."}
	case len(a) == 5:
		copy(parts[1:], a)
	case len(a) == 6:
		ok, rerr := reYear4.MatchString(a[5])
		if rerr != nil {
			return nil, &Error{rerr.Error()}
		}
		if ok || a[4] == "?" || a[2] == "?" {
			copy(parts[1:], a)
		} else {
			copy(parts, a)
		}
	case len(a) == 7:
		parts = a
	default:
		return nil, &Error{"Error: Expression has too many parts (" + strconv.Itoa(len(a)) + ").  Expression must not have more than 7 parts."}
	}
	normalize(parts)
	return parts, nil
}

func normalize(p []string) {
	p[3] = strings.ReplaceAll(p[3], "?", "*")
	p[5] = strings.ReplaceAll(p[5], "?", "*")
	for _, i := range []int{0, 1, 2} {
		if strings.HasPrefix(p[i], "0/") {
			p[i] = strings.ReplaceAll(p[i], "0/", "*/")
		}
	}
	for _, i := range []int{3, 4, 5, 6} {
		if strings.HasPrefix(p[i], "1/") {
			p[i] = strings.ReplaceAll(p[i], "1/", "*/")
		}
	}
	r, err := reDowDigit.ReplaceFunc(p[5], func(m regexp2.Match) string {
		v := m.String()
		digits, err := reNonDigit.Replace(v, "", -1, -1)
		if err != nil {
			throw()
		}
		to := digits
		if digits == "7" {
			to = "0"
		}
		return strings.ReplaceAll(v, digits, to)
	}, -1, -1)
	if err == nil {
		p[5] = r
	}
	if p[3] == "?" {
		p[3] = "*"
	}
	for i := 0; i <= 6; i++ {
		p[5] = replace(reDayNames[i], p[5], strconv.Itoa(i))
	}
	for m := 1; m <= 12; m++ {
		p[4] = replace(reMonNames[m-1], p[4], strconv.Itoa(m))
	}
	if p[0] == "0" {
		p[0] = ""
	}
	if !strings.ContainsAny(p[2], ",-*/") && (isMatch(reStarSlash, p[1]) || isMatch(reStarSlash, p[0])) {
		p[2] = p[2] + "-" + p[2]
	}
	for i := range p {
		if p[i] == "*/1" {
			p[i] = "*"
		}
		if !strings.Contains(p[i], "/") {
			continue
		}
		if !strings.ContainsAny(p[i], "*-,") {
			var max string
			switch i {
			case 4:
				max = "12"
			case 5:
				max = "6"
			case 6:
				max = "9999"
			}
			if max != "" {
				s := strings.Split(p[i], "/")
				p[i] = s[0] + "-" + max + "/" + s[1]
			}
		}
	}
}

// --- ExpressionDescriptor --------------------------------------------------

type descriptor struct{ parts []string }

func format(f string, args ...string) string {
	// The formats are the library's own resource strings, which only use
	// {0} and {1}; a placeholder without an argument is a FormatException.
	var b strings.Builder
	for i := 0; i < len(f); i++ {
		c := f[i]
		if c == '{' {
			if i+1 < len(f) && f[i+1] == '{' {
				b.WriteByte('{')
				i++
				continue
			}
			j := strings.IndexByte(f[i:], '}')
			if j < 0 {
				throw()
			}
			n, err := strconv.Atoi(f[i+1 : i+j])
			if err != nil || n < 0 || n >= len(args) {
				throw()
			}
			b.WriteString(args[n])
			i += j
			continue
		}
		if c == '}' {
			if i+1 < len(f) && f[i+1] == '}' {
				b.WriteByte('}')
				i++
				continue
			}
			throw()
		}
		b.WriteByte(c)
	}
	return b.String()
}

// toInt32 is Convert.ToInt32(string).
func toInt32(s string) int {
	v, ok := dotnet.ParseInt32(s)
	if !ok {
		throw()
	}
	return int(v)
}

func (d *descriptor) full() (desc string, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, is := r.(fail); is {
				desc, ok = "", false
				return
			}
			panic(r)
		}
	}()
	tod := d.timeOfDay()
	dom := d.dayOfMonth()
	month := d.month()
	dow := d.dayOfWeek()
	year := d.year()
	desc = tod + dom + dow + month + year
	// TransformVerbosity(description, false)
	desc = strings.ReplaceAll(desc, getString("ComaEveryMinute"), "")
	desc = strings.ReplaceAll(desc, getString("ComaEveryHour"), "")
	desc = strings.ReplaceAll(desc, getString("ComaEveryDay"), "")
	desc = replace(reTrailComma, desc, "")
	return desc, true
}

const special = "/-,*"

func (d *descriptor) timeOfDay() string {
	sec, min, hour := d.parts[0], d.parts[1], d.parts[2]
	var b strings.Builder
	switch {
	case !strings.ContainsAny(min, special) && !strings.ContainsAny(hour, special) && !strings.ContainsAny(sec, special):
		b.WriteString(getString("AtSpace"))
		b.WriteString(formatTime(hour, min, sec))
	case sec == "" && strings.Contains(min, "-") && !strings.Contains(min, ",") && !strings.ContainsAny(hour, special):
		a := strings.Split(min, "-")
		b.WriteString(format(getString("EveryMinuteBetweenX0AndX1"), formatTime(hour, a[0], ""), formatTime(hour, a[1], "")))
	case sec == "" && strings.Contains(hour, ",") && !strings.Contains(hour, "-") && !strings.ContainsAny(min, special):
		a := strings.Split(hour, ",")
		b.WriteString(getString("At"))
		for i := range a {
			b.WriteString(" ")
			b.WriteString(formatTime(a[i], min, ""))
			if i < len(a)-2 {
				b.WriteString(",")
			}
			if i == len(a)-2 {
				b.WriteString(getString("SpaceAnd"))
			}
		}
	default:
		s := d.seconds()
		m := d.minutes()
		h := d.hours()
		b.WriteString(s)
		if b.Len() > 0 && len(m) > 0 {
			b.WriteString(", ")
		}
		b.WriteString(m)
		if b.Len() > 0 && len(hour) > 0 {
			b.WriteString(", ")
		}
		b.WriteString(h)
	}
	return b.String()
}

type segmentFns struct {
	single, interval, between, desc, rng func(string) string
}

func ident(s string) string { return s }

func (d *descriptor) seconds() string {
	return segment(d.parts[0], getString("EverySecond"), segmentFns{
		single:   ident,
		interval: func(s string) string { return format(getString("EveryX0Seconds"), s) },
		between:  func(string) string { return getString("SecondsX0ThroughX1PastTheMinute") },
		desc: func(s string) string {
			if _, ok := dotnet.ParseInt32(s); ok {
				if s == "0" {
					return ""
				}
				return getString("AtX0SecondsPastTheMinute")
			}
			return getString("AtX0SecondsPastTheMinute")
		},
		rng: func(string) string { return getString("ComaX0ThroughX1") },
	})
}

func (d *descriptor) minutes() string {
	secExpr := d.parts[0]
	return segment(d.parts[1], getString("EveryMinute"), segmentFns{
		single:   ident,
		interval: func(s string) string { return format(getString("EveryX0Minutes"), s) },
		between:  func(string) string { return getString("MinutesX0ThroughX1PastTheHour") },
		desc: func(s string) string {
			if _, ok := dotnet.ParseInt32(s); ok {
				if s == "0" && secExpr == "" {
					return ""
				}
				return getString("AtX0MinutesPastTheHour")
			}
			return getString("AtX0MinutesPastTheHour")
		},
		rng: func(string) string { return getString("ComaX0ThroughX1") },
	})
}

func (d *descriptor) hours() string {
	return segment(d.parts[2], getString("EveryHour"), segmentFns{
		single:   func(s string) string { return formatTime(s, "0", "") },
		interval: func(s string) string { return format(getString("EveryX0Hours"), s) },
		between:  func(string) string { return getString("BetweenX0AndX1") },
		desc:     func(string) string { return getString("AtX0") },
		rng:      func(string) string { return getString("ComaX0ThroughX1") },
	})
}

func dayName(s string) string {
	n := toInt32(s)
	if n < 0 || n > 6 {
		throw()
	}
	return dayNames[n]
}

func (d *descriptor) dayOfWeek() string {
	if d.parts[5] == "*" {
		return ""
	}
	return segment(d.parts[5], getString("ComaEveryDay"), segmentFns{
		single: func(s string) string {
			var t string
			if i := strings.Index(s, "#"); i >= 0 {
				t = s[:i]
			} else if strings.Contains(s, "L") {
				t = strings.ReplaceAll(s, "L", "")
			} else {
				t = s
			}
			return dayName(t)
		},
		interval: func(s string) string { return format(getString("ComaEveryX0DaysOfTheWeek"), s) },
		between:  func(string) string { return getString("ComaX0ThroughX1") },
		desc: func(s string) string {
			if i := strings.Index(s, "#"); i >= 0 {
				var nth string
				switch s[i+1:] {
				case "1":
					nth = getString("First")
				case "2":
					nth = getString("Second")
				case "3":
					nth = getString("Third")
				case "4":
					nth = getString("Fourth")
				case "5":
					nth = getString("Fifth")
				}
				return getString("ComaOnThe") + nth + getString("SpaceX0OfTheMonth")
			}
			if strings.Contains(s, "L") {
				return getString("ComaOnTheLastX0OfTheMonth")
			}
			return getString("ComaOnlyOnX0")
		},
		rng: func(string) string { return getString("ComaX0ThroughX1") },
	})
}

func (d *descriptor) month() string {
	return segment(d.parts[4], "", segmentFns{
		single: func(s string) string {
			m := toInt32(s)
			_ = now().Year()
			if m < 1 || m > 12 {
				throw()
			}
			return monthNames[m-1]
		},
		interval: func(s string) string { return format(getString("ComaEveryX0Months"), s) },
		between:  func(string) string { return getString("ComaX0ThroughX1") },
		desc:     func(string) string { return getString("ComaOnlyInX0") },
		rng:      func(string) string { return getString("ComaX0ThroughX1") },
	})
}

func (d *descriptor) dayOfMonth() string {
	e := d.parts[3]
	switch e {
	case "L":
		return getString("ComaOnTheLastDayOfTheMonth")
	case "WL", "LW":
		return getString("ComaOnTheLastWeekdayOfTheMonth")
	}
	if m, err := reWeekday.FindStringMatch(e); err != nil {
		throw()
	} else if m != nil {
		n := intParse(strings.ReplaceAll(m.String(), "W", ""))
		var t string
		if n == 1 {
			t = getString("FirstWeekday")
		} else {
			t = format(getString("WeekdayNearestDayX0"), strconv.Itoa(n))
		}
		return format(getString("ComaOnTheX0OfTheMonth"), t)
	}
	if m, err := reLastMinus.FindStringMatch(e); err != nil {
		throw()
	} else if m != nil {
		return format(getString("CommaDaysBeforeTheLastDayOfTheMonth"), m.GroupByNumber(1).String())
	}
	if e == "*" && d.parts[5] != "*" {
		return ""
	}
	return segment(e, getString("ComaEveryDay"), segmentFns{
		single: ident,
		interval: func(s string) string {
			if s == "1" {
				return getString("ComaEveryDay")
			}
			return getString("ComaEveryX0Days")
		},
		between: func(string) string { return getString("ComaBetweenDayX0AndX1OfTheMonth") },
		desc:    func(string) string { return getString("ComaOnDayX0OfTheMonth") },
		rng:     func(string) string { return getString("ComaX0ThroughX1") },
	})
}

// intParse is int.Parse(string).
func intParse(s string) int { return toInt32(s) }

func (d *descriptor) year() string {
	return segment(d.parts[6], "", segmentFns{
		single: func(s string) string {
			if !isMatch(reAllDigits, s) {
				return s
			}
			y := toInt32(s)
			if y < 1 || y > 9999 {
				throw()
			}
			return padLeft(strconv.Itoa(y), 4)
		},
		interval: func(s string) string { return format(getString("ComaEveryX0Years"), s) },
		between:  func(string) string { return getString("ComaX0ThroughX1") },
		desc:     func(string) string { return getString("ComaOnlyInYearX0") },
		rng:      func(string) string { return getString("ComaX0ThroughX1") },
	})
}

func segment(expr, all string, f segmentFns) string {
	switch {
	case expr == "":
		return ""
	case expr == "*":
		return all
	case !strings.ContainsAny(expr, "/-,"):
		return format(f.desc(expr), f.single(expr))
	case strings.Contains(expr, "/"):
		a := strings.Split(expr, "/")
		text := format(f.interval(a[1]), f.single(a[1]))
		if strings.Contains(a[0], "-") {
			t2 := between(a[0], f.between, f.single)
			if !strings.HasPrefix(t2, ", ") {
				text += ", "
			}
			text += t2
		} else if !strings.ContainsAny(a[0], "*,") {
			t3 := format(f.desc(a[0]), f.single(a[0]))
			t3 = strings.ReplaceAll(t3, ", ", "")
			text += format(getString("CommaStartingX0"), t3)
		}
		return text
	case strings.Contains(expr, ","):
		a := strings.Split(expr, ",")
		t := ""
		for i := range a {
			if i > 0 && len(a) > 2 {
				t += ","
				if i < len(a)-1 {
					t += " "
				}
			}
			if i > 0 && len(a) > 1 && (i == len(a)-1 || len(a) == 2) {
				t += getString("SpaceAndSpace")
			}
			if strings.Contains(a[i], "-") {
				t5 := between(a[i], f.rng, f.single)
				t += strings.ReplaceAll(t5, ", ", "")
			} else {
				t += f.single(a[i])
			}
		}
		return format(f.desc(expr), t)
	case strings.Contains(expr, "-"):
		return between(expr, f.between, f.single)
	}
	return ""
}

func between(expr string, fmtFn, single func(string) string) string {
	a := strings.Split(expr, "-")
	t1 := single(a[0])
	t2 := single(a[1])
	t2 = strings.ReplaceAll(t2, ":00", ":59")
	return format(fmtFn(expr), t1, t2)
}

func padLeft(s string, n int) string {
	for dotnet.Len16(s) < n {
		s = "0" + s
	}
	return s
}

func formatTime(hourExpr, minuteExpr, secondExpr string) string {
	h := toInt32(hourExpr)
	period := getString("AMPeriod")
	if h >= 12 {
		period = getString("PMPeriod")
	}
	if len(period) > 0 {
		period = " " + period
	}
	if h > 12 {
		h -= 12
	}
	if h == 0 {
		h = 12
	}
	m := strconv.Itoa(toInt32(minuteExpr))
	s := ""
	if secondExpr != "" {
		s = ":" + padLeft(strconv.Itoa(toInt32(secondExpr)), 2)
	}
	return padLeft(strconv.Itoa(h), 2) + ":" + padLeft(m, 2) + s + period
}
