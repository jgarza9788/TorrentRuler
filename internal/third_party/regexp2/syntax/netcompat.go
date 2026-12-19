package syntax

// .NET 9 compatibility additions (torrentruler): case equivalences, categories and named
// blocks as System.Text.RegularExpressions defines them, and UTF-16 code-unit patterns.

import (
	"sort"
	"unicode"
	"unicode/utf16"
)

// NetFold maps r to the representative of its .NET (invariant) case-equivalence class.
func NetFold(r rune) rune {
	if v, ok := netFoldTable[r]; ok {
		return v
	}
	return r
}

// netFoldSorted is netFoldTable as (char, representative) pairs ordered by char.
var netFoldSorted = func() [][2]rune {
	out := make([][2]rune, 0, len(netFoldTable))
	for k, v := range netFoldTable {
		out = append(out, [2]rune{k, v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}()

// UTF16Runes returns s as UTF-16 code units, one rune per unit.
func UTF16Runes(s string) []rune {
	u := utf16.Encode([]rune(s))
	out := make([]rune, len(u))
	for i, c := range u {
		out[i] = rune(c)
	}
	return out
}

const ilcCategory = "__InternalRegexIgnoreCase__"

func isAssigned(ch rune) bool {
	return unicode.In(ch, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Z,
		unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs)
}

// netCategoryIs reports whether ch is in the named general category, as .NET defines them.
func netCategoryIs(cat string, ch rune) bool {
	switch cat {
	case ilcCategory:
		return unicode.In(ch, unicode.Ll, unicode.Lu, unicode.Lt)
	case "Cn":
		return !isAssigned(ch)
	case "C":
		return unicode.In(ch, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs) || !isAssigned(ch)
	}
	t, ok := unicodeCategories[cat]
	return ok && unicode.Is(t, ch)
}

func isNetBlock(name string) bool {
	_, ok := netBlockTable[name]
	return ok
}

// netBlockRanges returns a named block's ranges (complemented when negate).
func netBlockRanges(name string, negate bool) ([]singleRange, bool) {
	set, ok := netBlockTable[name]
	if !ok {
		return nil, false
	}
	if negate {
		if set[0] != 0 {
			set = append([]rune{0}, set...)
		} else {
			set = set[1:]
		}
	}
	var out []singleRange
	for i := 0; i < len(set); i += 2 {
		last := rune(0xFFFF)
		if i+1 < len(set) {
			last = set[i+1] - 1
		}
		out = append(out, singleRange{first: set[i], last: last})
	}
	return out, true
}
