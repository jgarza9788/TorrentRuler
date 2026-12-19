// Package yamlx is a port of the parts of YamlDotNet 16.2.1 the app uses: the scanner and parser
// (character for character, with the same error texts and positions), the reflection-based
// deserializer as configured by ConfigSerializer (PascalCase names, unmatched properties ignored),
// and the serializer/emitter for export. Text is processed as UTF-16 code units, like .NET.
package yamlx

import (
	"fmt"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// Mark is YamlDotNet.Core.Mark: a position in the input (Column is 1-based).
type Mark struct {
	Index, Line, Column int64
}

var emptyMark = Mark{0, 1, 1}

func (m Mark) String() string {
	return fmt.Sprintf("Line: %d, Col: %d, Idx: %d", m.Line, m.Column, m.Index)
}

// Error is a YamlException (or one of its subclasses, named by Class).
type Error struct {
	Class      string // YamlException, SyntaxErrorException, SemanticErrorException, AnchorNotFoundException, ForwardAnchorNotSupportedException
	Start, End Mark
	Msg        string
	Inner      error
}

func (e *Error) Error() string         { return e.Msg }
func (e *Error) Unwrap() error         { return e.Inner }
func (e *Error) ExceptionType() string { return e.Class }

func yamlErr(class string, start, end Mark, msg string) *Error {
	return &Error{Class: class, Start: start, End: end, Msg: msg}
}

func syntaxErr(start, end Mark, msg string) *Error {
	return yamlErr("SyntaxErrorException", start, end, msg)
}

func semanticErr(start, end Mark, msg string) *Error {
	return yamlErr("SemanticErrorException", start, end, msg)
}

// throw raises a .NET-style exception inside the port; catch turns it back into an error at the
// public boundary. Only *Error and *dotnet.Exception values are thrown.
func throw(err error) { panic(thrown{err}) }

type thrown struct{ err error }

func catch(errp *error) {
	if r := recover(); r != nil {
		if t, ok := r.(thrown); ok {
			*errp = t.err
			return
		}
		panic(r)
	}
}

// try runs f, returning what it threw.
func try(f func()) (err error) {
	defer catch(&err)
	f()
	return nil
}

func isYaml(err error) bool {
	_, ok := err.(*Error)
	return ok
}

func invalidOp(msg string) error { return dotnet.InvalidOperation(msg) }

const invalidOpDefault = "Operation is not valid due to the current state of the object."

func argOutOfRange(param, msg string) error {
	return dotnet.NewException("ArgumentOutOfRangeException", msg+" (Parameter '"+param+"')")
}

func argException(param, msg string) error {
	return dotnet.NewException("ArgumentException", msg+" (Parameter '"+param+"')")
}
