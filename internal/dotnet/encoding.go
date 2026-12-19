package dotnet

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Encoding is one of the encodings Encoding.GetEncoding knows in a globalization-invariant
// .NET 9 process (no code-pages provider).
type Encoding int

const (
	EncUTF8 Encoding = iota
	EncASCII
	EncLatin1
	EncUTF16LE
	EncUTF16BE
	EncUTF32LE
	EncUTF32BE
)

var encodingNames = map[string]Encoding{
	"ansi_x3.4-1968": EncASCII, "ansi_x3.4-1986": EncASCII, "ascii": EncASCII, "cp367": EncASCII,
	"csascii": EncASCII, "ibm367": EncASCII, "iso-ir-6": EncASCII, "iso646-us": EncASCII,
	"iso_646.irv:1991": EncASCII, "us": EncASCII, "us-ascii": EncASCII,
	"cp819": EncLatin1, "csisolatin1": EncLatin1, "ibm819": EncLatin1, "iso-8859-1": EncLatin1,
	"iso-ir-100": EncLatin1, "iso8859-1": EncLatin1, "iso_8859-1": EncLatin1, "iso_8859-1:1987": EncLatin1,
	"l1": EncLatin1, "latin1": EncLatin1,
	"iso-10646-ucs-2": EncUTF16LE, "ucs-2": EncUTF16LE, "unicode": EncUTF16LE, "utf-16": EncUTF16LE, "utf-16le": EncUTF16LE,
	"unicodefffe": EncUTF16BE, "utf-16be": EncUTF16BE,
	"utf-32": EncUTF32LE, "utf-32le": EncUTF32LE, "utf-32be": EncUTF32BE,
	"unicode-1-1-utf-8": EncUTF8, "unicode-2-0-utf-8": EncUTF8, "utf-8": EncUTF8,
	"x-unicode-1-1-utf-8": EncUTF8, "x-unicode-2-0-utf-8": EncUTF8,
}

// GetEncoding is Encoding.GetEncoding(name): ok is false where .NET would throw.
func GetEncoding(name string) (Encoding, bool) {
	e, ok := encodingNames[strings.ToLower(name)]
	return e, ok
}

func (e Encoding) preamble() []byte {
	switch e {
	case EncUTF8:
		return []byte{0xEF, 0xBB, 0xBF}
	case EncUTF16LE:
		return []byte{0xFF, 0xFE}
	case EncUTF16BE:
		return []byte{0xFE, 0xFF}
	case EncUTF32LE:
		return []byte{0xFF, 0xFE, 0x00, 0x00}
	case EncUTF32BE:
		return []byte{0x00, 0x00, 0xFE, 0xFF}
	}
	return nil
}

// Decode converts bytes to a string with .NET's replacement behavior ('?' for ASCII, U+FFFD
// otherwise). Unpaired surrogates come out as U+FFFD, as they would once re-encoded as UTF-8.
func (e Encoding) Decode(b []byte) string {
	switch e {
	case EncUTF8:
		return DecodeUTF8(b, false)
	case EncASCII:
		var sb strings.Builder
		for _, c := range b {
			if c < 0x80 {
				sb.WriteByte(c)
			} else {
				sb.WriteByte('?')
			}
		}
		return sb.String()
	case EncLatin1:
		var sb strings.Builder
		for _, c := range b {
			sb.WriteRune(rune(c))
		}
		return sb.String()
	case EncUTF16LE, EncUTF16BE:
		n := len(b) / 2
		units := make([]uint16, n)
		for i := 0; i < n; i++ {
			if e == EncUTF16LE {
				units[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
			} else {
				units[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
			}
		}
		s := string(utf16.Decode(units))
		if len(b)%2 == 1 {
			s += "\uFFFD"
		}
		return s
	case EncUTF32LE, EncUTF32BE:
		var sb strings.Builder
		n := len(b) / 4
		for i := 0; i < n; i++ {
			var v uint32
			if e == EncUTF32LE {
				v = uint32(b[4*i]) | uint32(b[4*i+1])<<8 | uint32(b[4*i+2])<<16 | uint32(b[4*i+3])<<24
			} else {
				v = uint32(b[4*i])<<24 | uint32(b[4*i+1])<<16 | uint32(b[4*i+2])<<8 | uint32(b[4*i+3])
			}
			if v > 0x10FFFF || (v >= 0xD800 && v <= 0xDFFF) {
				sb.WriteRune(utf8.RuneError)
			} else {
				sb.WriteRune(rune(v))
			}
		}
		if len(b)%4 != 0 {
			sb.WriteRune(utf8.RuneError)
		}
		return sb.String()
	}
	return string(b)
}

// DetectBOM is HttpContent's BOM sniffing when no charset is given.
func DetectBOM(b []byte) (Encoding, int, bool) {
	switch {
	case len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF:
		return EncUTF8, 3, true
	case len(b) >= 4 && b[0] == 0xFF && b[1] == 0xFE && b[2] == 0 && b[3] == 0:
		return EncUTF32LE, 4, true
	case len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE:
		return EncUTF16LE, 2, true
	case len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF:
		return EncUTF16BE, 2, true
	case len(b) >= 4 && b[0] == 0 && b[1] == 0 && b[2] == 0xFE && b[3] == 0xFF:
		return EncUTF32BE, 4, true
	}
	return EncUTF8, 0, false
}

// StripPreamble drops e's preamble from the start of b, if present.
func (e Encoding) StripPreamble(b []byte) []byte {
	p := e.preamble()
	if len(p) > 0 && len(b) >= len(p) && string(b[:len(p)]) == string(p) {
		return b[len(p):]
	}
	return b
}

// Len16 is string.Length: the number of UTF-16 code units.
func Len16(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xFFFF {
			n++
		}
	}
	return n
}
