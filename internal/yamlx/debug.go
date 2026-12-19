package yamlx

import (
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// Esc renders a string the way the differential-test harnesses do: printable ASCII as is,
// everything else as \uXXXX UTF-16 escapes.
func Esc(s *string) string {
	if s == nil {
		return "<null>"
	}
	var sb strings.Builder
	sb.WriteByte('"')
	for _, c := range utf16.Encode([]rune(*s)) {
		if c >= 0x20 && c <= 0x7e && c != '\\' && c != '"' {
			sb.WriteByte(byte(c))
		} else {
			fmt.Fprintf(&sb, "\\u%04x", c)
		}
	}
	sb.WriteByte('"')
	return sb.String()
}

func esc(s string) string { return Esc(&s) }

// DescribeError renders an exception for the harnesses.
func DescribeError(err error) string {
	switch e := err.(type) {
	case *Error:
		return fmt.Sprintf("X %s %s [%s] [%s]", e.Class, esc(e.Msg), e.Start, e.End)
	case *dotnet.Exception:
		return "X " + e.Type + " " + esc(e.Message)
	}
	return "X ? " + esc(err.Error())
}

// DebugEvents parses input and lists its events (or the exception that stopped the parser).
func DebugEvents(input string) string {
	var sb strings.Builder
	p := newParser(to16(input))
	err := try(func() {
		for p.MoveNext() {
			e := p.Current
			fmt.Fprintf(&sb, "%s [%s] [%s]", evNames[e.kind], e.start, e.end)
			if e.isNode() {
				a := "-"
				if e.anchor != "" {
					a = esc(e.anchor)
				}
				t := "-"
				if e.tag != nil {
					t = esc(*e.tag)
				}
				fmt.Fprintf(&sb, " a=%s t=%s", a, t)
			}
			if e.kind == evScalar {
				fmt.Fprintf(&sb, " v=%s s=%d k=%s", esc(e.value), e.style, map[bool]string{true: "True", false: "False"}[e.isKey])
			}
			sb.WriteByte('\n')
		}
		sb.WriteString("END\n")
	})
	if err != nil {
		sb.WriteString(DescribeError(err) + "\n")
	}
	return "CASE\n" + sb.String()
}
