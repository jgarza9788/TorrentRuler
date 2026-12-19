// Package jsonx reproduces the parts of System.Text.Json the original application relied on:
// the Utf8JsonReader's token rules and error messages, the serializer's default escaping, and
// .NET's double formatting. Behaviour (what is accepted, what is rejected, and with which
// message) matters because those messages are shown to users.
package jsonx

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// TokenType mirrors System.Text.Json.JsonTokenType.
type TokenType int

const (
	TokNone TokenType = iota
	TokStartObject
	TokEndObject
	TokStartArray
	TokEndArray
	TokPropertyName
	TokComment
	TokString
	TokNumber
	TokTrue
	TokFalse
	TokNull
)

func (t TokenType) String() string {
	switch t {
	case TokStartObject:
		return "StartObject"
	case TokEndObject:
		return "EndObject"
	case TokStartArray:
		return "StartArray"
	case TokEndArray:
		return "EndArray"
	case TokPropertyName:
		return "PropertyName"
	case TokComment:
		return "Comment"
	case TokString:
		return "String"
	case TokNumber:
		return "Number"
	case TokTrue:
		return "True"
	case TokFalse:
		return "False"
	case TokNull:
		return "Null"
	}
	return "None"
}

// ReaderError is a syntax error raised by the reader (JsonReaderException in .NET). The serializer
// re-wraps it as a JsonException with the path appended; see Error.
type ReaderError struct {
	Msg  string
	Line int
	Pos  int
}

func (e *ReaderError) Error() string { return e.Msg }

// MaxDepth is the serializer's default maximum depth.
const MaxDepth = 64

// Reader is a pull tokenizer with Utf8JsonReader's rules (no comments, no trailing commas,
// isFinalBlock = true).
type Reader struct {
	buf       []byte
	i         int // consumed bytes
	line      int
	lineStart int // index of the first byte of the current line

	tok        TokenType
	valStart   int // raw token span (for strings: excluding quotes)
	valEnd     int
	hasEscape  bool
	inObject   []bool // container stack; true = object
	started    bool
	afterValue bool // a value/end token was the last thing read inside a container
}

func NewReader(b []byte) *Reader { return &Reader{buf: b} }

func (r *Reader) TokenType() TokenType { return r.tok }
func (r *Reader) Depth() int           { return len(r.inObject) }

// Line and BytePositionInLine of the reader's current position (after the last token).
func (r *Reader) Line() int { return r.line }
func (r *Reader) Pos() int  { return r.i - r.lineStart }

func (r *Reader) errAt(idx int, msg string) *ReaderError {
	return &ReaderError{Msg: msg, Line: r.line, Pos: idx - r.lineStart}
}

func printable(b byte) string {
	if b >= 0x20 && b < 0x7F {
		return string(rune(b))
	}
	return fmt.Sprintf("0x%02X", b)
}

func (r *Reader) skipWS() {
	for r.i < len(r.buf) {
		c := r.buf[r.i]
		switch c {
		case ' ', '\t', '\r':
			r.i++
		case '\n':
			r.i++
			r.line++
			r.lineStart = r.i
		default:
			return
		}
	}
}

// Read advances to the next token. It returns false at the clean end of the payload.
func (r *Reader) Read() (bool, error) {
	if !r.started {
		r.skipWS()
		if r.i >= len(r.buf) {
			return false, r.errAt(r.i, "The input does not contain any JSON tokens. Expected the input to start with a valid JSON token, when isFinalBlock is true.")
		}
		r.started = true
		return true, r.readValueToken()
	}
	r.skipWS()
	depth := len(r.inObject)
	if depth == 0 {
		if r.i >= len(r.buf) {
			return false, nil
		}
		return false, r.errAt(r.i, fmt.Sprintf("'%s' is invalid after a single JSON value. Expected end of data.", printable(r.buf[r.i])))
	}
	if r.i >= len(r.buf) {
		return false, r.errAt(r.i, "Expected depth to be zero at the end of the JSON payload. There is an open JSON object or array that should be closed.")
	}
	c := r.buf[r.i]
	inObj := r.inObject[depth-1]
	if c == '/' {
		// With comments disallowed, .NET reports any '/' inside a container this way.
		return false, r.errAt(r.i, "'/' is invalid after a value. Expected either ',', '}', or ']'.")
	}
	switch r.tok {
	case TokPropertyName:
		return true, r.readValueToken()
	case TokStartObject:
		if c == '}' {
			r.endContainer()
			return true, nil
		}
		if c != '"' {
			return false, r.errAt(r.i, fmt.Sprintf("'%s' is an invalid start of a property name. Expected a '\"'.", printable(c)))
		}
		return true, r.readPropertyName()
	case TokStartArray:
		if c == ']' {
			r.endContainer()
			return true, nil
		}
		return true, r.readValueToken()
	}
	// After a value inside a container.
	switch c {
	case ',':
		commaAt, commaLine, commaLineStart := r.i, r.line, r.lineStart
		r.i++
		r.skipWS()
		if r.i >= len(r.buf) {
			// .NET reports this one position short when still on the comma's line.
			pos := r.i - r.lineStart
			if r.i == commaAt+1 {
				pos-- // nothing skipped after the comma: .NET hasn't counted it yet
			}
			_, _ = commaLine, commaLineStart
			return false, &ReaderError{Msg: "Expected start of a property name or value, but instead reached end of data.", Line: r.line, Pos: pos}
		}
		c = r.buf[r.i]
		if inObj {
			if c == '"' {
				return true, r.readPropertyName()
			}
			if c == '}' {
				return false, r.errAt(r.i, "The JSON object contains a trailing comma at the end which is not supported in this mode. Change the reader options.")
			}
			return false, r.errAt(r.i, fmt.Sprintf("'%s' is an invalid start of a property name. Expected a '\"'.", printable(c)))
		}
		if c == ']' {
			return false, r.errAt(r.i, "The JSON array contains a trailing comma at the end which is not supported in this mode. Change the reader options.")
		}
		return true, r.readValueToken()
	case '}':
		if inObj {
			r.endContainer()
			return true, nil
		}
		return false, r.errAt(r.i, "'}' is invalid without a matching open.")
	case ']':
		if !inObj {
			r.endContainer()
			return true, nil
		}
		return false, r.errAt(r.i, "']' is invalid without a matching open.")
	}
	return false, r.errAt(r.i, fmt.Sprintf("'%s' is invalid after a value. Expected either ',', '}', or ']'.", printable(c)))
}

func (r *Reader) endContainer() {
	if r.inObject[len(r.inObject)-1] {
		r.tok = TokEndObject
	} else {
		r.tok = TokEndArray
	}
	r.inObject = r.inObject[:len(r.inObject)-1]
	r.i++
}

func (r *Reader) readPropertyName() error {
	if err := r.readString(); err != nil {
		return err
	}
	r.tok = TokPropertyName
	r.skipWS()
	if r.i >= len(r.buf) {
		return r.errAt(r.i, "Expected a value, but instead reached end of data.")
	}
	if r.buf[r.i] != ':' {
		return r.errAt(r.i, fmt.Sprintf("'%s' is invalid after a property name. Expected a ':'.", printable(r.buf[r.i])))
	}
	r.i++
	return nil
}

func (r *Reader) readValueToken() error {
	c := r.buf[r.i]
	switch {
	case c == '{':
		if len(r.inObject) >= MaxDepth {
			return r.errAt(r.i, fmt.Sprintf("The maximum configured depth of %d has been exceeded. Cannot read next JSON object.", MaxDepth))
		}
		r.inObject = append(r.inObject, true)
		r.tok = TokStartObject
		r.i++
		return nil
	case c == '[':
		if len(r.inObject) >= MaxDepth {
			return r.errAt(r.i, fmt.Sprintf("The maximum configured depth of %d has been exceeded. Cannot read next JSON array.", MaxDepth))
		}
		r.inObject = append(r.inObject, false)
		r.tok = TokStartArray
		r.i++
		return nil
	case c == '"':
		if err := r.readString(); err != nil {
			return err
		}
		r.tok = TokString
		return nil
	case c == '-' || (c >= '0' && c <= '9'):
		return r.readNumber()
	case c == 't':
		return r.readLiteral("true", TokTrue, "'%s' is an invalid JSON literal. Expected the literal 'true'.")
	case c == 'f':
		return r.readLiteral("false", TokFalse, "'%s' is an invalid JSON literal. Expected the literal 'false'.")
	case c == 'n':
		return r.readLiteral("null", TokNull, "'%s' is an invalid JSON literal. Expected the literal 'null'.")
	}
	return r.errAt(r.i, fmt.Sprintf("'%s' is an invalid start of a value.", printable(c)))
}

func (r *Reader) readLiteral(lit string, tok TokenType, msg string) error {
	start := r.i
	n := 0
	for n < len(lit) && start+n < len(r.buf) && r.buf[start+n] == lit[n] {
		n++
	}
	if n == len(lit) {
		r.i = start + n
		r.valStart, r.valEnd = start, r.i
		r.tok = tok
		return nil
	}
	// .NET shows the rest of the buffer from the start of the literal.
	end := len(r.buf)
	return &ReaderError{Msg: fmt.Sprintf(msg, string(r.buf[start:end])), Line: r.line, Pos: start + n - r.lineStart}
}

func isDelimiter(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', ',', '}', ']', '/':
		return true
	}
	return false
}

func (r *Reader) readNumber() error {
	start := r.i
	i := r.i
	b := r.buf
	digitErr := func(at int, msg string) error { return r.errAt(at, msg) }
	afterSign := "'%s' is invalid within a number, immediately after a sign character ('+' or '-'). Expected a digit ('0'-'9')."
	endData := "Expected a digit ('0'-'9'), but instead reached end of data."
	delim := "'%s' is an invalid end of a number. Expected a delimiter."
	if b[i] == '-' {
		i++
		if i >= len(b) {
			return digitErr(i, endData)
		}
		if b[i] < '0' || b[i] > '9' {
			return digitErr(i, fmt.Sprintf(afterSign, printable(b[i])))
		}
	}
	inContainer := len(r.inObject) > 0
	done := func() error {
		if i >= len(b) && inContainer {
			return digitErr(i, fmt.Sprintf(delim, printable(b[i-1])))
		}
		r.valStart, r.valEnd = start, i
		r.i = i
		r.tok = TokNumber
		return nil
	}
	if b[i] == '0' {
		i++
		if i >= len(b) || isDelimiter(b[i]) {
			return done()
		}
		if c := b[i]; c != '.' && c != 'e' && c != 'E' {
			if c >= '0' && c <= '9' {
				return digitErr(i, fmt.Sprintf("Invalid leading zero before '%s'.", printable(c)))
			}
			return digitErr(i, fmt.Sprintf(delim, printable(c)))
		}
	} else {
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
		if i >= len(b) || isDelimiter(b[i]) {
			return done()
		}
		if c := b[i]; c != '.' && c != 'e' && c != 'E' {
			return digitErr(i, fmt.Sprintf(delim, printable(c)))
		}
	}
	if b[i] == '.' {
		i++
		if i >= len(b) {
			return digitErr(i, endData)
		}
		if b[i] < '0' || b[i] > '9' {
			return digitErr(i, fmt.Sprintf("'%s' is invalid within a number, immediately after a decimal point ('.'). Expected a digit ('0'-'9').", printable(b[i])))
		}
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
		if i >= len(b) || isDelimiter(b[i]) {
			return done()
		}
		if c := b[i]; c != 'e' && c != 'E' {
			return digitErr(i, fmt.Sprintf("'%s' is an invalid end of a number. Expected 'E' or 'e'.", printable(c)))
		}
	}
	// exponent
	i++
	if i >= len(b) {
		return digitErr(i, endData)
	}
	if b[i] == '+' || b[i] == '-' {
		i++
		if i >= len(b) {
			return digitErr(i, endData)
		}
	}
	if b[i] < '0' || b[i] > '9' {
		return digitErr(i, fmt.Sprintf(afterSign, printable(b[i])))
	}
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		i++
	}
	if i >= len(b) || isDelimiter(b[i]) {
		return done()
	}
	return digitErr(i, fmt.Sprintf(delim, printable(b[i])))
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func (r *Reader) readString() error {
	b := r.buf
	i := r.i + 1
	start := i
	esc := false
	for {
		if i >= len(b) {
			return r.errAt(i, "Expected end of string, but instead reached end of data.")
		}
		c := b[i]
		if c == '"' {
			break
		}
		if c < 0x20 {
			return r.errAt(i, fmt.Sprintf("'%s' is invalid within a JSON string. The string should be correctly escaped.", printable(c)))
		}
		if c == '\\' {
			esc = true
			i++
			if i >= len(b) {
				return r.errAt(i, "Expected end of string, but instead reached end of data.")
			}
			switch b[i] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				i++
			case 'u':
				i++
				for k := 0; k < 4; k++ {
					if i >= len(b) {
						return r.errAt(i, "Expected end of string, but instead reached end of data.")
					}
					if !isHex(b[i]) {
						return r.errAt(i, fmt.Sprintf("'%s' is not a hex digit following '\\u' within a JSON string. The string should be correctly escaped.", printable(b[i])))
					}
					i++
				}
			default:
				return r.errAt(i, fmt.Sprintf("'%s' is an invalid escapable character within a JSON string. The string should be correctly escaped.", printable(b[i])))
			}
			continue
		}
		i++
	}
	r.valStart, r.valEnd = start, i
	r.hasEscape = esc
	r.i = i + 1
	return nil
}

// RawValue is the raw token text: string contents without quotes (still escaped), or the
// number/literal text.
func (r *Reader) RawValue() string { return string(r.buf[r.valStart:r.valEnd]) }

// String returns the unescaped value of a String or PropertyName token.
func (r *Reader) String() string {
	raw := r.buf[r.valStart:r.valEnd]
	if !r.hasEscape {
		return string(raw)
	}
	return unescape(raw)
}

func unescape(raw []byte) string {
	var sb strings.Builder
	var pendingHigh rune = -1
	flushHigh := func() {
		if pendingHigh >= 0 {
			sb.WriteRune('\uFFFD')
			pendingHigh = -1
		}
	}
	for i := 0; i < len(raw); {
		c := raw[i]
		if c != '\\' {
			flushHigh()
			sb.WriteByte(c)
			i++
			continue
		}
		i++
		e := raw[i]
		i++
		if e == 'u' {
			v, _ := strconv.ParseUint(string(raw[i:i+4]), 16, 32)
			i += 4
			cp := rune(v)
			if cp >= 0xD800 && cp <= 0xDBFF {
				flushHigh()
				pendingHigh = cp
				continue
			}
			if cp >= 0xDC00 && cp <= 0xDFFF {
				if pendingHigh >= 0 {
					sb.WriteRune(0x10000 + (pendingHigh-0xD800)<<10 + (cp - 0xDC00))
					pendingHigh = -1
				} else {
					sb.WriteRune('\uFFFD')
				}
				continue
			}
			flushHigh()
			sb.WriteRune(cp)
			continue
		}
		flushHigh()
		switch e {
		case 'b':
			sb.WriteByte('\b')
		case 'f':
			sb.WriteByte('\f')
		case 'n':
			sb.WriteByte('\n')
		case 'r':
			sb.WriteByte('\r')
		case 't':
			sb.WriteByte('\t')
		default:
			sb.WriteByte(e)
		}
	}
	flushHigh()
	return sb.String()
}

// Skip skips the value whose first token was just read (or the value of a property name just
// read), like Utf8JsonReader.Skip().
func (r *Reader) Skip() error {
	if r.tok == TokPropertyName {
		if _, err := r.Read(); err != nil {
			return err
		}
	}
	if r.tok != TokStartObject && r.tok != TokStartArray {
		return nil
	}
	depth := len(r.inObject)
	for {
		if _, err := r.Read(); err != nil {
			return err
		}
		if len(r.inObject) < depth {
			return nil
		}
	}
}

// Messages of the InvalidOperationException Utf8JsonReader.GetString / JsonElement.GetString throw.
const (
	MsgInvalidUTF8    = "Cannot transcode invalid UTF-8 JSON text to UTF-16 string."
	MsgMissingLowSurr = "Cannot read incomplete UTF-16 JSON text as string with missing low surrogate."
	msgInvalidSurrFmt = "Cannot read invalid UTF-16 JSON text as string. Invalid surrogate value: '0x%02X'."
)

// StringErr is the message GetString would throw for the current String or PropertyName token
// (an unpaired surrogate escape, or invalid UTF-8), or "" when it reads fine.
func (r *Reader) StringErr() string {
	return StringErrOf(r.buf[r.valStart:r.valEnd], r.hasEscape)
}

// StringErrOf is StringErr for raw (still escaped) string contents.
func StringErrOf(raw []byte, hasEscape bool) string {
	if hasEscape {
		for i := 0; i < len(raw); {
			if raw[i] != '\\' {
				i++
				continue
			}
			if raw[i+1] != 'u' {
				i += 2
				continue
			}
			v, _ := strconv.ParseUint(string(raw[i+2:i+6]), 16, 32)
			i += 6
			if v >= 0xDC00 && v <= 0xDFFF {
				return fmt.Sprintf(msgInvalidSurrFmt, v)
			}
			if v >= 0xD800 && v <= 0xDBFF {
				if i+6 > len(raw) || raw[i] != '\\' || raw[i+1] != 'u' {
					return MsgMissingLowSurr
				}
				lo, _ := strconv.ParseUint(string(raw[i+2:i+6]), 16, 32)
				if lo < 0xDC00 || lo > 0xDFFF {
					return fmt.Sprintf(msgInvalidSurrFmt, lo)
				}
				i += 6
			}
		}
	}
	if !utf8.Valid(raw) {
		return MsgInvalidUTF8
	}
	return ""
}
