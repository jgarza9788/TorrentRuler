package dotnet

import "errors"

// Exception is a .NET exception: its type name (unqualified, e.g. "InvalidOperationException")
// and message. Code that mirrors a C# catch filter asks IsA rather than comparing types.
type Exception struct {
	Type    string
	Message string
	Inner   error
}

func (e *Exception) Error() string         { return e.Message }
func (e *Exception) Unwrap() error         { return e.Inner }
func (e *Exception) ExceptionType() string { return e.Type }

// Typed is implemented by every error that stands for a .NET exception.
type Typed interface{ ExceptionType() string }

// NewException builds an Exception.
func NewException(typ, msg string) *Exception { return &Exception{Type: typ, Message: msg} }

// Common messages.
const (
	NullReferenceMessage    = "Object reference not set to an instance of an object."
	OperationCanceledMsg    = "The operation was canceled."
	TaskCanceledMsg         = "A task was canceled."
	ValueCannotBeNullPrefix = "Value cannot be null."
)

// NullReference is NullReferenceException.
func NullReference() *Exception { return NewException("NullReferenceException", NullReferenceMessage) }

// ArgumentNull is ArgumentNullException for a parameter.
func ArgumentNull(param string) *Exception {
	return NewException("ArgumentNullException", ValueCannotBeNullPrefix+" (Parameter '"+param+"')")
}

// InvalidOperation is InvalidOperationException.
func InvalidOperation(msg string) *Exception { return NewException("InvalidOperationException", msg) }

// baseOf is the slice of the .NET exception hierarchy this app's catch filters care about.
var baseOf = map[string]string{
	"TaskCanceledException":        "OperationCanceledException",
	"OperationCanceledException":   "SystemException",
	"ObjectDisposedException":      "InvalidOperationException",
	"InvalidOperationException":    "SystemException",
	"ArgumentNullException":        "ArgumentException",
	"ArgumentOutOfRangeException":  "ArgumentException",
	"ArgumentException":            "SystemException",
	"UriFormatException":           "FormatException",
	"FormatException":              "SystemException",
	"NullReferenceException":       "SystemException",
	"NotSupportedException":        "SystemException",
	"TimeoutException":             "SystemException",
	"IOException":                  "SystemException",
	"FileNotFoundException":        "IOException",
	"DirectoryNotFoundException":   "IOException",
	"PathTooLongException":         "IOException",
	"UnauthorizedAccessException":  "SystemException",
	"HttpRequestException":         "Exception",
	"JsonException":                "Exception",
	"SqliteException":              "DbException",
	"DbException":                  "ExternalException",
	"ExternalException":            "SystemException",
	"RegexMatchTimeoutException":   "TimeoutException",
	"RegexParseException":          "ArgumentException",
	"InvalidCastException":         "SystemException",
	"ConditionCompileException":    "Exception",
	"DbUpdateConcurrencyException": "DbUpdateException",
	"DbUpdateException":            "Exception",
	"CryptographicException":       "SystemException",
	"SystemException":              "Exception",
}

// TypeOf is the .NET exception type an error stands for ("Exception" when unknown).
func TypeOf(err error) string {
	var t Typed
	if errors.As(err, &t) {
		return t.ExceptionType()
	}
	return "Exception"
}

// IsA reports whether err's .NET type is typ or derives from it (C# "ex is T").
func IsA(err error, typ string) bool {
	if err == nil {
		return false
	}
	for t := TypeOf(err); t != ""; t = baseOf[t] {
		if t == typ {
			return true
		}
	}
	return typ == "Exception"
}
