// Package web is the HTTP front end: the Razor Pages site, its cookie authentication,
// antiforgery, TempData and static assets, reproduced from the ASP.NET Core 9 app.
package web

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// seqLen reports the UTF-8 sequence at s[i:]: its length and whether it is well-formed. An
// ill-formed sequence's length is its maximal subpart (Unicode 3.9, Table 3-7), which .NET's
// UTF8Encoding decodes as one U+FFFD.
func seqLen(s string, i int) (int, bool) {
	c := s[i]
	if c < 0x80 {
		return 1, true
	}
	n, lo, hi := 0, byte(0x80), byte(0xBF)
	switch {
	case c >= 0xC2 && c <= 0xDF:
		n = 2
	case c == 0xE0:
		n, lo = 3, 0xA0
	case c >= 0xE1 && c <= 0xEC, c == 0xEE, c == 0xEF:
		n = 3
	case c == 0xED:
		n, hi = 3, 0x9F
	case c == 0xF0:
		n, lo = 4, 0x90
	case c >= 0xF1 && c <= 0xF3:
		n = 4
	case c == 0xF4:
		n, hi = 4, 0x8F
	default:
		return 1, false
	}
	j := i + 1
	for k := 1; k < n && j < len(s); k++ {
		l, h := byte(0x80), byte(0xBF)
		if k == 1 {
			l, h = lo, hi
		}
		if s[j] < l || s[j] > h {
			break
		}
		j++
	}
	return j - i, j-i == n
}

// ValidUTF8 replaces ill-formed UTF-8 the way .NET decodes request bytes.
func ValidUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); {
		n, ok := seqLen(s, i)
		if ok {
			b.WriteString(s[i : i+n])
		} else {
			b.WriteString("\uFFFD")
		}
		i += n
	}
	return b.String()
}

// HtmlEncode is System.Text.Encodings.Web.HtmlEncoder.Default (what Razor's @ expressions use):
// printable ASCII passes through except " & ' + < >, everything else becomes &#xHEX;, and an
// ill-formed sequence becomes &#xFFFD;.
func HtmlEncode(s string) string {
	i := 0
	for i < len(s) && htmlPlain(s[i]) {
		i++
	}
	if i == len(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 16)
	b.WriteString(s[:i])
	for i < len(s) {
		c := s[i]
		if c < 0x80 {
			switch {
			case htmlPlain(c):
				b.WriteByte(c)
			case c == '<':
				b.WriteString("&lt;")
			case c == '>':
				b.WriteString("&gt;")
			case c == '&':
				b.WriteString("&amp;")
			case c == '"':
				b.WriteString("&quot;")
			default:
				writeHexEntity(&b, rune(c))
			}
			i++
			continue
		}
		n, ok := seqLen(s, i)
		r := rune(0xFFFD)
		if ok {
			r, _ = utf8.DecodeRuneInString(s[i:])
		}
		writeHexEntity(&b, r)
		i += n
	}
	return b.String()
}

func htmlPlain(c byte) bool {
	if c < 0x20 || c > 0x7E {
		return false
	}
	switch c {
	case '"', '&', '\'', '+', '<', '>':
		return false
	}
	return true
}

func writeHexEntity(b *strings.Builder, r rune) {
	b.WriteString("&#x")
	b.WriteString(strings.ToUpper(strconv.FormatInt(int64(r), 16)))
	b.WriteByte(';')
}

// upperInv is String.ToUpperInvariant.
func upperInv(s string) string { return strings.Map(dotnet.UpperRune, s) }

// urlEncodeQuery is System.Text.Encodings.Web.UrlEncoder.Default: "!$()*,-.;@_~" and ASCII
// letters and digits pass through; everything else is %XX (upper-case) per UTF-8 byte.
func urlEncodeQuery(s string) string {
	s = ValidUTF8(s)
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("!$()*,-.;@_~", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte("0123456789ABCDEF"[c>>4])
		b.WriteByte("0123456789ABCDEF"[c&0xF])
	}
	return b.String()
}
