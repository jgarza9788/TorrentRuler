package dotnet

import (
	"strings"
	"unicode"
)

// .NET 9 in invariant globalization mode cases characters with its own simple-mapping table.
// It matches Go's unicode tables except for these code points, which .NET leaves unchanged:
// U+0130, U+0131 and U+017F (never mapped, so ordinal ignore-case stays symmetric) and letters
// whose case pairs were added in Unicode versions newer than .NET 9's.
func noCasing(r rune) bool {
	switch {
	case r == 0x130, r == 0x131, r == 0x17F, r == 0x19B, r == 0x264, r == 0x1C89, r == 0x1C8A:
		return true
	case r >= 0xA7CB && r <= 0xA7CF, r >= 0xA7D2 && r <= 0xA7D5, r >= 0xA7DA && r <= 0xA7DC:
		return true
	case r >= 0x10D50 && r <= 0x10D65, r >= 0x10D70 && r <= 0x10D85:
		return true
	case r >= 0x16EA0 && r <= 0x16EB8, r >= 0x16EBB && r <= 0x16ED3:
		return true
	}
	return false
}

// UpperRune is char.ToUpperInvariant (string.ToUpperInvariant for a supplementary character).
func UpperRune(r rune) rune {
	if r < 0x80 {
		if r >= 'a' && r <= 'z' {
			return r - 32
		}
		return r
	}
	if noCasing(r) {
		return r
	}
	return unicode.ToUpper(r)
}

// LowerRune is char.ToLowerInvariant.
func LowerRune(r rune) rune {
	if r < 0x80 {
		if r >= 'A' && r <= 'Z' {
			return r + 32
		}
		return r
	}
	if noCasing(r) {
		return r
	}
	return unicode.ToLower(r)
}

// EqualsIgnoreCase is string.Equals(a, b, StringComparison.OrdinalIgnoreCase): characters
// compared after .NET's simple upper-casing.
func EqualsIgnoreCase(a, b string) bool {
	if a == b {
		return true
	}
	ra, rb := []rune(a), []rune(b)
	if len(ra) != len(rb) {
		return false
	}
	for i := range ra {
		if ra[i] != rb[i] && UpperRune(ra[i]) != UpperRune(rb[i]) {
			return false
		}
	}
	return true
}

// CompareOrdinalIgnoreCase is string.Compare(a, b, StringComparison.OrdinalIgnoreCase): the
// UTF-16 code units of the upper-cased strings compared in order.
func CompareOrdinalIgnoreCase(a, b string) int {
	ua, ub := upper16(a), upper16(b)
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			return int(ua[i]) - int(ub[i])
		}
	}
	return len(ua) - len(ub)
}

func upper16(s string) []uint16 {
	var out []uint16
	for _, r := range s {
		r = UpperRune(r)
		if r >= 0x10000 {
			r -= 0x10000
			out = append(out, uint16(0xD800+(r>>10)), uint16(0xDC00+(r&0x3FF)))
		} else {
			out = append(out, uint16(r))
		}
	}
	return out
}

// ToLowerInvariant is string.ToLowerInvariant.
func ToLowerInvariant(s string) string {
	var b strings.Builder
	for _, r := range s {
		b.WriteRune(LowerRune(r))
	}
	return b.String()
}
