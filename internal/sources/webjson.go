package sources

import (
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

// Decoding of the adapters' response DTOs the way ReadFromJsonAsync<T> does with
// JsonSerializerDefaults.Web: property names matched case-insensitively, numbers also read from
// JSON strings, unknown properties skipped, the last of duplicate properties winning, and a JSON
// null assigned as-is to reference-typed properties.

const adaptersNS = "TorrentRuler.Sources.Adapters."

func listType(elem string) string { return "System.Collections.Generic.List`1[" + elem + "]" }

type prop struct {
	name string
	read func(d *jsonx.Dec) error
}

// readObject reads a class-typed value whose first token is current. isNull reports a JSON null.
func readObject(d *jsonx.Dec, typeName string, props []prop) (isNull bool, err error) {
	switch d.Tok() {
	case jsonx.TokNull:
		return true, nil
	case jsonx.TokStartObject:
	default:
		return false, d.CannotConvert(typeName)
	}
	for {
		if err := d.Next(); err != nil {
			return false, err
		}
		if d.Tok() == jsonx.TokEndObject {
			return false, nil
		}
		name := d.R.String()
		var handler func(*jsonx.Dec) error
		for _, p := range props {
			if domain.EqualsIgnoreCase(p.name, name) {
				handler = p.read
				break
			}
		}
		d.PushProp(name)
		if err := d.Next(); err != nil {
			return false, err
		}
		if handler == nil {
			if err := d.Skip(); err != nil {
				return false, err
			}
		} else if err := handler(d); err != nil {
			return false, err
		}
		d.Pop()
	}
}

// readList reads a List<T> whose first token is current; nil for a JSON null.
func readList[T any](d *jsonx.Dec, elemType string, item func(d *jsonx.Dec) (T, error)) ([]T, error) {
	switch d.Tok() {
	case jsonx.TokNull:
		return nil, nil
	case jsonx.TokStartArray:
	default:
		return nil, d.CannotConvert(listType(elemType))
	}
	out := []T{}
	for i := 0; ; i++ {
		d.PushIndex(i)
		if err := d.Next(); err != nil {
			return nil, err
		}
		if d.Tok() == jsonx.TokEndArray {
			d.Pop()
			return out, nil
		}
		v, err := item(d)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		d.Pop()
	}
}

// decodeRoot runs a reader over a whole payload (ReadFromJsonAsync).
func decodeRoot(data []byte, read func(d *jsonx.Dec) error) error {
	d := jsonx.NewDec(data)
	if err := d.Begin(); err != nil {
		return err
	}
	if err := read(d); err != nil {
		return err
	}
	return d.End()
}

func strField(dst **string) func(*jsonx.Dec) error {
	return func(d *jsonx.Dec) error {
		v, err := d.ReadString()
		if err != nil {
			return err
		}
		*dst = v
		return nil
	}
}

func readIntToken(d *jsonx.Dec, bits int, typeName string) (int64, error) {
	switch d.Tok() {
	case jsonx.TokNumber:
		if v, ok := jsonx.ParseIntToken(d.R.RawValue(), bits); ok {
			return v, nil
		}
	case jsonx.TokString:
		if d.R.StringErr() == "" {
			if v, ok := jsonx.ParseIntString(d.R.String(), bits); ok {
				return v, nil
			}
		}
	}
	return 0, d.CannotConvert(typeName)
}

func int64Field(dst *int64) func(*jsonx.Dec) error {
	return func(d *jsonx.Dec) error {
		v, err := readIntToken(d, 64, "System.Int64")
		*dst = v
		return err
	}
}

func int64PField(dst **int64) func(*jsonx.Dec) error {
	return func(d *jsonx.Dec) error {
		if d.Tok() == jsonx.TokNull {
			*dst = nil
			return nil
		}
		v, err := readIntToken(d, 64, "System.Nullable`1[System.Int64]")
		if err != nil {
			return err
		}
		*dst = &v
		return nil
	}
}

func int32PField(dst **int) func(*jsonx.Dec) error {
	return func(d *jsonx.Dec) error {
		if d.Tok() == jsonx.TokNull {
			*dst = nil
			return nil
		}
		v, err := readIntToken(d, 32, "System.Nullable`1[System.Int32]")
		if err != nil {
			return err
		}
		i := int(v)
		*dst = &i
		return nil
	}
}

func readDoubleToken(d *jsonx.Dec, typeName string) (float64, error) {
	switch d.Tok() {
	case jsonx.TokNumber:
		if v, ok := jsonx.ParseDoubleToken(d.R.RawValue()); ok {
			return v, nil
		}
	case jsonx.TokString:
		if d.R.StringErr() == "" {
			if v, ok := jsonx.ParseDoubleString(d.R.String()); ok {
				return v, nil
			}
		}
	}
	return 0, d.CannotConvert(typeName)
}

func doubleField(dst *float64) func(*jsonx.Dec) error {
	return func(d *jsonx.Dec) error {
		v, err := readDoubleToken(d, "System.Double")
		*dst = v
		return err
	}
}

func doublePField(dst **float64) func(*jsonx.Dec) error {
	return func(d *jsonx.Dec) error {
		if d.Tok() == jsonx.TokNull {
			*dst = nil
			return nil
		}
		v, err := readDoubleToken(d, "System.Nullable`1[System.Double]")
		if err != nil {
			return err
		}
		*dst = &v
		return nil
	}
}

func boolField(dst *bool) func(*jsonx.Dec) error {
	return func(d *jsonx.Dec) error {
		v, err := d.ReadBool()
		*dst = v
		return err
	}
}

func dtoPField(dst **time.Time) func(*jsonx.Dec) error {
	return func(d *jsonx.Dec) error {
		switch d.Tok() {
		case jsonx.TokNull:
			*dst = nil
			return nil
		case jsonx.TokString:
			if d.R.StringErr() == "" {
				if t, ok := dotnet.ParseJSONDateTimeOffset(d.R.String()); ok {
					*dst = &t
					return nil
				}
			}
		}
		return d.CannotConvert("System.Nullable`1[System.DateTimeOffset]")
	}
}

func strListField(dst *[]*string) func(*jsonx.Dec) error {
	return func(d *jsonx.Dec) error {
		v, err := readList(d, "System.String", func(d *jsonx.Dec) (*string, error) { return d.ReadString() })
		*dst = v
		return err
	}
}
