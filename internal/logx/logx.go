// Package logx reproduces the app's NLog setup: JSON lines on stdout and, optionally, a daily
// rolling text file (7-day retention), with a runtime-adjustable minimum level for application
// loggers. Messages are Microsoft.Extensions.Logging templates ("{Name}" placeholders) rendered
// the way MEL's formatter does.
package logx

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

type Level int

const (
	Trace Level = iota
	Debug
	Info
	Warn
	Error
	Fatal
	Off
)

var levelNames = []string{"TRACE", "DEBUG", "INFO", "WARN", "ERROR", "FATAL", "OFF"}

// MapLevel maps AppSettings.LogLevel (Microsoft naming) to a level.
func MapLevel(v *string) Level {
	if v == nil {
		return Info
	}
	switch *v {
	case "Trace":
		return Trace
	case "Debug":
		return Debug
	case "Information":
		return Info
	case "Warning":
		return Warn
	case "Error":
		return Error
	case "Critical":
		return Fatal
	}
	return Info
}

type state struct {
	mu       sync.Mutex
	minLevel Level
	fileDir  string // "" = no file target
	file     *os.File
	fileDay  string
	stdout   io.Writer
}

var st = &state{minLevel: Info, stdout: os.Stdout}

// SetConsole redirects the console sink (tests and tools).
func SetConsole(w io.Writer) {
	st.mu.Lock()
	st.stdout = w
	st.mu.Unlock()
}

// Configure is NLogSetup.Build.
func Configure(logDir string, minLevel Level, includeFile bool) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.minLevel = minLevel
	if includeFile {
		if err := os.MkdirAll(logDir, 0o755); err != nil {
			return err
		}
		st.fileDir = logDir
	}
	return nil
}

// ApplyMinLevel re-points the application rule at a new minimum level.
func ApplyMinLevel(l Level) {
	st.mu.Lock()
	st.minLevel = l
	st.mu.Unlock()
}

// Logger is an ILogger<T> for a category (the full .NET type name the C# code logged under).
type Logger struct{ name string }

func Get(category string) *Logger { return &Logger{name: category} }

func (l *Logger) Trace(tmpl string, args ...any) { l.Log(Trace, nil, tmpl, args...) }
func (l *Logger) Debug(tmpl string, args ...any) { l.Log(Debug, nil, tmpl, args...) }
func (l *Logger) Info(tmpl string, args ...any)  { l.Log(Info, nil, tmpl, args...) }
func (l *Logger) Warn(err error, tmpl string, args ...any) {
	l.Log(Warn, err, tmpl, args...)
}
func (l *Logger) Error(err error, tmpl string, args ...any) {
	l.Log(Error, err, tmpl, args...)
}

func (l *Logger) enabled(level Level) bool {
	n := l.name
	if n == "Microsoft.Hosting.Lifetime" {
		return level >= Info
	}
	if strings.HasPrefix(n, "Microsoft.") || strings.HasPrefix(n, "System.Net.Http.") {
		if level <= Info {
			return false
		}
	}
	return level >= st.minLevel
}

// Log writes one event.
func (l *Logger) Log(level Level, err error, tmpl string, args ...any) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if !l.enabled(level) && !(l.name == "Microsoft.Hosting.Lifetime" && level >= Info) {
		return
	}
	now := dotnet.Now()
	msg := Format(tmpl, args...)
	exc := ""
	if err != nil {
		exc = ExceptionString(err)
	}
	// Console: JSON lines.
	var b strings.Builder
	// NLog 6 JsonLayout: SuppressSpaces and no Unicode escaping by default; empty values are
	// left out.
	b.WriteString(`{"time":"`)
	b.WriteString(jsonEscape(longdate(now)))
	b.WriteString(`","level":"`)
	b.WriteString(levelNames[level])
	b.WriteString(`","logger":"`)
	b.WriteString(jsonEscape(l.name))
	b.WriteString(`"`)
	if msg != "" {
		b.WriteString(`,"message":"`)
		b.WriteString(jsonEscape(msg))
		b.WriteString(`"`)
	}
	if exc != "" {
		b.WriteString(`,"exception":"`)
		b.WriteString(jsonEscape(exc))
		b.WriteString(`"`)
	}
	b.WriteString("}\n")
	io.WriteString(st.stdout, b.String())
	if st.fileDir == "" {
		return
	}
	short := l.name
	if i := strings.LastIndexByte(short, '.'); i >= 0 {
		short = short[i+1:]
	}
	line := longdate(now) + "|" + fmt.Sprintf("%-5s", levelNames[level]) + "|" + short + "|" + msg
	if exc != "" {
		line += "\n" + exc
	}
	st.writeFile(now, line+"\n")
}

func (s *state) writeFile(now time.Time, line string) {
	day := now.Format("2006-01-02")
	if s.file == nil || s.fileDay != day {
		if s.file != nil {
			s.file.Close()
		}
		f, err := os.OpenFile(filepath.Join(s.fileDir, "torrentruler-"+day+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			s.file = nil
			return
		}
		s.file, s.fileDay = f, day
		s.prune(now)
	}
	s.file.WriteString(line)
}

// prune deletes daily files older than 7 days (MaxArchiveDays = 7).
func (s *state) prune(now time.Time) {
	matches, _ := filepath.Glob(filepath.Join(s.fileDir, "torrentruler-*.log"))
	sort.Strings(matches)
	cutoff := now.AddDate(0, 0, -7).Format("2006-01-02")
	for _, m := range matches {
		base := filepath.Base(m)
		d := strings.TrimSuffix(strings.TrimPrefix(base, "torrentruler-"), ".log")
		if len(d) == 10 && d < cutoff {
			os.Remove(m)
		}
	}
}

// longdate is ${longdate}: local time, yyyy-MM-dd HH:mm:ss.ffff.
func longdate(t time.Time) string {
	t = t.Local()
	return t.Format("2006-01-02 15:04:05.") + fmt.Sprintf("%04d", t.Nanosecond()/100000)
}

// jsonEscape is NLog's JSON string encoding.
func jsonEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20:
			b.WriteString(`\u` + fmt.Sprintf("%04x", r))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ExceptionString stands in for Exception.ToString(): "{Type}: {Message}", then each inner
// exception (.NET stack traces have no Go equivalent).
func ExceptionString(err error) string {
	typ := dotnet.TypeOf(err)
	s := qualified(typ) + ": " + err.Error()
	if u, ok := err.(interface{ Unwrap() error }); ok {
		if inner := u.Unwrap(); inner != nil {
			if _, typed := inner.(dotnet.Typed); typed {
				s += "\n ---> " + ExceptionString(inner)
				s += "\n   --- End of inner exception stack trace ---"
			}
		}
	}
	return s
}

var namespaces = map[string]string{
	"HttpRequestException":         "System.Net.Http.",
	"TaskCanceledException":        "System.Threading.Tasks.",
	"KeyNotFoundException":         "System.Collections.Generic.",
	"JsonException":                "System.Text.Json.",
	"SqliteException":              "Microsoft.Data.Sqlite.",
	"DbException":                  "System.Data.Common.",
	"IOException":                  "System.IO.",
	"FileNotFoundException":        "System.IO.",
	"DirectoryNotFoundException":   "System.IO.",
	"PathTooLongException":         "System.IO.",
	"RegexMatchTimeoutException":   "System.Text.RegularExpressions.",
	"RegexParseException":          "System.Text.RegularExpressions.",
	"ConditionCompileException":    "TorrentRuler.Engine.Conditions.",
	"CryptographicException":       "System.Security.Cryptography.",
	"XmlException":                 "System.Xml.",
	"DbUpdateException":            "Microsoft.EntityFrameworkCore.",
	"DbUpdateConcurrencyException": "Microsoft.EntityFrameworkCore.",
}

func qualified(typ string) string {
	if ns, ok := namespaces[typ]; ok {
		return ns + typ
	}
	return "System." + typ
}

// Format renders a MEL message template: "{Name}" or "{Name:format}" holes filled in order,
// "{{" and "}}" as literal braces.
func Format(tmpl string, args ...any) string {
	var b strings.Builder
	n := 0
	for i := 0; i < len(tmpl); i++ {
		c := tmpl[i]
		if c == '{' {
			if i+1 < len(tmpl) && tmpl[i+1] == '{' {
				b.WriteByte('{')
				i++
				continue
			}
			end := strings.IndexByte(tmpl[i:], '}')
			if end < 0 {
				b.WriteString(tmpl[i:])
				break
			}
			hole := tmpl[i+1 : i+end]
			format := ""
			if j := strings.IndexByte(hole, ':'); j >= 0 {
				format = hole[j+1:]
			}
			if n < len(args) {
				b.WriteString(formatValue(args[n], format))
			} else {
				b.WriteString(tmpl[i : i+end+1])
			}
			n++
			i += end
			continue
		}
		if c == '}' && i+1 < len(tmpl) && tmpl[i+1] == '}' {
			b.WriteByte('}')
			i++
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// Stringer lets a value choose how it appears in a log message.
type Stringer interface{ LogString() string }

func formatValue(v any, _ string) string {
	switch x := v.(type) {
	case nil:
		return "(null)"
	case Stringer:
		return x.LogString()
	case string:
		return x
	case *string:
		if x == nil {
			return "(null)"
		}
		return *x
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case *int:
		if x == nil {
			return "(null)"
		}
		return strconv.Itoa(*x)
	case bool:
		if x {
			return "True"
		}
		return "False"
	case []string:
		return strings.Join(x, ", ")
	case fmt.Stringer:
		return x.String()
	case error:
		return x.Error()
	}
	return fmt.Sprint(v)
}
