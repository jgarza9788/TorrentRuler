package dotnet

import "time"

// ParseJSONDateTimeOffset is System.Text.Json's DateTimeOffset reading
// (Utf8JsonReader.TryGetDateTimeOffset): the ISO 8601-1:2019 extended profile only.
// A value without an offset is local time.
func ParseJSONDateTimeOffset(s string) (time.Time, bool) {
	if len(s) < 10 || len(s) > 42 {
		return time.Time{}, false
	}
	var p stjParse
	if !p.parse([]byte(s)) {
		return time.Time{}, false
	}
	if p.offsetToken == 'Z' || p.offsetToken == '+' || p.offsetToken == '-' {
		return p.createOffset()
	}
	if !p.validDate() {
		return time.Time{}, false
	}
	t := time.Date(p.year, time.Month(p.month), p.day, p.hour, p.minute, p.second, p.fraction*100, time.Local)
	_, off := t.Zone()
	t = time.Date(p.year, time.Month(p.month), p.day, p.hour, p.minute, p.second, p.fraction*100, time.FixedZone("", off))
	if u := t.UTC(); u.Year() < 1 || u.Year() > 9999 {
		return time.Time{}, false
	}
	return t, true
}

type stjParse struct {
	year, month, day, hour, minute, second, fraction int
	offsetHours, offsetMinutes                       int
	offsetToken                                      byte
}

func twoDigits(b []byte, v *int) bool {
	a, c := int(b[0])-'0', int(b[1])-'0'
	if a < 0 || a > 9 || c < 0 || c > 9 {
		*v = 0
		return false
	}
	*v = a*10 + c
	return true
}

func (p *stjParse) parse(s []byte) bool {
	for i := 0; i < 4; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	p.year = int(s[0]-'0')*1000 + int(s[1]-'0')*100 + int(s[2]-'0')*10 + int(s[3]-'0')
	if s[4] != '-' || !twoDigits(s[5:7], &p.month) || s[7] != '-' || !twoDigits(s[8:10], &p.day) {
		return false
	}
	if len(s) == 10 {
		return true
	}
	if len(s) < 16 {
		return false
	}
	if s[10] != 'T' || s[13] != ':' || !twoDigits(s[11:13], &p.hour) || !twoDigits(s[14:16], &p.minute) {
		return false
	}
	if len(s) == 16 {
		return true
	}
	b := s[16]
	i := 17
	switch b {
	case 'Z':
		p.offsetToken = 'Z'
		return i == len(s)
	case '+', '-':
		p.offsetToken = b
		return p.parseOffset(s[i:])
	case ':':
	default:
		return false
	}
	if len(s) < 19 || !twoDigits(s[17:19], &p.second) {
		return false
	}
	if len(s) == 19 {
		return true
	}
	b = s[19]
	i = 20
	switch b {
	case 'Z':
		p.offsetToken = 'Z'
		return i == len(s)
	case '+', '-':
		p.offsetToken = b
		return p.parseOffset(s[i:])
	case '.':
	default:
		return false
	}
	if len(s) < 21 {
		return false
	}
	digits := 0
	end := i + 16
	if end > len(s) {
		end = len(s)
	}
	for ; i < end; i++ {
		b = s[i]
		if b < '0' || b > '9' {
			break
		}
		if digits < 7 {
			p.fraction = p.fraction*10 + int(b-'0')
			digits++
		}
	}
	if p.fraction != 0 {
		for ; digits < 7; digits++ {
			p.fraction *= 10
		}
	}
	if i == len(s) {
		return true
	}
	b = s[i]
	i++
	switch b {
	case 'Z':
		p.offsetToken = 'Z'
		return i == len(s)
	case '+', '-':
		p.offsetToken = b
		return p.parseOffset(s[i:])
	}
	return false
}

func (p *stjParse) parseOffset(o []byte) bool {
	if len(o) < 2 || !twoDigits(o[:2], &p.offsetHours) {
		return false
	}
	if len(o) == 2 {
		return true
	}
	if len(o) != 5 || o[2] != ':' || !twoDigits(o[3:5], &p.offsetMinutes) {
		return false
	}
	return true
}

func (p *stjParse) validDate() bool {
	if p.year == 0 || p.month < 1 || p.month > 12 {
		return false
	}
	if p.day < 1 || p.day > daysIn(p.year, p.month) {
		return false
	}
	return p.hour <= 23 && p.minute <= 59 && p.second <= 59
}

func (p *stjParse) createOffset() (time.Time, bool) {
	if !p.validDate() {
		return time.Time{}, false
	}
	if p.offsetHours > 14 || p.offsetMinutes > 59 || (p.offsetHours == 14 && p.offsetMinutes != 0) {
		return time.Time{}, false
	}
	off := p.offsetHours*3600 + p.offsetMinutes*60
	if p.offsetToken == '-' {
		off = -off
	}
	t := time.Date(p.year, time.Month(p.month), p.day, p.hour, p.minute, p.second, p.fraction*100, time.FixedZone("", off))
	if u := t.UTC(); u.Year() < 1 || u.Year() > 9999 {
		return time.Time{}, false
	}
	return t, true
}
