package yamlx

import (
	"github.com/jgarza9788/torrentruler/internal/dtparse"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
	"github.com/jgarza9788/torrentruler/internal/netregex"
	"github.com/jgarza9788/torrentruler/internal/third_party/regexp2"
)

func invalidCast(from, to *Type) error {
	return dotnet.NewException("InvalidCastException", "Invalid cast from '"+from.Name+"' to '"+to.Name+"'.")
}

func sameType(a, b *Type) bool { return a == b || a.Name == b.Name }

// changeType is YamlDotNet's TypeConverter.ChangeType with the invariant culture, for the types
// the app's DTOs can meet. Failures throw (callers wrap them as "Exception during deserialization").
func changeType(value any, dest *Type) any {
	if value == nil {
		if valueValueType(dest) {
			return defaultOf(dest)
		}
		return nil
	}
	src := typeOf(value)
	if dest.Kind == KObject || sameType(src, dest) {
		return value
	}
	switch dest.Kind {
	case KString:
		return convertToString(value)
	case KBool:
		switch v := value.(type) {
		case string:
			if v == "0" {
				return false
			}
			if v == "1" {
				return true
			}
			return boolConverterFrom(v)
		case int32:
			return v != 0
		case float64:
			return v != 0 || math.IsNaN(v)
		}
	case KInt:
		switch v := value.(type) {
		case string:
			return int32ConverterFrom(v)
		case bool:
			if v {
				return int32(1)
			}
			return int32(0)
		case float64:
			return convertDoubleToInt32(v)
		}
	}
	throw(invalidCast(src, dest))
	return nil
}

// convertToString is TypeDescriptor.GetConverter(value.GetType()).ConvertTo(value, string).
func convertToString(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case bool:
		if v {
			return "True"
		}
		return "False"
	case int32:
		return strconv.FormatInt(int64(v), 10)
	case float64:
		return jsonx.FormatDouble(v)
	case DateTime:
		return formatDateTimeConverter(v)
	case *Dict, *List:
		return "(Collection)"
	case *Obj:
		return v.T.Name
	}
	panic("yamlx: unknown value")
}

// boolConverterFrom is BooleanConverter.ConvertFrom: Trim, then bool.Parse.
func boolConverterFrom(s string) bool {
	t := domain.Trim(s)
	if b, ok := parseBoolNet(t); ok {
		return b
	}
	throw(dotnet.NewException("FormatException", s+" is not a valid value for Boolean."))
	return false
}

// parseBoolNet is bool.TryParse: "True"/"False" in any ASCII case, optionally surrounded by
// white space and NUL characters.
func parseBoolNet(s string) (bool, bool) {
	check := func(t string) (bool, bool) {
		if domain.EqualsIgnoreCase(t, "true") && len(t) == 4 {
			return true, true
		}
		if domain.EqualsIgnoreCase(t, "false") && len(t) == 5 {
			return false, true
		}
		return false, false
	}
	if b, ok := check(s); ok {
		return b, true
	}
	t := strings.TrimFunc(s, func(r rune) bool { return domain.IsWhiteSpace(r) || r == 0 })
	return check(t)
}

// int32ConverterFrom is Int32Converter.ConvertFrom(string).
func int32ConverterFrom(s string) int32 {
	t := domain.Trim(s)
	fail := func() { throw(argException("value", t+" is not a valid value for Int32.")) }
	if t == "" {
		fail()
	}
	if t[0] == '#' {
		v, ok := convertToInt32Radix16(t[1:])
		if !ok {
			fail()
		}
		return v
	}
	if len(t) >= 2 && (domain.EqualsIgnoreCase(t[:2], "0x") || domain.EqualsIgnoreCase(t[:2], "&h")) {
		v, ok := convertToInt32Radix16(t[2:])
		if !ok {
			fail()
		}
		return v
	}
	v, ok := dotnet.ParseInt32(t)
	if !ok {
		fail()
	}
	return v
}

// convertToInt32Radix16 is Convert.ToInt32(s, 16) (ParseNumbers.StringToInt, IsTight).
func convertToInt32Radix16(s string) (int32, bool) {
	if s == "" {
		return 0, false
	}
	i := 0
	if s[i] == '-' {
		return 0, false
	}
	if s[i] == '+' {
		i++
	}
	if i+1 < len(s) && s[i] == '0' && (s[i+1] == 'x' || s[i+1] == 'X') {
		i += 2
	}
	start := i
	var result uint32
	for i < len(s) {
		d, ok := radixDigit(s[i], 16)
		if !ok {
			break
		}
		if result > 0xffffffff/16 {
			return 0, false
		}
		tmp := result*16 + uint32(d)
		if tmp < result {
			return 0, false
		}
		result = tmp
		i++
	}
	if i == start || i < len(s) {
		return 0, false
	}
	return int32(result), true
}

func radixDigit(c byte, radix int) (int, bool) {
	var v int
	switch {
	case c >= '0' && c <= '9':
		v = int(c - '0')
	case c >= 'A' && c <= 'Z':
		v = int(c-'A') + 10
	case c >= 'a' && c <= 'z':
		v = int(c-'a') + 10
	default:
		return 0, false
	}
	return v, v < radix
}

// convertDoubleToInt32 is Convert.ToInt32(double).
func convertDoubleToInt32(v float64) int32 {
	if v >= -2147483648.5 && v < 2147483647.5 {
		r := int32(v)
		dif := v - float64(r)
		if dif > 0.5 || (dif == 0.5 && r&1 != 0) {
			r++
		} else if dif < -0.5 || (dif == -0.5 && r&1 != 0) {
			r--
		}
		return r
	}
	throw(dotnet.NewException("OverflowException", "Value was either too large or too small for an Int32."))
	return 0
}

// ---- ScalarNodeDeserializer helpers ----

var (
	reTrue  = mustRegex("^(true|y|yes|on)$")
	reFalse = mustRegex("^(false|n|no|off)$")
)

func mustRegex(p string) *netregex.Regex {
	r, err := netregex.Compile(p, regexp2.IgnoreCase, 0)
	if err != nil {
		panic(err)
	}
	return r
}

func parseYamlBool(v string) bool {
	if ok, _ := reTrue.IsMatch(v); ok {
		return true
	}
	if ok, _ := reFalse.IsMatch(v); ok {
		return false
	}
	throw(dotnet.NewException("FormatException", "The value \""+v+"\" is not a valid YAML Boolean"))
	return false
}

func indexOutOfRange() error {
	return dotnet.NewException("IndexOutOfRangeException", "Index was outside the bounds of the array.")
}

func overflow() error {
	return dotnet.NewException("OverflowException", "Arithmetic operation resulted in an overflow.")
}

func formatErr() error {
	return dotnet.NewException("FormatException", "The input string was not in a correct format.")
}

// parseYamlInt is ScalarNodeDeserializer.DeserializeIntegerHelper for Int32.
func parseYamlInt(value string) int32 {
	v := to16(value)
	at := func(i int) uint16 {
		if i >= len(v) {
			throw(indexOutOfRange())
		}
		return v[i]
	}
	i := 0
	neg := false
	var num uint64
	if at(0) == '-' {
		i++
		neg = true
	} else if v[0] == '+' {
		i++
	}
	if at(i) == '0' {
		radix := 0
		if i == len(v)-1 {
			radix = 10
			num = 0
		} else {
			i++
			switch at(i) {
			case 'b':
				radix = 2
				i++
			case 'x':
				radix = 16
				i++
			default:
				radix = 8
			}
		}
		var b []uint16
		for ; i < len(v); i++ {
			if v[i] != '_' {
				b = append(b, v[i])
			}
		}
		switch radix {
		case 2, 8:
			n, ok := convertToUInt64Radix(str16(b), radix)
			if !ok {
				throw(formatErr())
			}
			num = n
		case 16:
			n, ok := parseUInt64Hex(str16(b))
			if !ok {
				throw(formatErr())
			}
			num = n
		}
	} else {
		parts := strings.Split(str16(v[i:]), ":")
		num = 0
		for _, p := range parts {
			num *= 60
			n, ok := parseUInt64Integer(strings.ReplaceAll(p, "_", ""))
			if !ok {
				throw(formatErr())
			}
			num += n
		}
	}
	if !neg {
		if num > math.MaxInt32 {
			throw(overflow())
		}
		return int32(num)
	}
	var number int64
	switch {
	case num == 1<<63:
		number = math.MinInt64
	case num > math.MaxInt64: // checked((long)num) overflows
		throw(overflow())
	default:
		number = -int64(num)
	}
	if number < math.MinInt32 || number > math.MaxInt32 {
		throw(overflow())
	}
	return int32(number)
}

// convertToUInt64Radix is Convert.ToUInt64(s, 2 or 8) (ParseNumbers.StringToLong, IsTight |
// TreatAsUnsigned).
func convertToUInt64Radix(s string, radix int) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	i := 0
	if s[i] == '-' {
		return 0, false
	}
	if s[i] == '+' {
		i++
	}
	start := i
	var result uint64
	maxVal := uint64(math.MaxUint64) / uint64(radix)
	for i < len(s) {
		d, ok := radixDigit(s[i], radix)
		if !ok {
			break
		}
		if result > maxVal {
			return 0, false
		}
		tmp := result*uint64(radix) + uint64(d)
		if tmp < result {
			return 0, false
		}
		result = tmp
		i++
	}
	if i == start || i < len(s) {
		return 0, false
	}
	return result, true
}

func isNumWhite(c byte) bool { return c == ' ' || (c >= 0x09 && c <= 0x0D) }

// trailingOK: what is left after a number may only be white space (when allowed) and NULs.
func trailingOK(s string, i int, allowWhite bool) bool {
	for i < len(s) && allowWhite && isNumWhite(s[i]) {
		i++
	}
	for ; i < len(s); i++ {
		if s[i] != 0 {
			return false
		}
	}
	return true
}

// parseUInt64Hex is ulong.Parse(s, NumberStyles.HexNumber).
func parseUInt64Hex(s string) (uint64, bool) {
	i := 0
	for i < len(s) && isNumWhite(s[i]) {
		i++
	}
	start := i
	var n uint64
	for i < len(s) {
		d, ok := radixDigit(s[i], 16)
		if !ok || s[i] > 'f' {
			break
		}
		if n>>60 != 0 {
			return 0, false
		}
		n = n<<4 | uint64(d)
		i++
	}
	if i == start {
		return 0, false
	}
	return n, trailingOK(s, i, true)
}

// parseUInt64Integer is ulong.Parse(s, NumberStyles.Integer, InvariantCulture).
func parseUInt64Integer(s string) (uint64, bool) {
	i := 0
	for i < len(s) && isNumWhite(s[i]) {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		neg = s[i] == '-'
		i++
	}
	start := i
	var n uint64
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		d := uint64(s[i] - '0')
		if n > (math.MaxUint64-d)/10 {
			return 0, false
		}
		n = n*10 + d
		i++
	}
	if i == start {
		return 0, false
	}
	if neg && n != 0 {
		return 0, false
	}
	return n, trailingOK(s, i, true)
}

// parseYamlDouble is double.Parse(s, YamlFormatter.NumberFormat): NumberStyles.Float |
// AllowThousands with '_' as the group separator and ".inf" / "-.inf" / ".nan" symbols.
func parseYamlDouble(s string) (float64, bool) {
	i, j := 0, len(s)
	for i < j && isNumWhite(s[i]) {
		i++
	}
	for j > i && s[j-1] == 0 {
		j--
	}
	for j > i && isNumWhite(s[j-1]) {
		j--
	}
	if i < j {
		if f, ok := parseFloatBody(s[i:j]); ok {
			return f, true
		}
	}
	t := strings.TrimFunc(s, domain.IsWhiteSpace)
	switch {
	case domain.EqualsIgnoreCase(t, ".inf"):
		return math.Inf(1), true
	case domain.EqualsIgnoreCase(t, "-.inf"):
		return math.Inf(-1), true
	case domain.EqualsIgnoreCase(t, ".nan"):
		return math.NaN(), true
	case len(t) > 0 && t[0] == '+':
		r := t[1:]
		if domain.EqualsIgnoreCase(r, ".inf") {
			return math.Inf(1), true
		}
		if domain.EqualsIgnoreCase(r, ".nan") {
			return math.NaN(), true
		}
	case len(t) > 0 && t[0] == '-':
		if domain.EqualsIgnoreCase(t[1:], ".nan") {
			return math.NaN(), true
		}
	}
	return 0, false
}

func parseFloatBody(t string) (float64, bool) {
	var b strings.Builder
	k := 0
	if t[k] == '+' || t[k] == '-' {
		b.WriteByte(t[k])
		k++
	}
	digits := 0
	for k < len(t) {
		c := t[k]
		if c >= '0' && c <= '9' {
			b.WriteByte(c)
			digits++
			k++
		} else if c == '_' && digits > 0 {
			k++
		} else {
			break
		}
	}
	if k < len(t) && t[k] == '.' {
		b.WriteByte('.')
		k++
		for k < len(t) && t[k] >= '0' && t[k] <= '9' {
			b.WriteByte(t[k])
			digits++
			k++
		}
	}
	if digits == 0 {
		return 0, false
	}
	if k < len(t) && (t[k] == 'e' || t[k] == 'E') {
		e := k + 1
		if e < len(t) && (t[e] == '+' || t[e] == '-') {
			e++
		}
		st := e
		for e < len(t) && t[e] >= '0' && t[e] <= '9' {
			e++
		}
		if e > st {
			b.WriteString("e")
			b.WriteString(t[k+1 : e])
			k = e
		}
	}
	if k != len(t) {
		return 0, false
	}
	f, err := strconv.ParseFloat(b.String(), 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f, true
		}
		return 0, false
	}
	return f, true
}

// ---- DateTime (the !!timestamp tag) ----

const ticksPerSecond = 10_000_000

var epochTicks = int64(621355968000000000)

// parseDateTime is DateTime.Parse(s, InvariantCulture, DateTimeStyles.RoundtripKind).
func parseDateTime(s string) DateTime {
	t, err := dtparse.ParseDateTime(s, dtparse.RoundtripKind)
	if err != nil {
		throw(err)
	}
	return DateTime{Ticks: t.Ticks}
}

// formatDateTimeConverter is DateTimeConverter.ConvertTo(string) as YamlDotNet calls it:
// "" for DateTime.MinValue, "yyyy-MM-dd" at midnight, else the invariant "G" format.
func formatDateTimeConverter(d DateTime) string {
	if d.Ticks == 0 {
		return ""
	}
	sec := (d.Ticks - epochTicks) / ticksPerSecond
	if (d.Ticks-epochTicks)%ticksPerSecond < 0 {
		sec--
	}
	t := time.Unix(sec, 0).UTC()
	if d.Ticks%(24*3600*ticksPerSecond) == 0 {
		return t.Format("2006-01-02")
	}
	return t.Format("01/02/2006 15:04:05")
}
