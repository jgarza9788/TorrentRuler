package jsonx

import (
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const hexUpper = "0123456789ABCDEF"

// Quote writes s as a JSON string with System.Text.Json's default (JavaScriptEncoder.Default)
// escaping: HTML-sensitive characters and everything outside printable ASCII become \uXXXX
// (upper-case hex, UTF-16 units), with the short forms \n \r \t \b \f \\ kept.
func Quote(s string) string {
	var sb strings.Builder
	QuoteTo(&sb, s)
	return sb.String()
}

func QuoteTo(sb *strings.Builder, s string) {
	sb.WriteByte('"')
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			r = 0xFFFD
		}
		i += size
		switch r {
		case '\n':
			sb.WriteString(`\n`)
			continue
		case '\r':
			sb.WriteString(`\r`)
			continue
		case '\t':
			sb.WriteString(`\t`)
			continue
		case '\b':
			sb.WriteString(`\b`)
			continue
		case '\f':
			sb.WriteString(`\f`)
			continue
		case '\\':
			sb.WriteString(`\\`)
			continue
		}
		if r >= 0x20 && r < 0x7F && !strings.ContainsRune("\"&'+<>`", r) {
			sb.WriteRune(r)
			continue
		}
		if r > 0xFFFF {
			h, l := utf16.EncodeRune(r)
			writeU(sb, h)
			writeU(sb, l)
			continue
		}
		writeU(sb, r)
	}
	sb.WriteByte('"')
}

func writeU(sb *strings.Builder, r rune) {
	sb.WriteString(`\u`)
	sb.WriteByte(hexUpper[(r>>12)&0xF])
	sb.WriteByte(hexUpper[(r>>8)&0xF])
	sb.WriteByte(hexUpper[(r>>4)&0xF])
	sb.WriteByte(hexUpper[r&0xF])
}

// FormatDouble is double.ToString("R", InvariantCulture) / the JSON writer's double format:
// the shortest round-trippable digits, switching to E notation (E+XX / E-XX, at least two
// exponent digits) when the exponent is < -5 or >= 15.
func FormatDouble(f float64) string {
	if math.IsNaN(f) {
		return "NaN"
	}
	if math.IsInf(f, 1) {
		return "Infinity"
	}
	if math.IsInf(f, -1) {
		return "-Infinity"
	}
	if f == 0 {
		if math.Signbit(f) {
			return "-0"
		}
		return "0"
	}
	// Shortest digits and decimal exponent.
	e := strconv.FormatFloat(f, 'e', -1, 64) // d.ddddde±XX
	neg := false
	if e[0] == '-' {
		neg = true
		e = e[1:]
	}
	mant, expStr, _ := strings.Cut(e, "e")
	digits := strings.Replace(mant, ".", "", 1)
	exp, _ := strconv.Atoi(expStr)
	var out string
	if exp >= 15 || exp < -5 {
		out = digits[:1]
		if len(digits) > 1 {
			out += "." + digits[1:]
		}
		sign := "+"
		if exp < 0 {
			sign = "-"
			exp = -exp
		}
		es := strconv.Itoa(exp)
		if len(es) < 2 {
			es = "0" + es
		}
		out += "E" + sign + es
	} else if exp >= 0 {
		if len(digits) <= exp+1 {
			out = digits + strings.Repeat("0", exp+1-len(digits))
		} else {
			out = digits[:exp+1] + "." + digits[exp+1:]
		}
	} else {
		out = "0." + strings.Repeat("0", -exp-1) + digits
	}
	if neg {
		out = "-" + out
	}
	return out
}

// Writer builds JSON text compactly or indented (2 spaces, like WriteIndented = true).
type Writer struct {
	sb       strings.Builder
	indent   bool
	stack    []int // number of items written in each open container
	afterKey bool
}

func NewWriter(indent bool) *Writer { return &Writer{indent: indent} }

func (w *Writer) String() string { return w.sb.String() }

func (w *Writer) newline() {
	w.sb.WriteByte('\n')
	for range w.stack {
		w.sb.WriteString("  ")
	}
}

func (w *Writer) beforeValue() {
	if w.afterKey {
		w.afterKey = false
		return
	}
	if n := len(w.stack); n > 0 {
		if w.stack[n-1] > 0 {
			w.sb.WriteByte(',')
		}
		w.stack[n-1]++
		if w.indent {
			w.newline()
		}
	}
}

func (w *Writer) Key(name string) {
	w.beforeValue()
	QuoteTo(&w.sb, name)
	w.sb.WriteByte(':')
	if w.indent {
		w.sb.WriteByte(' ')
	}
	w.afterKey = true
}

func (w *Writer) StartObject() { w.beforeValue(); w.sb.WriteByte('{'); w.stack = append(w.stack, 0) }
func (w *Writer) StartArray()  { w.beforeValue(); w.sb.WriteByte('['); w.stack = append(w.stack, 0) }

func (w *Writer) end(c byte) {
	n := w.stack[len(w.stack)-1]
	w.stack = w.stack[:len(w.stack)-1]
	if w.indent && n > 0 {
		w.newline()
	}
	w.sb.WriteByte(c)
}

func (w *Writer) EndObject() { w.end('}') }
func (w *Writer) EndArray()  { w.end(']') }

func (w *Writer) Str(s string) { w.beforeValue(); QuoteTo(&w.sb, s) }

// StrP writes a nullable string.
func (w *Writer) StrP(s *string) {
	if s == nil {
		w.Null()
		return
	}
	w.Str(*s)
}
func (w *Writer) Null()       { w.beforeValue(); w.sb.WriteString("null") }
func (w *Writer) Bool(b bool) { w.beforeValue(); w.sb.WriteString(strconv.FormatBool(b)) }
func (w *Writer) Int(v int64) { w.beforeValue(); w.sb.WriteString(strconv.FormatInt(v, 10)) }

// Double writes a finite double as Utf8JsonWriter does: double.ToString()'s shortest
// round-trip form, not "R"'s.
func (w *Writer) Double(v float64)   { w.beforeValue(); w.sb.WriteString(dotnet.DoubleToString(v)) }
func (w *Writer) RawNumber(s string) { w.beforeValue(); w.sb.WriteString(s) }

// Element writes a parsed element back out.
func (w *Writer) Element(e *Element) {
	switch e.Kind {
	case KindNull:
		w.Null()
	case KindTrue:
		w.Bool(true)
	case KindFalse:
		w.Bool(false)
	case KindString:
		w.Str(e.Str)
	case KindNumber:
		w.RawNumber(e.Raw)
	case KindArray:
		w.StartArray()
		for _, it := range e.Items {
			w.Element(it)
		}
		w.EndArray()
	case KindObject:
		w.StartObject()
		for _, m := range e.Members {
			w.Key(m.Name)
			w.Element(m.Value)
		}
		w.EndObject()
	}
}

// Serializable reports whether JsonSerializer can write the element back out: a string or
// property name that GetString would reject (an unpaired surrogate escape, invalid UTF-8) makes
// serialization fail.
func (e *Element) Serializable() bool {
	if e == nil {
		return true
	}
	if e.StrErr != "" {
		return false
	}
	for _, it := range e.Items {
		if !it.Serializable() {
			return false
		}
	}
	for _, m := range e.Members {
		if m.NameErr != "" || !m.Value.Serializable() {
			return false
		}
	}
	return true
}

// SerializeFailedMessage is the InvalidOperationException JsonSerializer throws for such a value.
func SerializeFailedMessage(path string) string {
	return "The object or value could not be serialized. Path: " + path + "."
}
