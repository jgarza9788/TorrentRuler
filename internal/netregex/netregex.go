// Package netregex compiles .NET-syntax regular expressions (via regexp2, a port of the .NET
// engine) and reports errors the way System.Text.RegularExpressions does.
package netregex

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/jgarza9788/torrentruler/internal/third_party/regexp2"
	"github.com/jgarza9788/torrentruler/internal/third_party/regexp2/syntax"
)

// TimeoutMessage is RegexMatchTimeoutException's message.
const TimeoutMessage = "The Regex engine has timed out while trying to match a pattern to an input string. This can occur for many reasons, including very large inputs or excessive backtracking caused by nested quantifiers, back-references and other factors."

var descriptions = map[syntax.ErrorCode]string{
	syntax.ErrUnterminatedComment:        "Unterminated (?#...) comment.",
	syntax.ErrInvalidRepeatSize:          "Illegal {x,y} with x > y.",
	syntax.ErrCaptureGroupOutOfRange:     "Quantifier and capture group numbers must be less than or equal to Int32.MaxValue.",
	syntax.ErrUnexpectedParen:            "Too many )'s.",
	syntax.ErrMissingParen:               "Not enough )'s.",
	syntax.ErrConditionalExpression:      "Illegal conditional (?(...)) expression.",
	syntax.ErrTooManyAlternates:          "Too many | in (?()|).",
	syntax.ErrUnrecognizedGrouping:       "Unrecognized grouping construct.",
	syntax.ErrInvalidGroupName:           "Invalid group name: Group names must begin with a word character.",
	syntax.ErrCapNumNotZero:              "Capture number cannot be zero.",
	syntax.ErrAlternationCantCapture:     "Alternation conditions do not capture and cannot be named.",
	syntax.ErrAlternationCantHaveComment: "Alternation conditions cannot be comments.",
	syntax.ErrIllegalEndEscape:           "Illegal \\ at end of pattern.",
	syntax.ErrMalformedSlashP:            "Malformed \\p{X} character escape.",
	syntax.ErrIncompleteSlashP:           "Incomplete \\p{X} character escape.",
	syntax.ErrMissingControl:             "Missing control character.",
	syntax.ErrUnrecognizedControl:        "Unrecognized control character.",
	syntax.ErrTooFewHex:                  "Insufficient or invalid hexadecimal digits.",
	syntax.ErrInvalidHex:                 "Insufficient or invalid hexadecimal digits.",
	syntax.ErrMalformedNameRef:           "Malformed \\k<...> named back reference.",
	syntax.ErrUnterminatedBracket:        "Unterminated [] set.",
	syntax.ErrReversedCharRange:          "[x-y] range in reverse order.",
	syntax.ErrInvalidRepeatOp:            "Nested quantifier.",
	syntax.ErrMissingRepeatArgument:      "Quantifier following nothing.",
}

// ParseError is RegexParseException.
type ParseError struct{ Msg string }

func (e *ParseError) Error() string { return e.Msg }

// TimeoutError is RegexMatchTimeoutException.
type TimeoutError struct{}

func (TimeoutError) Error() string { return TimeoutMessage }

func describe(e *syntax.Error) string {
	switch e.Code {
	case syntax.ErrUndefinedBackRef:
		return fmt.Sprintf("Reference to undefined group number %v.", e.Args...)
	case syntax.ErrUndefinedNameRef:
		return fmt.Sprintf("Reference to undefined group name '%v'.", e.Args...)
	case syntax.ErrUnknownSlashP:
		return fmt.Sprintf("Unknown property '%v'.", e.Args...)
	case syntax.ErrUnrecognizedEscape:
		return fmt.Sprintf("Unrecognized escape sequence \\%v.", e.Args...)
	case syntax.ErrBadClassInCharRange:
		return fmt.Sprintf("Cannot include class \\%v in character range.", e.Args...)
	case syntax.ErrMalformedReference:
		return fmt.Sprintf("Conditional alternation is missing a closing parenthesis after the group number %v.", e.Args...)
	case syntax.ErrUndefinedReference:
		return fmt.Sprintf("Conditional alternation refers to an undefined group number %v.", e.Args...)
	}
	if d, ok := descriptions[e.Code]; ok {
		return d
	}
	return strings.TrimPrefix(e.Error(), "error parsing regexp: ")
}

// Regex is a compiled pattern.
type Regex struct{ re *regexp2.Regexp }

// Compile compiles with the given regexp2 options and match timeout.
func Compile(pattern string, opts regexp2.RegexOptions, timeout time.Duration) (*Regex, error) {
	if msg := Validate(pattern, opts&regexp2.IgnoreCase != 0); msg != "" {
		return nil, &ParseError{Msg: msg}
	}
	re, err := regexp2.Compile(pattern, opts|regexp2.UTF16)
	if err != nil {
		var se *syntax.Error
		if errors.As(err, &se) {
			return nil, &ParseError{Msg: fmt.Sprintf("Invalid pattern '%s' at offset %d. %s", pattern, offsetOf(se), describe(se))}
		}
		return nil, &ParseError{Msg: err.Error()}
	}
	if timeout > 0 {
		re.MatchTimeout = timeout
	}
	return &Regex{re: re}, nil
}

// offsetOf reports the parser position when the vendored parser exposes it; otherwise the
// pattern length, which is where most .NET parse errors are reported.
func offsetOf(e *syntax.Error) int {
	if p, ok := any(e).(interface{ Offset() int }); ok {
		return p.Offset()
	}
	return len([]rune(e.Expr))
}

// IsMatch reports whether input matches; a timeout returns TimeoutError.
func (r *Regex) IsMatch(input string) (bool, error) {
	ok, err := r.re.MatchRunes(syntax.UTF16Runes(input))
	if err != nil {
		if strings.Contains(err.Error(), "timeout") {
			return false, TimeoutError{}
		}
		return false, err
	}
	return ok, nil
}

var cache sync.Map // pattern -> *Regex

// CachedSQL compiles with IgnoreCase | CultureInvariant and a 1s timeout, caching by pattern
// (the snapshot's regexp UDF).
func CachedSQL(pattern string) (*Regex, error) {
	if v, ok := cache.Load(pattern); ok {
		return v.(*Regex), nil
	}
	re, err := Compile(pattern, regexp2.IgnoreCase, time.Second)
	if err != nil {
		return nil, err
	}
	v, _ := cache.LoadOrStore(pattern, re)
	return v.(*Regex), nil
}

// MustCompile compiles a pattern known to be valid.
func MustCompile(pattern string, opts regexp2.RegexOptions) *Regex {
	re, err := Compile(pattern, opts, 0)
	if err != nil {
		panic(err)
	}
	return re
}

// Group is one capture group's outcome.
type Group struct {
	Success bool
	Value   string
}

// Match runs the regex once from the start of input and returns its groups (index 0 is the
// whole match); nil when there is no match.
func (r *Regex) Match(input string) ([]Group, error) {
	runes := syntax.UTF16Runes(input)
	m, err := r.re.FindRunesMatch(runes)
	if err != nil {
		if strings.Contains(err.Error(), "timeout") {
			return nil, TimeoutError{}
		}
		return nil, err
	}
	if m == nil {
		return nil, nil
	}
	gs := m.Groups()
	out := make([]Group, len(gs))
	for i, g := range gs {
		if len(g.Captures) == 0 {
			continue
		}
		out[i] = Group{Success: true, Value: unitsToString(g.Runes())}
	}
	return out, nil
}

func unitsToString(units []rune) string {
	u := make([]uint16, len(units))
	for i, r := range units {
		u[i] = uint16(r)
	}
	return string(utf16.Decode(u))
}

func (e *ParseError) ExceptionType() string { return "RegexParseException" }
func (TimeoutError) ExceptionType() string  { return "RegexMatchTimeoutException" }

// Replace is Regex.Replace(input, replacement) with a literal replacement (no substitutions).
func (r *Regex) Replace(input, replacement string) (string, error) {
	out, err := r.re.ReplaceFunc(input, func(regexp2.Match) string { return replacement }, -1, -1)
	if err != nil {
		return "", TimeoutError{}
	}
	return out, nil
}
