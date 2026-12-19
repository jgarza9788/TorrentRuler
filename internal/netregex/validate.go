package netregex

import (
	"fmt"
	"sort"
	"strconv"
	"unicode"
	"unicode/utf16"
)

// This file is a port of .NET 9's System.Text.RegularExpressions.RegexParser, reduced to what
// decides whether a pattern is valid and, if not, which RegexParseException it raises (error
// text and offset). It builds no tree: matching is done by regexp2. Positions are UTF-16 code
// unit offsets, as in .NET.

const (
	optIgnoreCase              = 1
	optMultiline               = 2
	optExplicitCapture         = 4
	optSingleline              = 16
	optIgnorePatternWhitespace = 32
	optRightToLeft             = 64
)

const (
	kindCapture                  = 28
	kindGroup                    = 29
	kindPositiveLookaround       = 30
	kindNegativeLookaround       = 31
	kindAtomic                   = 32
	kindBackreferenceConditional = 33
	kindExpressionConditional    = 34
)

// category is RegexParser.Category: 1 space, 2 '#', 3 special, 4 quantifier.
var category = func() [128]byte {
	var c [128]byte
	for _, i := range []int{9, 10, 12, 13, 32} {
		c[i] = 1
	}
	c['#'] = 2
	for _, ch := range "$().[\\^|" {
		c[ch] = 3
	}
	for _, ch := range "*+?{" {
		c[ch] = 4
	}
	return c
}()

var definedCategories = map[string]bool{
	"Cc": true, "Cf": true, "Cn": true, "Co": true, "Cs": true, "C": true,
	"Ll": true, "Lm": true, "Lo": true, "Lt": true, "Lu": true, "L": true,
	"Mc": true, "Me": true, "Mn": true, "M": true,
	"Nd": true, "Nl": true, "No": true, "N": true,
	"Pc": true, "Pd": true, "Pe": true, "Po": true, "Ps": true, "Pf": true, "Pi": true, "P": true,
	"Sc": true, "Sk": true, "Sm": true, "So": true, "S": true,
	"Zl": true, "Zp": true, "Zs": true, "Z": true,
}

var propNames = map[string]bool{}

func init() {
	for _, n := range []string{"IsAlphabeticPresentationForms", "IsArabic", "IsArabicPresentationForms-A", "IsArabicPresentationForms-B", "IsArmenian", "IsArrows", "IsBasicLatin", "IsBengali", "IsBlockElements", "IsBopomofo", "IsBopomofoExtended", "IsBoxDrawing", "IsBraillePatterns", "IsBuhid", "IsCJKCompatibility", "IsCJKCompatibilityForms", "IsCJKCompatibilityIdeographs", "IsCJKRadicalsSupplement", "IsCJKSymbolsandPunctuation", "IsCJKUnifiedIdeographs", "IsCJKUnifiedIdeographsExtensionA", "IsCherokee", "IsCombiningDiacriticalMarks", "IsCombiningDiacriticalMarksforSymbols", "IsCombiningHalfMarks", "IsCombiningMarksforSymbols", "IsControlPictures", "IsCurrencySymbols", "IsCyrillic", "IsCyrillicSupplement", "IsDevanagari", "IsDingbats", "IsEnclosedAlphanumerics", "IsEnclosedCJKLettersandMonths", "IsEthiopic", "IsGeneralPunctuation", "IsGeometricShapes", "IsGeorgian", "IsGreek", "IsGreekExtended", "IsGreekandCoptic", "IsGujarati", "IsGurmukhi", "IsHalfwidthandFullwidthForms", "IsHangulCompatibilityJamo", "IsHangulJamo", "IsHangulSyllables", "IsHanunoo", "IsHebrew", "IsHighPrivateUseSurrogates", "IsHighSurrogates", "IsHiragana", "IsIPAExtensions", "IsIdeographicDescriptionCharacters", "IsKanbun", "IsKangxiRadicals", "IsKannada", "IsKatakana", "IsKatakanaPhoneticExtensions", "IsKhmer", "IsKhmerSymbols", "IsLao", "IsLatin-1Supplement", "IsLatinExtended-A", "IsLatinExtended-B", "IsLatinExtendedAdditional", "IsLetterlikeSymbols", "IsLimbu", "IsLowSurrogates", "IsMalayalam", "IsMathematicalOperators", "IsMiscellaneousMathematicalSymbols-A", "IsMiscellaneousMathematicalSymbols-B", "IsMiscellaneousSymbols", "IsMiscellaneousSymbolsandArrows", "IsMiscellaneousTechnical", "IsMongolian", "IsMyanmar", "IsNumberForms", "IsOgham", "IsOpticalCharacterRecognition", "IsOriya", "IsPhoneticExtensions", "IsPrivateUse", "IsPrivateUseArea", "IsRunic", "IsSinhala", "IsSmallFormVariants", "IsSpacingModifierLetters", "IsSpecials", "IsSuperscriptsandSubscripts", "IsSupplementalArrows-A", "IsSupplementalArrows-B", "IsSupplementalMathematicalOperators", "IsSyriac", "IsTagalog", "IsTagbanwa", "IsTaiLe", "IsTamil", "IsTelugu", "IsThaana", "IsThai", "IsTibetan", "IsUnifiedCanadianAboriginalSyllabics", "IsVariationSelectors", "IsYiRadicals", "IsYiSyllables", "IsYijingHexagramSymbols", "_xmlC", "_xmlD", "_xmlI", "_xmlW"} {
		propNames[n] = true
	}
}

var wordCharASCII = [16]byte{0, 0, 0, 0, 0, 0, 255, 3, 254, 255, 255, 135, 254, 255, 255, 7}

// isWordCategory reports membership in .NET's word categories (L*, Mn, Nd, Pc).
func isWordCategory(ch uint16) bool {
	if ch >= 0xD800 && ch <= 0xDFFF {
		return false
	}
	r := rune(ch)
	return unicode.In(r, unicode.Lu, unicode.Ll, unicode.Lt, unicode.Lm, unicode.Lo, unicode.Mn, unicode.Nd, unicode.Pc)
}

func isBoundaryWordChar(ch uint16) bool {
	if int(ch>>3) < len(wordCharASCII) {
		return wordCharASCII[ch>>3]&(1<<(ch&7)) != 0
	}
	return isWordCategory(ch) || ch == 0x200D || ch == 0x200C
}

func isSpecial(ch uint16) bool        { return ch <= '|' && category[ch] >= 3 }
func isSpecialOrSpace(ch uint16) bool { return ch <= '|' && category[ch] >= 1 }
func isQuantifierChar(ch uint16) bool { return ch <= '{' && category[ch] == 4 }
func isSpaceChar(ch uint16) bool      { return ch <= ' ' && category[ch] == 1 }

type grp struct {
	kind     int
	children int
}

type parser struct {
	raw     string
	p       []uint16
	pos     int
	options int

	caps        map[int]int
	capcount    int
	captop      int
	capnames    map[string]int
	capnamelist []string
	capnumlist  []int
	autocap     int

	optionsStack    []int
	ignoreNextParen bool

	group   *grp
	stack   []*grp
	hasUnit bool
}

type parseErr struct{ msg string }

func (p *parser) fail(msg string) {
	panic(parseErr{fmt.Sprintf("Invalid pattern '%s' at offset %d. %s", p.raw, p.pos, msg)})
}

func charStr(c uint16) string { return string(utf16.Decode([]uint16{c})) }

// Validate parses pattern like new Regex(pattern, options) and returns the RegexParseException
// message, or "" when the pattern is valid. ignoreCase reflects RegexOptions.IgnoreCase.
func Validate(pattern string, ignoreCase bool) (msg string) {
	opts := 0
	if ignoreCase {
		opts = optIgnoreCase
	}
	p := &parser{raw: pattern, p: utf16.Encode([]rune(pattern)), options: opts, caps: map[int]int{}}
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(parseErr); ok {
				msg = e.msg
				return
			}
			panic(r)
		}
	}()
	p.countCaptures()
	p.reset(opts)
	p.scanRegex()
	return ""
}

func (p *parser) reset(opts int) {
	p.pos = 0
	p.autocap = 1
	p.ignoreNextParen = false
	p.optionsStack = p.optionsStack[:0]
	p.options = opts
	p.stack = nil
}

func (p *parser) n() int { return len(p.p) }

func (p *parser) popOptions() int {
	v := p.optionsStack[len(p.optionsStack)-1]
	p.optionsStack = p.optionsStack[:len(p.optionsStack)-1]
	return v
}

func (p *parser) scanRegex() {
	flag := false
	p.startGroup(kindCapture)
	for p.pos < p.n() {
		flag2 := flag
		flag = false
		p.scanBlank()
		start := p.pos
		var c uint16
		if p.options&optIgnorePatternWhitespace != 0 {
			for p.pos < p.n() {
				c = p.p[p.pos]
				if !(!isSpecialOrSpace(c) || (c == '{' && !p.isTrueQuantifier())) {
					break
				}
				p.pos++
			}
		} else {
			for p.pos < p.n() {
				c = p.p[p.pos]
				if !(!isSpecial(c) || (c == '{' && !p.isTrueQuantifier())) {
					break
				}
				p.pos++
			}
		}
		end := p.pos
		p.scanBlank()
		if p.pos == p.n() {
			c = '!'
		} else if c = p.p[p.pos]; isSpecial(c) {
			flag = isQuantifierChar(c)
			p.pos++
		} else {
			c = ' '
		}
		if start < end {
			flag2 = false
			if flag {
				p.hasUnit = true
			}
		}
		switch c {
		case '[':
			p.scanCharClass(false)
			p.hasUnit = true
		case '(':
			p.optionsStack = append(p.optionsStack, p.options)
			if kind, ok := p.scanGroupOpen(); ok {
				p.pushGroup()
				p.startGroup(kind)
			} else {
				p.optionsStack = p.optionsStack[:len(p.optionsStack)-1]
			}
			continue
		case '|':
			p.addAlternate()
			continue
		case ')':
			if len(p.stack) == 0 {
				p.fail("Too many )'s.")
			}
			p.addGroup()
			p.popGroup()
			p.options = p.popOptions()
			if !p.hasUnit {
				continue
			}
		case '\\':
			if p.pos == p.n() {
				p.fail("Illegal \\ at end of pattern.")
			}
			p.scanBackslash(false)
			p.hasUnit = true
		case '^', '$', '.':
			p.hasUnit = true
		case '*', '+', '?', '{':
			if !p.hasUnit {
				if flag2 {
					p.fail("Nested quantifier '" + charStr(c) + "'.")
				}
				p.fail("Quantifier '" + charStr(c) + "' following nothing.")
			}
			p.pos--
		case ' ':
			continue
		case '!':
			goto done
		}
		// default:
		p.scanBlank()
		if p.pos == p.n() {
			p.hasUnit = false
			continue
		}
		if flag = p.isTrueQuantifier(); !flag {
			p.hasUnit = false
			continue
		}
		c = p.p[p.pos]
		p.pos++
		for p.hasUnit {
			min, max := 0, 0
			if c <= '+' {
				switch c {
				case '*':
					max = 1<<31 - 1
				case '+':
					min = 1
					max = 1<<31 - 1
				}
			} else if c != '?' {
				if c == '{' {
					qstart := p.pos
					min = p.scanDecimal()
					max = min
					if qstart < p.pos && p.pos < p.n() && p.p[p.pos] == ',' {
						p.pos++
						if p.pos == p.n() || p.p[p.pos] == '}' {
							max = 1<<31 - 1
						} else {
							max = p.scanDecimal()
						}
					}
					closed := false
					if !(qstart == p.pos || p.pos == p.n()) {
						ch := p.p[p.pos]
						p.pos++
						closed = ch == '}'
					}
					if !closed {
						p.hasUnit = false
						p.pos = qstart - 1
						break
					}
				}
			} else {
				max = 1
			}
			p.scanBlank()
			if p.pos < p.n() && p.p[p.pos] == '?' {
				p.pos++
			}
			if min > max {
				p.fail("Illegal {x,y} with x > y.")
			}
			p.hasUnit = false
		}
	}
done:
	if len(p.stack) != 0 {
		p.fail("Not enough )'s.")
	}
	p.addGroup()
}

func (p *parser) scanCharClass(scanOnly bool) {
	var c uint16
	flag := false
	first := true
	closed := false
	if p.pos < p.n() && p.p[p.pos] == '^' {
		p.pos++
	}
	for ; p.pos < p.n(); first = false {
		escaped := false
		c2 := p.p[p.pos]
		p.pos++
		if c2 == ']' {
			if !first {
				closed = true
				break
			}
		} else if c2 == '\\' && p.pos < p.n() {
			c2 = p.p[p.pos]
			p.pos++
			switch c2 {
			case 'D', 'd', 'S', 's', 'W', 'w':
				if !scanOnly && flag {
					p.fail("Cannot include class \\" + charStr(c2) + " in character range.")
				}
				continue
			case 'P', 'p':
				if !scanOnly {
					if flag {
						p.fail("Cannot include class \\" + charStr(c2) + " in character range.")
					}
					name := p.parseProperty()
					p.checkCategory(name)
				} else {
					p.parseProperty()
				}
				continue
			case '-':
				if scanOnly {
					continue
				}
				if flag {
					if c > c2 {
						p.fail("[x-y] range in reverse order.")
					}
					flag = false
					c = 0
				}
				continue
			}
			p.pos--
			c2 = p.scanCharEscape()
			escaped = true
		}
		if flag {
			flag = false
			if scanOnly {
				continue
			}
			if c2 == '[' && !escaped && !first {
				p.scanCharClass(scanOnly)
				if p.pos < p.n() && p.p[p.pos] != ']' {
					p.fail("A subtraction must be the last element in a character class.")
				}
			} else if c > c2 {
				p.fail("[x-y] range in reverse order.")
			}
		} else if p.pos+1 < p.n() && p.p[p.pos] == '-' && p.p[p.pos+1] != ']' {
			c = c2
			flag = true
			p.pos++
		} else if p.pos < p.n() && c2 == '-' && !escaped && p.p[p.pos] == '[' && !first {
			p.pos++
			p.scanCharClass(scanOnly)
			if !scanOnly && p.pos < p.n() && p.p[p.pos] != ']' {
				p.fail("A subtraction must be the last element in a character class.")
			}
		}
	}
	if !closed {
		p.fail("Unterminated [] set.")
	}
}

func (p *parser) checkCategory(name string) {
	if definedCategories[name] {
		return
	}
	if propNames[name] {
		return
	}
	p.fail("Unknown property '" + name + "'.")
}

func (p *parser) capname(key string) (int, bool) {
	if p.capnames == nil {
		return 0, false
	}
	v, ok := p.capnames[key]
	return v, ok
}

func isDigit(c uint16) bool { return c >= '0' && c <= '9' }

// scanGroupOpen returns the new group's kind, or ok=false for an inline-options group "(?i)".
func (p *parser) scanGroupOpen() (int, bool) {
	if p.pos == p.n() || p.p[p.pos] != '?' || (p.pos+1 < p.n() && p.p[p.pos+1] == ')') {
		if p.options&optExplicitCapture != 0 || p.ignoreNextParen {
			p.ignoreNextParen = false
			return kindGroup, true
		}
		p.autocap++
		return kindCapture, true
	}
	p.pos++
	if p.pos != p.n() {
		var term uint16 = '>'
		ch := p.p[p.pos]
		p.pos++
		switch ch {
		case ':':
			return kindGroup, true
		case '=':
			p.options &^= optRightToLeft
			return kindPositiveLookaround, true
		case '!':
			p.options &^= optRightToLeft
			return kindNegativeLookaround, true
		case '>':
			return kindAtomic, true
		case '\'', '<':
			if ch == '\'' {
				term = '\''
			}
			if p.pos == p.n() {
				break
			}
			c2 := p.p[p.pos]
			p.pos++
			if c2 == '!' {
				if term == '\'' {
					break
				}
				p.options |= optRightToLeft
				return kindNegativeLookaround, true
			}
			if c2 == '=' {
				if term == '\'' {
					break
				}
				p.options |= optRightToLeft
				return kindPositiveLookaround, true
			}
			p.pos--
			num, num2 := -1, -1
			balancing := false
			if isDigit(c2) {
				num = p.scanDecimal()
				if !p.isCaptureSlot(num) {
					num = -1
				}
				if p.pos < p.n() && p.p[p.pos] != term && p.p[p.pos] != '-' {
					p.fail("Invalid group name: Group names must begin with a word character.")
				}
				if num == 0 {
					p.fail("Capture number cannot be zero.")
				}
			} else if isBoundaryWordChar(c2) {
				key := p.scanCapname()
				if v, ok := p.capname(key); ok {
					num = v
				}
				if p.pos < p.n() && p.p[p.pos] != term && p.p[p.pos] != '-' {
					p.fail("Invalid group name: Group names must begin with a word character.")
				}
			} else {
				if c2 != '-' {
					p.fail("Invalid group name: Group names must begin with a word character.")
				}
				balancing = true
			}
			if (num != -1 || balancing) && p.pos+1 < p.n() && p.p[p.pos] == '-' {
				p.pos++
				c2 = p.p[p.pos]
				if isDigit(c2) {
					num2 = p.scanDecimal()
					if !p.isCaptureSlot(num2) {
						p.fail("Reference to undefined group number " + strconv.Itoa(num2) + ".")
					}
					if p.pos < p.n() && p.p[p.pos] != term {
						p.fail("Invalid group name: Group names must begin with a word character.")
					}
				} else {
					if !isBoundaryWordChar(c2) {
						p.fail("Invalid group name: Group names must begin with a word character.")
					}
					text := p.scanCapname()
					v, ok := p.capname(text)
					if !ok {
						p.fail("Reference to undefined group name '" + text + "'.")
					}
					num2 = v
					if p.pos < p.n() && p.p[p.pos] != term {
						p.fail("Invalid group name: Group names must begin with a word character.")
					}
				}
			}
			if num != -1 || num2 != -1 {
				if p.pos < p.n() {
					c := p.p[p.pos]
					p.pos++
					if c == term {
						return kindCapture, true
					}
				}
			}
		case '(':
			start := p.pos
			if p.pos < p.n() {
				c2 := p.p[p.pos]
				if isDigit(c2) {
					num := p.scanDecimal()
					if p.pos < p.n() {
						c := p.p[p.pos]
						p.pos++
						if c == ')' {
							if p.isCaptureSlot(num) {
								return kindBackreferenceConditional, true
							}
							p.fail("Conditional alternation refers to an undefined group number " + strconv.Itoa(num) + ".")
						}
					}
					p.fail("Conditional alternation is missing a closing parenthesis after the group number " + strconv.Itoa(num) + ".")
				}
				if isBoundaryWordChar(c2) {
					key := p.scanCapname()
					if _, ok := p.capname(key); ok && p.pos < p.n() {
						c := p.p[p.pos]
						p.pos++
						if c == ')' {
							return kindBackreferenceConditional, true
						}
					}
				}
			}
			p.pos = start - 1
			p.ignoreNextParen = true
			if p.pos+2 < p.n() && p.p[p.pos+1] == '?' {
				if p.p[p.pos+2] == '#' {
					p.fail("Alternation conditions cannot be comments.")
				}
				if p.p[p.pos+2] == '\'' || (p.pos+3 < p.n() && p.p[p.pos+2] == '<' && p.p[p.pos+3] != '!' && p.p[p.pos+3] != '=') {
					p.fail("Alternation conditions do not capture and cannot be named.")
				}
			}
			return kindExpressionConditional, true
		default:
			p.pos--
			if p.group.kind != kindExpressionConditional {
				p.scanOptions()
			}
			if p.pos == p.n() {
				break
			}
			c2 := p.p[p.pos]
			p.pos++
			if c2 == ')' {
				return 0, false
			}
			if c2 != ':' {
				break
			}
			return kindGroup, true
		}
	}
	p.fail("Unrecognized grouping construct.")
	return 0, false
}

func indexOf16(s []uint16, c uint16, from int) int {
	for i := from; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

func (p *parser) scanBlank() {
	for {
		if p.options&optIgnorePatternWhitespace != 0 {
			for p.pos < p.n() && isSpaceChar(p.p[p.pos]) {
				p.pos++
			}
		}
		if p.options&optIgnorePatternWhitespace != 0 && p.pos < p.n() && p.p[p.pos] == '#' {
			p.pos = indexOf16(p.p, '\n', p.pos)
			if p.pos < 0 {
				p.pos = p.n()
			}
			continue
		}
		if p.pos+2 < p.n() && p.p[p.pos+2] == '#' && p.p[p.pos+1] == '?' && p.p[p.pos] == '(' {
			p.pos = indexOf16(p.p, ')', p.pos)
			if p.pos < 0 {
				p.pos = p.n()
				p.fail("Unterminated (?#...) comment.")
			}
			p.pos++
			continue
		}
		return
	}
}

func (p *parser) scanBackslash(scanOnly bool) {
	c := p.p[p.pos]
	switch c {
	case 'A', 'B', 'G', 'Z', 'b', 'z', 'w', 'W', 's', 'S', 'd', 'D':
		p.pos++
		return
	case 'P', 'p':
		p.pos++
		if scanOnly {
			return
		}
		p.checkCategory(p.parseProperty())
		return
	}
	p.scanBasicBackslash(scanOnly)
}

func (p *parser) scanBasicBackslash(scanOnly bool) {
	start := p.pos
	var term uint16
	angled := false
	c2 := p.p[p.pos]
	switch c2 {
	case 'k':
		if p.pos+1 < p.n() {
			p.pos++
			c2 = p.p[p.pos]
			p.pos++
			if c2 == '\'' || c2 == '<' {
				angled = true
				if c2 == '\'' {
					term = '\''
				} else {
					term = '>'
				}
			}
		}
		if !angled || p.pos == p.n() {
			p.fail("Malformed \\k<...> named back reference.")
		}
		c2 = p.p[p.pos]
	case '\'', '<':
		if p.pos+1 < p.n() {
			angled = true
			if c2 == '\'' {
				term = '\''
			} else {
				term = '>'
			}
			p.pos++
			c2 = p.p[p.pos]
		}
	}
	if angled && isDigit(c2) {
		num := p.scanDecimal()
		if p.pos < p.n() {
			c := p.p[p.pos]
			p.pos++
			if c == term {
				if !scanOnly && !p.isCaptureSlot(num) {
					p.fail("Reference to undefined group number " + strconv.Itoa(num) + ".")
				}
				return
			}
		}
	} else if !angled && c2 >= '1' && c2 <= '9' {
		num := p.scanDecimal()
		if scanOnly {
			return
		}
		if p.isCaptureSlot(num) {
			return
		}
		if num <= 9 {
			p.fail("Reference to undefined group number " + strconv.Itoa(num) + ".")
		}
	} else if angled && isBoundaryWordChar(c2) {
		text := p.scanCapname()
		if p.pos < p.n() {
			c := p.p[p.pos]
			p.pos++
			if c == term {
				if !scanOnly {
					if _, ok := p.capname(text); !ok {
						p.fail("Reference to undefined group name '" + text + "'.")
					}
				}
				return
			}
		}
	}
	p.pos = start
	p.scanCharEscape()
}

func (p *parser) scanCapname() string {
	start := p.pos
	for p.pos < p.n() {
		c := p.p[p.pos]
		p.pos++
		if !isBoundaryWordChar(c) {
			p.pos--
			break
		}
	}
	return string(utf16.Decode(p.p[start:p.pos]))
}

func (p *parser) scanOctal() uint16 {
	n := min(3, p.n()-p.pos)
	v := 0
	for n > 0 {
		d := int(p.p[p.pos]) - '0'
		if d < 0 || d > 7 {
			break
		}
		p.pos++
		v = v*8 + d
		n--
	}
	return uint16(v & 0xFF)
}

func (p *parser) scanDecimal() int {
	num := 0
	for p.pos < p.n() {
		d := int(uint16(p.p[p.pos] - '0'))
		if d > 9 {
			break
		}
		p.pos++
		if num > 214748364 || (num == 214748364 && d > 7) {
			p.fail("Quantifier and capture group numbers must be less than or equal to Int32.MaxValue.")
		}
		num = num*10 + d
	}
	return num
}

func hexVal(c uint16) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return 255
}

func (p *parser) scanHex(c int) uint16 {
	num := 0
	if p.pos+c <= p.n() {
		for c > 0 {
			d := hexVal(p.p[p.pos])
			p.pos++
			if d == 255 {
				break
			}
			num = num*16 + d
			c--
		}
	}
	if c > 0 {
		p.fail("Insufficient or invalid hexadecimal digits.")
	}
	return uint16(num)
}

func (p *parser) scanControl() uint16 {
	if p.pos == p.n() {
		p.fail("Missing control character.")
	}
	c := p.p[p.pos]
	p.pos++
	if c-'a' <= 25 {
		c -= 32
	}
	c -= 64
	if c < ' ' {
		return c
	}
	p.fail("Unrecognized control character.")
	return 0
}

func (p *parser) scanOptions() {
	off := false
	for p.pos < p.n() {
		c := p.p[p.pos]
		switch c {
		case '-':
			off = true
		case '+':
			off = false
		default:
			var o int
			switch c | 0x20 {
			case 'i':
				o = optIgnoreCase
			case 'm':
				o = optMultiline
			case 'n':
				o = optExplicitCapture
			case 's':
				o = optSingleline
			case 'x':
				o = optIgnorePatternWhitespace
			}
			if o == 0 {
				return
			}
			if off {
				p.options &^= o
			} else {
				p.options |= o
			}
		}
		p.pos++
	}
}

func (p *parser) scanCharEscape() uint16 {
	c := p.p[p.pos]
	p.pos++
	if c >= '0' && c <= '7' {
		p.pos--
		return p.scanOctal()
	}
	switch c {
	case 'x':
		return p.scanHex(2)
	case 'u':
		return p.scanHex(4)
	case 'a':
		return 7
	case 'b':
		return 8
	case 'e':
		return 27
	case 'f':
		return 12
	case 'n':
		return 10
	case 'r':
		return 13
	case 't':
		return 9
	case 'v':
		return 11
	case 'c':
		return p.scanControl()
	}
	if isBoundaryWordChar(c) {
		p.fail("Unrecognized escape sequence \\" + charStr(c) + ".")
	}
	return c
}

func (p *parser) parseProperty() string {
	if p.pos+2 >= p.n() {
		p.fail("Incomplete \\p{X} character escape.")
	}
	c := p.p[p.pos]
	p.pos++
	if c != '{' {
		p.fail("Malformed \\p{X} character escape.")
	}
	start := p.pos
	for p.pos < p.n() {
		c = p.p[p.pos]
		p.pos++
		if !isBoundaryWordChar(c) && c != '-' {
			p.pos--
			break
		}
	}
	name := string(utf16.Decode(p.p[start:p.pos]))
	ok := false
	if p.pos < p.n() {
		c = p.p[p.pos]
		p.pos++
		ok = c == '}'
	}
	if !ok {
		p.fail("Incomplete \\p{X} character escape.")
	}
	return name
}

func (p *parser) countCaptures() {
	p.noteCaptureSlot(0, 0)
	p.autocap = 1
	for p.pos < p.n() {
		start := p.pos
		c := p.p[p.pos]
		p.pos++
		switch c {
		case '\\':
			if p.pos < p.n() {
				p.scanBackslash(true)
			}
		case '#':
			if p.options&optIgnorePatternWhitespace != 0 {
				p.pos--
				p.scanBlank()
			}
		case '[':
			p.scanCharClass(true)
		case ')':
			if len(p.optionsStack) != 0 {
				p.options = p.popOptions()
			}
		case '(':
			if p.pos+1 < p.n() && p.p[p.pos+1] == '#' && p.p[p.pos] == '?' {
				p.pos--
				p.scanBlank()
			} else {
				p.optionsStack = append(p.optionsStack, p.options)
				if p.pos < p.n() && p.p[p.pos] == '?' {
					p.pos++
					if p.pos+1 < p.n() && (p.p[p.pos] == '<' || p.p[p.pos] == '\'') {
						p.pos++
						c := p.p[p.pos]
						if c != '0' && isBoundaryWordChar(c) {
							if c >= '1' && c <= '9' {
								p.noteCaptureSlot(p.scanDecimal(), start)
							} else {
								p.noteCaptureName(p.scanCapname(), start)
							}
						}
					} else {
						p.scanOptions()
						if p.pos < p.n() {
							if p.p[p.pos] == ')' {
								p.pos++
								p.optionsStack = p.optionsStack[:len(p.optionsStack)-1]
							} else if p.p[p.pos] == '(' {
								p.ignoreNextParen = true
								break
							}
						}
					}
				} else if p.options&optExplicitCapture == 0 && !p.ignoreNextParen {
					p.noteCaptureSlot(p.autocap, start)
					p.autocap++
				}
			}
			p.ignoreNextParen = false
		}
	}
	p.assignNameSlots()
}

func (p *parser) noteCaptureSlot(i, pos int) {
	if _, ok := p.caps[i]; !ok {
		p.caps[i] = pos
		p.capcount++
		if p.captop <= i {
			if i == 1<<31-1 {
				p.captop = i
			} else {
				p.captop = i + 1
			}
		}
	}
}

func (p *parser) noteCaptureName(name string, pos int) {
	if p.capnames == nil {
		p.capnames = map[string]int{}
	}
	if _, ok := p.capnames[name]; !ok {
		p.capnames[name] = pos
		p.capnamelist = append(p.capnamelist, name)
	}
}

func (p *parser) assignNameSlots() {
	if p.capnames != nil {
		for _, key := range p.capnamelist {
			for p.isCaptureSlot(p.autocap) {
				p.autocap++
			}
			pos := p.capnames[key]
			p.capnames[key] = p.autocap
			p.noteCaptureSlot(p.autocap, pos)
			p.autocap++
		}
	}
	if p.capcount < p.captop {
		p.capnumlist = make([]int, 0, p.capcount)
		for k := range p.caps {
			p.capnumlist = append(p.capnumlist, k)
		}
		sort.Ints(p.capnumlist)
	}
	if p.capnames == nil && p.capnumlist == nil {
		return
	}
	var list []string
	next := -1
	if p.capnames == nil {
		p.capnames = map[string]int{}
	} else {
		list = p.capnamelist
		next = p.capnames[list[0]]
	}
	p.capnamelist = nil
	idx := 0
	for j := 0; j < p.capcount; j++ {
		num := j
		if p.capnumlist != nil {
			num = p.capnumlist[j]
		}
		if next == num {
			p.capnamelist = append(p.capnamelist, list[idx])
			idx++
			if idx == len(list) {
				next = -1
			} else {
				next = p.capnames[list[idx]]
			}
		} else {
			text := strconv.Itoa(num)
			p.capnamelist = append(p.capnamelist, text)
			p.capnames[text] = num
		}
	}
}

func (p *parser) isCaptureSlot(i int) bool {
	_, ok := p.caps[i]
	return ok
}

func (p *parser) isTrueQuantifier() bool {
	pos := p.pos
	c := p.p[pos]
	if c != '{' {
		return c <= '{' && category[c] >= 4
	}
	num := pos
	rem := p.n() - p.pos
	for {
		rem--
		if rem <= 0 {
			break
		}
		num++
		c = p.p[num]
		if !isDigit(c) {
			break
		}
	}
	if rem == 0 || num-pos == 1 {
		return false
	}
	switch c {
	case '}':
		return true
	case ',':
	default:
		return false
	}
	for {
		rem--
		if rem <= 0 {
			break
		}
		num++
		c = p.p[num]
		if !isDigit(c) {
			break
		}
	}
	if rem > 0 {
		return c == '}'
	}
	return false
}

func (p *parser) pushGroup() { p.stack = append(p.stack, p.group) }

func (p *parser) popGroup() {
	p.group = p.stack[len(p.stack)-1]
	p.stack = p.stack[:len(p.stack)-1]
	if p.group.kind == kindExpressionConditional && p.group.children == 0 {
		if !p.hasUnit {
			p.fail("Illegal conditional (?(...)) expression.")
		}
		p.group.children++
		p.hasUnit = false
	}
}

func (p *parser) startGroup(kind int) { p.group = &grp{kind: kind} }

func (p *parser) addAlternate() {
	if p.group.kind == kindBackreferenceConditional || p.group.kind == kindExpressionConditional {
		p.group.children++
	}
}

func (p *parser) addGroup() {
	if p.group.kind == kindBackreferenceConditional || p.group.kind == kindExpressionConditional {
		p.group.children++
		if (p.group.kind == kindBackreferenceConditional && p.group.children > 2) || p.group.children > 3 {
			p.fail("Too many | in (?()|).")
		}
	}
	p.hasUnit = true
}
