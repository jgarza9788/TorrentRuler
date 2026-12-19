package jsonx

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// JsonError is what JsonSerializer throws (JsonException / NotSupportedException): a message
// that already carries the " Path: ... | LineNumber: ... | BytePositionInLine: ..." suffix where
// .NET adds one.
type JsonError struct {
	Msg          string
	NotSupported bool // NotSupportedException rather than JsonException
}

func (e *JsonError) Error() string { return e.Msg }

// Dec drives a Reader while tracking the serializer's JSON path, so errors read like
// JsonSerializer's.
type Dec struct {
	R    *Reader
	path []string
}

func NewDec(data []byte) *Dec { return &Dec{R: NewReader(data)} }

func (d *Dec) Path() string {
	var sb strings.Builder
	sb.WriteString("$")
	for _, p := range d.path {
		sb.WriteString(p)
	}
	return sb.String()
}

func (d *Dec) PushProp(name string) {
	if strings.ContainsAny(name, ".'/\"[]()\t\n\r\f\b\\\u0085\u2028\u2029 ") {
		d.path = append(d.path, "['"+name+"']")
	} else {
		d.path = append(d.path, "."+name)
	}
}

func (d *Dec) PushIndex(i int) { d.path = append(d.path, "["+strconv.Itoa(i)+"]") }
func (d *Dec) Pop()            { d.path = d.path[:len(d.path)-1] }

func (d *Dec) suffix(line, pos int) string {
	return fmt.Sprintf(" Path: %s | LineNumber: %d | BytePositionInLine: %d.", d.Path(), line, pos)
}

// Fail builds a JsonException at the reader's current position.
func (d *Dec) Fail(msg string) error {
	return &JsonError{Msg: msg + d.suffix(d.R.Line(), d.R.Pos())}
}

// FailNotSupported builds a NotSupportedException at the reader's current position.
func (d *Dec) FailNotSupported(msg string) error {
	return &JsonError{Msg: msg + d.suffix(d.R.Line(), d.R.Pos()), NotSupported: true}
}

// FailBare is a JsonException without position info (e.g. missing required properties).
func FailBare(msg string) error { return &JsonError{Msg: msg} }

// CannotConvert is "The JSON value could not be converted to {type}."
func (d *Dec) CannotConvert(typeName string) error {
	return d.Fail("The JSON value could not be converted to " + typeName + ".")
}

func (d *Dec) wrap(err error) error {
	if re, ok := err.(*ReaderError); ok {
		return &JsonError{Msg: re.Msg + d.suffix(re.Line, re.Pos)}
	}
	return err
}

// Next reads the next token; reaching the end of input where a token was expected is an error.
func (d *Dec) Next() error {
	ok, err := d.R.Read()
	if err != nil {
		return d.wrap(err)
	}
	if !ok {
		return d.Fail("Expected depth to be zero at the end of the JSON payload. There is an open JSON object or array that should be closed.")
	}
	return nil
}

// Begin reads the first token of the payload.
func (d *Dec) Begin() error { return d.Next() }

// End verifies nothing but whitespace follows the root value.
func (d *Dec) End() error {
	_, err := d.R.Read()
	if err != nil {
		return d.wrap(err)
	}
	return nil
}

// Skip skips the current value.
func (d *Dec) Skip() error { return d.wrap(d.R.Skip()) }

// Tok is the current token type.
func (d *Dec) Tok() TokenType { return d.R.TokenType() }

// ---- primitive readers: the current token is the value ----

// ReadString reads a nullable string (System.String).
func (d *Dec) ReadString() (*string, error) {
	switch d.Tok() {
	case TokNull:
		return nil, nil
	case TokString:
		if d.R.StringErr() != "" {
			return nil, d.CannotConvert("System.String")
		}
		s := d.R.String()
		return &s, nil
	}
	return nil, d.CannotConvert("System.String")
}

func (d *Dec) ReadBool() (bool, error) {
	switch d.Tok() {
	case TokTrue:
		return true, nil
	case TokFalse:
		return false, nil
	}
	return false, d.CannotConvert("System.Boolean")
}

// ReadInt reads an integer of the given bit size (32 or 64) and .NET type name.
func (d *Dec) ReadInt(bits int, typeName string) (int64, error) {
	if d.Tok() != TokNumber {
		return 0, d.CannotConvert(typeName)
	}
	v, ok := ParseIntToken(d.R.RawValue(), bits)
	if !ok {
		return 0, d.CannotConvert(typeName)
	}
	return v, nil
}

// ParseIntToken parses a JSON number token as an integer: no fraction or exponent allowed.
func ParseIntToken(raw string, bits int) (int64, bool) {
	if strings.ContainsAny(raw, ".eE") {
		return 0, false
	}
	v, err := strconv.ParseInt(raw, 10, bits)
	if err != nil {
		return 0, false
	}
	return v, true
}

// ParseDoubleToken parses a JSON number token as JsonElement.GetDouble / Utf8JsonReader.GetDouble
// do: overflow yields ±Infinity, underflow 0.
func ParseDoubleToken(raw string) (float64, bool) {
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return v, true
		}
		return 0, false
	}
	return v, true
}

// ParseDoubleString parses a quoted number (JsonNumberHandling.AllowReadingFromString): the
// exact literals NaN, Infinity and -Infinity, or a finite number in Utf8Parser's 'G' format.
func ParseDoubleString(s string) (float64, bool) {
	switch s {
	case "NaN":
		return math.NaN(), true
	case "Infinity":
		return math.Inf(1), true
	case "-Infinity":
		return math.Inf(-1), true
	}
	if !utf8ParserDouble(s) {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// ParseIntString parses a quoted integer: optional sign, digits only.
func ParseIntString(s string, bits int) (int64, bool) {
	t := s
	if t != "" && (t[0] == '+' || t[0] == '-') {
		t = t[1:]
	}
	if t == "" {
		return 0, false
	}
	for i := 0; i < len(t); i++ {
		if t[i] < '0' || t[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseInt(s, 10, bits)
	if err != nil {
		return 0, false
	}
	return v, true
}

// utf8ParserDouble reports whether s is [sign] digits [. digits] [e [sign] digits] with at least
// one mantissa digit.
func utf8ParserDouble(s string) bool {
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
	}
	return i == len(s)
}

func (d *Dec) ReadDouble() (float64, error) {
	if d.Tok() != TokNumber {
		return 0, d.CannotConvert("System.Double")
	}
	v, ok := ParseDoubleToken(d.R.RawValue())
	if !ok {
		return 0, d.CannotConvert("System.Double")
	}
	return v, nil
}

// ReadEnum reads a JsonStringEnumConverter enum: a name (case-insensitive, comma-separated
// list, or numeric string) or an Int32 number.
func (d *Dec) ReadEnum(names []string, typeName string, parse func(string, []string, bool) (int, bool)) (int, error) {
	switch d.Tok() {
	case TokString:
		s := d.R.String()
		if v, ok := parse(s, names, true); ok {
			return v, nil
		}
	case TokNumber:
		if v, ok := ParseIntToken(d.R.RawValue(), 32); ok {
			return int(v), nil
		}
	}
	return 0, d.CannotConvert(typeName)
}

// ReadIntList reads List<int> (nil for JSON null).
func (d *Dec) ReadIntList() ([]int, error) {
	if d.Tok() == TokNull {
		return nil, nil
	}
	if d.Tok() != TokStartArray {
		return nil, d.CannotConvert("System.Collections.Generic.List`1[System.Int32]")
	}
	out := []int{}
	for i := 0; ; i++ {
		d.PushIndex(i)
		if err := d.Next(); err != nil {
			return nil, err
		}
		if d.Tok() == TokEndArray {
			return out, nil // the caller pops: a root list's path keeps the index
		}
		v, err := d.ReadInt(32, "System.Int32")
		if err != nil {
			return nil, err
		}
		out = append(out, int(v))
		d.Pop()
	}
}

// ReadStringList reads List<string>; JSON null elements become nil entries.
func (d *Dec) ReadStringList() ([]*string, bool, error) {
	if d.Tok() == TokNull {
		return nil, true, nil
	}
	if d.Tok() != TokStartArray {
		return nil, false, d.CannotConvert("System.Collections.Generic.List`1[System.String]")
	}
	out := []*string{}
	for i := 0; ; i++ {
		d.PushIndex(i)
		if err := d.Next(); err != nil {
			return nil, false, err
		}
		if d.Tok() == TokEndArray {
			d.Pop()
			return out, false, nil
		}
		v, err := d.ReadString()
		if err != nil {
			return nil, false, err
		}
		out = append(out, v)
		d.Pop()
	}
}

// ---- JsonElement ----

type Kind int

const (
	KindUndefined Kind = iota
	KindObject
	KindArray
	KindString
	KindNumber
	KindTrue
	KindFalse
	KindNull
)

// Member is one property of an object element (duplicates kept, in order).
type Member struct {
	Name    string
	NameErr string // what reading Name would throw (see Reader.StringErr), or ""
	Value   *Element
}

// Element is a parsed JSON value (System.Text.Json.JsonElement).
type Element struct {
	Kind    Kind
	Str     string // string value (unescaped)
	StrErr  string // what GetString would throw (see Reader.StringErr), or ""
	Raw     string // number text
	Items   []*Element
	Members []Member
}

// ReadElement captures the current value as an Element.
func (d *Dec) ReadElement() (*Element, error) {
	switch d.Tok() {
	case TokNull:
		return &Element{Kind: KindNull}, nil
	case TokTrue:
		return &Element{Kind: KindTrue}, nil
	case TokFalse:
		return &Element{Kind: KindFalse}, nil
	case TokString:
		return &Element{Kind: KindString, Str: d.R.String(), StrErr: d.R.StringErr()}, nil
	case TokNumber:
		return &Element{Kind: KindNumber, Raw: d.R.RawValue()}, nil
	case TokStartArray:
		e := &Element{Kind: KindArray, Items: []*Element{}}
		for {
			if err := d.Next(); err != nil {
				return nil, err
			}
			if d.Tok() == TokEndArray {
				return e, nil
			}
			c, err := d.ReadElement()
			if err != nil {
				return nil, err
			}
			e.Items = append(e.Items, c)
		}
	case TokStartObject:
		e := &Element{Kind: KindObject}
		for {
			if err := d.Next(); err != nil {
				return nil, err
			}
			if d.Tok() == TokEndObject {
				return e, nil
			}
			name, nameErr := d.R.String(), d.R.StringErr()
			if err := d.Next(); err != nil {
				return nil, err
			}
			c, err := d.ReadElement()
			if err != nil {
				return nil, err
			}
			e.Members = append(e.Members, Member{Name: name, NameErr: nameErr, Value: c})
		}
	}
	return nil, d.Fail("unexpected token")
}

// ParseElement parses a whole document (JsonDocument.Parse). Errors are JsonReaderException
// messages, which carry no Path.
func ParseElement(data []byte) (*Element, error) {
	d := NewDec(data)
	e, err := parseElement(d)
	if err != nil {
		if je, ok := err.(*JsonError); ok {
			if i := strings.Index(je.Msg, " Path: $"); i >= 0 {
				if j := strings.Index(je.Msg[i:], " | LineNumber:"); j >= 0 {
					je.Msg = je.Msg[:i] + " " + je.Msg[i+j+3:]
				}
			}
		}
		return nil, err
	}
	return e, nil
}

func parseElement(d *Dec) (*Element, error) {
	if err := d.Begin(); err != nil {
		return nil, err
	}
	e, err := d.ReadElement()
	if err != nil {
		return nil, err
	}
	if err := d.End(); err != nil {
		return nil, err
	}
	return e, nil
}

// Get returns the last member with that name (JsonElement.TryGetProperty returns the first;
// see GetFirst).
func (e *Element) GetFirst(name string) (*Element, bool) {
	if e == nil || e.Kind != KindObject {
		return nil, false
	}
	for _, m := range e.Members {
		if m.Name == name {
			return m.Value, true
		}
	}
	return nil, false
}

func (e *JsonError) ExceptionType() string {
	if e.NotSupported {
		return "NotSupportedException"
	}
	return "JsonException"
}
