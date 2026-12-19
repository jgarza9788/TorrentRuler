package yamlx

import "unicode/utf16"

// IsWellFormedUriString mirrors Uri.IsWellFormedUriString(s, UriKind.RelativeOrAbsolute) for
// the strings a YAML global tag can hold: an absolute URI with a scheme that has no special
// meaning to System.Uri (such as "tag:yaml.org,2002:str"), or a relative reference. The rules
// were established by differential testing against .NET 9. URIs with schemes System.Uri parses
// specially (http, file, mailto, ...) are judged by the same generic rules.
func IsWellFormedUriString(s string) bool {
	u := utf16.Encode([]rune(s))
	// surrounding whitespace is trimmed for absolute URIs
	end := len(u)
	for end > 0 && isUriSpace(u[end-1]) {
		end--
	}
	begin := 0
	for begin < end && isUriSpace(u[begin]) {
		begin++
	}
	t := u[begin:end]
	if isAbsoluteCandidate(t) {
		if len(t) < len(u) && needsProcessing(t) {
			return false
		}
		i := 0
		for t[i] != ':' {
			i++
		}
		rest := t[i+1:]
		if len(rest) >= 2 && rest[0] == '/' && rest[1] == '/' {
			j := 2
			for j < len(rest) && rest[j] != '/' && rest[j] != '?' && rest[j] != '#' {
				if rest[j] == '%' {
					return false
				}
				j++
			}
		}
		return wellFormedAbsolute(t)
	}
	// relative reference: no trimming, no fragment, and a colon in the first segment is ambiguous
	for _, c := range u {
		if c == '/' || c == '?' {
			break
		}
		if c == ':' {
			return false
		}
	}
	return wellFormedChars(u, false)
}

func isUriSpace(c uint16) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// isAbsoluteCandidate reports a scheme of at least two characters: a letter followed by letters,
// digits, '+', '-' or '.', then ':'.
func isAbsoluteCandidate(u []uint16) bool {
	if len(u) == 0 || !isASCIIAlpha(u[0]) {
		return false
	}
	for i := 1; i < len(u); i++ {
		c := u[i]
		if c == ':' {
			return i >= 2
		}
		if !(isASCIIAlpha(c) || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.') {
			return false
		}
	}
	return false
}

// needsProcessing: the string holds %-escapes or non-ASCII characters outside the IRI ranges.
func needsProcessing(u []uint16) bool {
	for _, c := range u {
		if c == '%' || (c >= 0x80 && !isIRIChar(c)) {
			return true
		}
	}
	return false
}

// isIRIChar is RFC 3987 ucschar within the BMP.
func isIRIChar(c uint16) bool {
	return (c >= 0xA0 && c <= 0xD7FF) || (c >= 0xF900 && c <= 0xFDCF) || (c >= 0xFDF0 && c <= 0xFFEF)
}

// wellFormedAbsolute checks an absolute URI component by component (path, query, fragment): a
// component holding IRI characters (raw, or %-escaped UTF-8) may also hold '{', '|' and '}'.
func wellFormedAbsolute(u []uint16) bool {
	q, h := -1, -1
	for i, c := range u {
		if c == '?' && q < 0 && h < 0 {
			q = i
		}
		if c == '#' && h < 0 {
			h = i
		}
	}
	var parts [][]uint16
	cut := len(u)
	if h >= 0 {
		parts = append(parts, u[h:])
		cut = h
	}
	if q >= 0 {
		parts = append(parts, u[q:cut])
		cut = q
	}
	parts = append(parts, u[:cut])
	for _, p := range parts {
		iri := hasIRI(p)
		for _, c := range p {
			if iri && (c == '{' || c == '|' || c == '}') {
				continue
			}
			if !wellFormedChars([]uint16{c}, true) && c != '%' {
				return false
			}
		}
	}
	return wellFormedChars(stripBraces(u), true)
}

func stripBraces(u []uint16) []uint16 {
	out := make([]uint16, 0, len(u))
	for _, c := range u {
		if c != '{' && c != '|' && c != '}' {
			out = append(out, c)
		}
	}
	return out
}

// hasIRI reports an IRI character, raw or as %-escaped UTF-8.
func hasIRI(p []uint16) bool {
	var bytes []byte
	flush := func() bool {
		if len(bytes) == 0 {
			return false
		}
		r := []rune(string(bytes))
		bytes = bytes[:0]
		for _, c := range r {
			if c < 0x10000 && isIRIChar(uint16(c)) && c != 0xFFFD {
				return true
			}
		}
		return false
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c == '%' && i+2 < len(p) && isHexDigit16(p[i+1]) && isHexDigit16(p[i+2]) {
			bytes = append(bytes, byte(hexv(p[i+1])<<4|hexv(p[i+2])))
			i += 2
			continue
		}
		if flush() {
			return true
		}
		if isIRIChar(c) {
			return true
		}
	}
	return flush()
}

func hexv(c uint16) uint16 {
	switch {
	case c <= '9':
		return c - '0'
	case c <= 'F':
		return c - 'A' + 10
	}
	return c - 'a' + 10
}

func wellFormedChars(u []uint16, absolute bool) bool {
	hashes := 0
	for i := 0; i < len(u); i++ {
		c := u[i]
		switch {
		case c == '%':
			if i+2 >= len(u) || !isHexDigit16(u[i+1]) || !isHexDigit16(u[i+2]) {
				return false
			}
		case c == '#':
			if !absolute {
				return false
			}
			hashes++
			if hashes > 1 {
				return false
			}
		case c <= 0x20 || c == 0x7F:
			return false
		case c >= 0xD800 && c <= 0xDFFF:
			return false
		case c == '"' || c == '<' || c == '>' || c == '\\' || c == '^' || c == '`' || c == '{' || c == '|' || c == '}' || c == '[' || c == ']':
			return false
		}
	}
	return true
}

func isASCIIAlpha(c uint16) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isHexDigit16(c uint16) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
