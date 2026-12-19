package dotnet

import "strings"

// Base64InvalidMsg is Convert/Base64Url's FormatException message for malformed input.
const Base64InvalidMsg = "The input is not a valid Base-64 string as it contains a non-base 64 character, more than two padding characters, or an illegal character among the padding characters."

func base64Err() error { return NewException("FormatException", Base64InvalidMsg) }

func isB64Space(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

func b64Val(c byte, url bool) int {
	switch {
	case c >= 'A' && c <= 'Z':
		return int(c - 'A')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 26
	case c >= '0' && c <= '9':
		return int(c-'0') + 52
	case url && c == '-', !url && c == '+':
		return 62
	case url && c == '_', !url && c == '/':
		return 63
	}
	return -1
}

// decodeB64 decodes after whitespace removal. url selects Base64Url.DecodeFromChars rules
// (URL alphabet, optional padding where '%' also pads, zero trailing bits); otherwise Convert.FromBase64String
// (standard alphabet, mandatory padding to a multiple of 4).
func decodeB64(s string, url bool) ([]byte, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if !isB64Space(s[i]) {
			b.WriteByte(s[i])
		}
	}
	t := b.String()
	pad := 0
	for pad < len(t) && (t[len(t)-1-pad] == '=' || (url && t[len(t)-1-pad] == '%')) {
		pad++
	}
	data := t[:len(t)-pad]
	n := len(data)
	if url {
		if n%4 == 1 || (pad > 0 && (n%4 == 0 || n%4+pad > 4)) {
			return nil, base64Err()
		}
	} else {
		if len(t)%4 != 0 || pad > 2 {
			return nil, base64Err()
		}
	}
	out := make([]byte, 0, n*3/4)
	var acc uint32
	bits := 0
	for i := 0; i < n; i++ {
		v := b64Val(data[i], url)
		if v < 0 {
			return nil, base64Err()
		}
		acc = acc<<6 | uint32(v)
		bits += 6
		if bits >= 8 {
			bits -= 8
			out = append(out, byte(acc>>uint(bits)))
			acc &= 1<<uint(bits) - 1
		}
	}
	if url && acc != 0 {
		return nil, base64Err()
	}
	return out, nil
}

// FromBase64String is Convert.FromBase64String.
func FromBase64String(s string) ([]byte, error) { return decodeB64(s, false) }

// Base64UrlDecode is Microsoft.Extensions.Internal.WebEncoders.Base64UrlDecode (ASP.NET Core 9):
// Base64Url decoding unless the first of "+/-_" in the input is '+' or '/', in which case the
// input is treated as standard base64.
func Base64UrlDecode(s string) ([]byte, error) {
	if s == "" {
		return []byte{}, nil
	}
	if i := strings.IndexAny(s, "+/-_"); i >= 0 && (s[i] == '+' || s[i] == '/') {
		return FromBase64String(s)
	}
	return decodeB64(s, true)
}
