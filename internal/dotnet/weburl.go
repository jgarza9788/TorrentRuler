package dotnet

import (
	"strings"
	"unicode/utf8"
)

// WebUtilityUrlEncode is System.Net.WebUtility.UrlEncode: UTF-8 bytes, with letters, digits
// and -_.!*() kept, space as '+', everything else as %XX (upper-case hex).
func WebUtilityUrlEncode(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	var b strings.Builder
	const hexU = "0123456789ABCDEF"
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.IndexByte("-_.!*()", c) >= 0:
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte(hexU[c>>4])
			b.WriteByte(hexU[c&15])
		}
	}
	return b.String()
}

// WebUtilityUrlDecode is System.Net.WebUtility.UrlDecode: '+' is a space, %XX a byte; runs of
// bytes are decoded as UTF-8 (invalid sequences become U+FFFD); anything else is kept.
func WebUtilityUrlDecode(s string) string {
	var out strings.Builder
	var pending []byte
	flush := func() {
		if len(pending) == 0 {
			return
		}
		for len(pending) > 0 {
			r, n := utf8.DecodeRune(pending)
			if r == utf8.RuneError && n <= 1 {
				out.WriteRune('\uFFFD')
				n = invalidUTF8Len(pending)
			} else {
				out.WriteRune(r)
			}
			pending = pending[n:]
		}
	}
	hexv := func(c byte) int {
		switch {
		case c >= '0' && c <= '9':
			return int(c - '0')
		case c >= 'a' && c <= 'f':
			return int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			return int(c-'A') + 10
		}
		return -1
	}
	for i := 0; i < len(s); {
		c := s[i]
		if c == '+' {
			flush()
			out.WriteByte(' ')
			i++
			continue
		}
		if c == '%' && i+2 < len(s) {
			h, l := hexv(s[i+1]), hexv(s[i+2])
			if h >= 0 && l >= 0 {
				pending = append(pending, byte(h<<4|l))
				i += 3
				continue
			}
		}
		flush()
		r, n := utf8.DecodeRuneInString(s[i:])
		out.WriteRune(r)
		i += n
	}
	flush()
	return out.String()
}

// invalidUTF8Len is how many bytes .NET's UTF-8 decoder replaces with one U+FFFD at the start
// of b (a maximal invalid subsequence, as the Unicode "substitution of maximal subparts").
func invalidUTF8Len(b []byte) int {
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
