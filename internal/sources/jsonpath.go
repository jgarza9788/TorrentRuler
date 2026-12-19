package sources

import (
	"github.com/jgarza9788/torrentruler/internal/dtparse"
	"strings"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

// JsonPathResolver: minimal dot-path traversal of a parsed JSON document, used to make the
// REST-history adapters' response shape configurable. Functions return a .NET exception where
// JsonElement would throw (GetString on a string that isn't valid UTF-16).

// getStringOf is JsonElement.GetString on a String element.
func getStringOf(e *jsonx.Element) (string, error) {
	if e.StrErr != "" {
		return "", dotnet.InvalidOperation(e.StrErr)
	}
	return e.Str, nil
}

// tryGetProperty is JsonElement.TryGetProperty: an exact (ordinal) name match; with duplicate
// names the last one wins.
func tryGetProperty(e *jsonx.Element, name string) (*jsonx.Element, bool) {
	if e == nil || e.Kind != jsonx.KindObject {
		return nil, false
	}
	for i := len(e.Members) - 1; i >= 0; i-- {
		m := e.Members[i]
		if m.NameErr == "" && m.Name == name {
			return m.Value, true
		}
	}
	return nil, false
}

func resolvePath(root *jsonx.Element, path string) *jsonx.Element {
	if path == "" {
		return root
	}
	cur := root
	for _, seg := range strings.Split(path, ".") {
		if seg == "" {
			continue
		}
		if cur.Kind != jsonx.KindObject {
			return nil
		}
		next, ok := tryGetProperty(cur, seg)
		if !ok {
			return nil
		}
		cur = next
	}
	return cur
}

// jpGetString reads a string (or number, as text) property; fieldName may list '|' fallbacks.
func jpGetString(e *jsonx.Element, fieldName *string) (*string, error) {
	if fieldName != nil && strings.Contains(*fieldName, "|") {
		for _, alt := range strings.Split(*fieldName, "|") {
			alt = domain.Trim(alt)
			if alt == "" {
				continue
			}
			found, err := jpGetString(e, &alt)
			if err != nil {
				return nil, err
			}
			if found != nil && *found != "" {
				return found, nil
			}
		}
		return nil, nil
	}
	if fieldName == nil || *fieldName == "" || e.Kind != jsonx.KindObject {
		return nil, nil
	}
	v, ok := tryGetProperty(e, *fieldName)
	if !ok {
		return nil, nil
	}
	switch v.Kind {
	case jsonx.KindString:
		s, err := getStringOf(v)
		if err != nil {
			return nil, err
		}
		return &s, nil
	case jsonx.KindNumber:
		s := v.Raw
		return &s, nil
	}
	return nil, nil
}

// memberName is JsonProperty.Name.
func memberName(m jsonx.Member) (string, error) {
	if m.NameErr != "" {
		return "", dotnet.InvalidOperation(m.NameErr)
	}
	return m.Name, nil
}

// findString: depth-first search for the first non-empty string property named fieldName
// (case-insensitive), the element's own properties first.
func findString(e *jsonx.Element, fieldName string) (*string, error) {
	switch e.Kind {
	case jsonx.KindObject:
		for _, m := range e.Members {
			name, err := memberName(m)
			if err != nil {
				return nil, err
			}
			if domain.EqualsIgnoreCase(name, fieldName) && m.Value.Kind == jsonx.KindString {
				s, err := getStringOf(m.Value)
				if err != nil {
					return nil, err
				}
				if s != "" {
					return &s, nil
				}
			}
		}
		for _, m := range e.Members {
			if s, err := findString(m.Value, fieldName); err != nil || s != nil {
				return s, err
			}
		}
	case jsonx.KindArray:
		for _, it := range e.Items {
			if s, err := findString(it, fieldName); err != nil || s != nil {
				return s, err
			}
		}
	}
	return nil, nil
}

// findElement: the first non-null property named fieldName (case-insensitive), own properties first.
func findElement(e *jsonx.Element, fieldName string) (*jsonx.Element, error) {
	switch e.Kind {
	case jsonx.KindObject:
		for _, m := range e.Members {
			name, err := memberName(m)
			if err != nil {
				return nil, err
			}
			if domain.EqualsIgnoreCase(name, fieldName) && m.Value.Kind != jsonx.KindNull && m.Value.Kind != jsonx.KindUndefined {
				return m.Value, nil
			}
		}
		for _, m := range e.Members {
			if v, err := findElement(m.Value, fieldName); err != nil || v != nil {
				return v, err
			}
		}
	case jsonx.KindArray:
		for _, it := range e.Items {
			if v, err := findElement(it, fieldName); err != nil || v != nil {
				return v, err
			}
		}
	}
	return nil, nil
}

// toCommaList: names as one comma-separated string, from an array of strings, an array of
// {"Name": …} objects, or a string; nil when there is nothing in it.
func toCommaList(v *jsonx.Element) (*string, error) {
	if v == nil {
		return nil, nil
	}
	var names []*string
	switch v.Kind {
	case jsonx.KindArray:
		for _, it := range v.Items {
			switch it.Kind {
			case jsonx.KindString:
				s, err := getStringOf(it)
				if err != nil {
					return nil, err
				}
				names = append(names, &s)
			case jsonx.KindObject:
				n := "Name"
				s, err := jpGetString(it, &n)
				if err != nil {
					return nil, err
				}
				names = append(names, s)
			default:
				names = append(names, nil)
			}
		}
	case jsonx.KindString:
		s, err := getStringOf(v)
		if err != nil {
			return nil, err
		}
		names = append(names, &s)
	}
	var list []string
	for _, n := range names {
		if n != nil && !domain.IsNullOrWhiteSpace(*n) {
			list = append(list, domain.Trim(*n))
		}
	}
	if len(list) == 0 {
		return nil, nil
	}
	s := strings.Join(list, ",")
	return &s, nil
}

// toDouble: a JSON number, or a string holding one (invariant culture, NumberStyles.Float).
func toDouble(v *jsonx.Element) (*float64, error) {
	if v == nil {
		return nil, nil
	}
	switch v.Kind {
	case jsonx.KindNumber:
		f, _ := jsonx.ParseDoubleToken(v.Raw)
		return &f, nil
	case jsonx.KindString:
		s, err := getStringOf(v)
		if err != nil {
			return nil, err
		}
		if f, ok := dotnet.ParseDouble(s, false); ok {
			return &f, nil
		}
	}
	return nil, nil
}

// jpGetDouble reads a number (or a string holding one, current-culture parsing) property.
func jpGetDouble(e *jsonx.Element, fieldName *string) (*float64, error) {
	if fieldName == nil || *fieldName == "" || e.Kind != jsonx.KindObject {
		return nil, nil
	}
	v, ok := tryGetProperty(e, *fieldName)
	if !ok {
		return nil, nil
	}
	switch v.Kind {
	case jsonx.KindNumber:
		f, _ := jsonx.ParseDoubleToken(v.Raw)
		return &f, nil
	case jsonx.KindString:
		s, err := getStringOf(v)
		if err != nil {
			return nil, err
		}
		if f, ok := dotnet.ParseDouble(s, true); ok {
			return &f, nil
		}
	}
	return nil, nil
}

// jpGetUnixSeconds reads epoch seconds, or an ISO-8601 timestamp.
func jpGetUnixSeconds(e *jsonx.Element, fieldName *string) (*time.Time, error) {
	v, err := jpGetDouble(e, fieldName)
	if err != nil {
		return nil, err
	}
	if v != nil && *v > 0 {
		t, err := dotnet.FromUnixTimeSeconds(dotnet.SaturatingInt64(*v))
		if err != nil {
			return nil, err
		}
		return &t, nil
	}
	s, err := jpGetString(e, fieldName)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, nil
	}
	if o, ok := dtparse.TryParseOffset(*s, dtparse.AssumeUniversal); ok {
		t := o.Time()
		return &t, nil
	}
	return nil, nil
}
