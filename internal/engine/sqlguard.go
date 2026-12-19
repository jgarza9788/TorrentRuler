package engine

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/jgarza9788/torrentruler/internal/third_party/regexp2"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/netregex"
)

var (
	forbiddenKeyword        = netregex.MustCompile(`\b(ATTACH|DETACH|PRAGMA|VACUUM|INSERT|UPDATE|DELETE|DROP|ALTER|CREATE|REINDEX)\b|\b(REPLACE)\s+INTO\b`, regexp2.IgnoreCase)
	allowedStart            = netregex.MustCompile(`^(SELECT|WITH)\b`, regexp2.IgnoreCase)
	allowedStartWithExplain = netregex.MustCompile(`^(SELECT|WITH|EXPLAIN)\b`, regexp2.IgnoreCase)
)

// u16 converts to UTF-16 code units (C# string indexing).
func u16(s string) []uint16 { return utf16.Encode([]rune(s)) }

// s16 converts UTF-16 code units back to a string.
func s16(u []uint16) string { return string(utf16.Decode(u)) }

func isWhite16(c uint16) bool {
	if c >= 0xD800 && c <= 0xDFFF {
		return false
	}
	return domain.IsWhiteSpace(rune(c))
}

// SqlGuardCheck returns "" when sql is acceptable, otherwise a message for the author.
func SqlGuardCheck(sql string, allowExplain bool) string {
	if domain.IsNullOrWhiteSpace(sql) {
		return "SQL cannot be empty."
	}
	code := domain.Trim(maskLiteralsAndComments(sql))
	if strings.HasSuffix(code, ";") {
		code = domain.TrimEnd(code[:len(code)-1])
	}
	if code == "" {
		return "SQL cannot be empty."
	}
	if strings.Contains(code, ";") {
		return "Only a single statement is allowed."
	}
	re := allowedStart
	if allowExplain {
		re = allowedStartWithExplain
	}
	if ok, _ := re.IsMatch(code); !ok {
		return "Only SELECT or WITH … SELECT queries are allowed."
	}
	if g, _ := forbiddenKeyword.Match(code); g != nil {
		kw := g[2].Value
		if g[1].Success {
			kw = g[1].Value
		}
		return "'" + domain.UpperInvariant(kw) + "' is not allowed."
	}
	return ""
}

// StripTrailingSemicolon removes the statement-ending ';' (even one followed only by a
// comment) and trims.
func StripTrailingSemicolon(sql string) string {
	masked := u16(maskLiteralsAndComments(sql))
	last := len(masked) - 1
	for last >= 0 && isWhite16(masked[last]) {
		last--
	}
	if last >= 0 && masked[last] == ';' {
		u := u16(sql)
		u = append(u[:last:last], u[last+1:]...)
		return domain.Trim(s16(u))
	}
	return domain.Trim(sql)
}

func indexOf16(s []uint16, c uint16, from int) int {
	for i := from; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

// maskLiteralsAndComments replaces string literals, quoted identifiers and comments with
// spaces of the same (UTF-16) length.
func maskLiteralsAndComments(sql string) string {
	s := u16(sql)
	out := append([]uint16(nil), s...)
	n := len(s)
	for i := 0; i < n; {
		c := s[i]
		var end int
		switch {
		case c == '\'':
			end = i + 1
			for end < n {
				if s[end] == '\'' {
					if end+1 < n && s[end+1] == '\'' {
						end += 2
						continue
					}
					end++
					break
				}
				end++
			}
		case c == '"' || c == '[' || c == '`':
			cl := c
			if c == '[' {
				cl = ']'
			}
			end = indexOf16(s, cl, i+1)
			if end < 0 {
				end = n
			} else {
				end++
			}
		case c == '-' && i+1 < n && s[i+1] == '-':
			end = indexOf16(s, '\n', i)
			if end < 0 {
				end = n
			}
		case c == '/' && i+1 < n && s[i+1] == '*':
			end = -1
			for k := i + 2; k+1 < n; k++ {
				if s[k] == '*' && s[k+1] == '/' {
					end = k
					break
				}
			}
			if end < 0 {
				end = n
			} else {
				end += 2
			}
		default:
			i++
			continue
		}
		for k := i; k < end; k++ {
			out[k] = ' '
		}
		i = end
	}
	return s16(out)
}

// ---- SourceFieldExpander ----

func isLetter16(c uint16) bool {
	if c >= 0xD800 && c <= 0xDFFF {
		return false
	}
	return unicode.IsLetter(rune(c))
}

func isLetterOrDigit16(c uint16) bool {
	if c >= 0xD800 && c <= 0xDFFF {
		return false
	}
	return unicode.IsLetter(rune(c)) || unicode.IsDigit(rune(c))
}

func isIdentStart(c uint16) bool   { return isLetter16(c) || c == '_' }
func isSegmentStart(c uint16) bool { return isIdentStart(c) || c == '*' }

func sqlLiteral(v string) string { return "'" + strings.ReplaceAll(v, "'", "''") + "'" }

// ExpandFieldKeys rewrites <type>.<instance>.<field> keys in author SQL.
func ExpandFieldKeys(rawSQL string, res *FieldResolutionContext) (string, bool, error) {
	s := u16(rawSQL)
	n := len(s)
	out := make([]uint16, 0, n+64)
	expanded := false
	counter := 0
	appendRange := func(a, b int) { out = append(out, s[a:b]...) }
	for i := 0; i < n; {
		c := s[i]
		if c == '\'' {
			start := i
			i++
			for i < n {
				if s[i] == '\'' {
					if i+1 < n && s[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			appendRange(start, i)
			continue
		}
		if c == '"' || c == '[' {
			cl := uint16('"')
			if c == '[' {
				cl = ']'
			}
			start := i
			i++
			for i < n && s[i] != cl {
				i++
			}
			if i < n {
				i++
			}
			appendRange(start, i)
			continue
		}
		if c == '-' && i+1 < n && s[i+1] == '-' {
			start := i
			for i < n && s[i] != '\n' {
				i++
			}
			appendRange(start, i)
			continue
		}
		if c == '/' && i+1 < n && s[i+1] == '*' {
			start := i
			i += 2
			for i < n && !(s[i] == '*' && i+1 < n && s[i+1] == '/') {
				i++
			}
			if i < n {
				i += 2
			}
			appendRange(start, i)
			continue
		}
		if isIdentStart(c) {
			start := i
			segs := []string{readSegment(s, &i)}
			for i+1 < n && s[i] == '.' && isSegmentStart(s[i+1]) {
				i++
				segs = append(segs, readSegment(s, &i))
			}
			raw := s16(s[start:i])
			if _, ok := CatalogType(segs[0]); ok && len(segs) == 3 {
				e, err := expandKey(FieldKey{segs[0], segs[1], segs[2]}, raw, res, &counter)
				if err != nil {
					return "", false, err
				}
				out = append(out, u16(e)...)
				expanded = true
			} else {
				out = append(out, s[start:i]...)
			}
			continue
		}
		out = append(out, c)
		i++
	}
	return s16(out), expanded, nil
}

func readSegment(s []uint16, i *int) string {
	if s[*i] == '*' {
		*i++
		return domain.Wildcard
	}
	start := *i
	for *i < len(s) && (isLetterOrDigit16(s[*i]) || s[*i] == '_' || s[*i] == '-') {
		*i++
	}
	return s16(s[start:*i])
}

func expandKey(key FieldKey, raw string, res *FieldResolutionContext, counter *int) (string, error) {
	typ, _ := CatalogType(key.Type)
	fd, ok := typ.Fields.Get(key.Field)
	if !ok {
		return "", compileErr("Unknown field '" + key.Field + "' for source type '" + key.Type + "' in '" + raw + "'. Available: " + strings.Join(typ.Fields.SortedKeys(), ", ") + ".")
	}
	if err := validateInstanceInSQL(key, raw, res); err != nil {
		return "", err
	}
	alias := "x" + itoa(*counter)
	*counter++
	switch typ.Correlation {
	case CorrelationStandalone:
		if key.IsWildcardInstance() {
			return "", compileErr("'" + raw + "' must name one storage path in SQL mode; write your own EXISTS over the " + typ.TableName + " table to check any of them.")
		}
		expr, err := fd.ResolveRow(typ.TableName)
		if err != nil {
			return "", err
		}
		return "(SELECT " + expr + " FROM " + typ.TableName + " WHERE instance = " + sqlLiteral(key.Instance) + ")", nil
	case CorrelationAnchor:
		expr, err := fd.ResolveRow(anchorAlias)
		if err != nil {
			return "", err
		}
		if key.IsWildcardInstance() {
			return "(" + expr + ")", nil
		}
		return "(CASE WHEN " + anchorAlias + ".instance = " + sqlLiteral(key.Instance) + " THEN " + expr + " END)", nil
	}
	if !fd.IsAggregate() {
		var aggs []string
		for _, f := range typ.Fields.Values() {
			if f.IsAggregate() {
				aggs = append(aggs, f.Key)
			}
		}
		return "", compileErr("'" + raw + "' is a per-row field and has no single value for a torrent. In SQL mode use an aggregate " +
			"(" + strings.Join(aggs, ", ") + "), " +
			"or write your own EXISTS over the " + typ.TableName + " table.")
	}
	where := []string{alias + ".path_key = " + anchorAlias + ".path_key"}
	if !key.IsWildcardInstance() {
		where = append(where, alias+".instance = "+sqlLiteral(key.Instance))
	}
	if fd.KindFilter != "" {
		where = append(where, alias+".kind = "+sqlLiteral(fd.KindFilter))
	}
	aggExpr, err := fd.ResolveAggregate(alias)
	if err != nil {
		return "", err
	}
	inner := "(SELECT " + aggExpr + " FROM " + typ.TableName + " " + alias + " WHERE " + strings.Join(where, " AND ") + ")"
	if fd.AggregateWrapper != "" {
		return strings.ReplaceAll(fd.AggregateWrapper, "{inner}", inner), nil
	}
	return inner, nil
}

func validateInstanceInSQL(key FieldKey, raw string, res *FieldResolutionContext) error {
	if key.IsWildcardInstance() || !res.ValidatesInstances {
		return nil
	}
	configured := res.NamesFor(key.Type)
	for _, n := range configured {
		if domain.EqualsIgnoreCase(n, key.Instance) {
			return nil
		}
	}
	if actual, ok := res.TypeOf(key.Instance); ok {
		return compileErr("'" + key.Instance + "' in '" + raw + "' is a " + actual + " instance, not a " + key.Type + " instance.")
	}
	known := "(none configured)"
	if len(configured) > 0 {
		known = strings.Join(configured, ", ")
	}
	return compileErr("No " + key.Type + " instance named '" + key.Instance + "' in '" + raw + "'. Configured: " + known + ".")
}

func itoa(i int) string { return strconv.Itoa(i) }
