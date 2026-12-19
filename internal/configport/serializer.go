package configport

import (
	"strconv"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/yamlx"
)

// Format is ConfigFormat.
type Format int

const (
	JSON Format = iota
	YAML
)

// String is Enum.ToString().
func (f Format) String() string {
	switch f {
	case JSON:
		return "Json"
	case YAML:
		return "Yaml"
	}
	return strconv.Itoa(int(f))
}

func formatOutOfRange() error {
	return dotnet.NewException("ArgumentOutOfRangeException", "Specified argument was out of the range of valid values. (Parameter 'format')")
}

// DeserializeConfig is ConfigSerializer.Deserialize<ConfigExportDto>.
func DeserializeConfig(content string, f Format) (*ConfigExportDto, error) {
	switch f {
	case JSON:
		v, err := decodeJSON(content, readConfigJSON)
		if err != nil {
			return nil, err
		}
		if v == nil {
			return nil, dotnet.InvalidOperation("Empty or invalid JSON content.")
		}
		return v, nil
	case YAML:
		r, err := yamlx.Deserialize(content, yConfig)
		if err != nil {
			return nil, err
		}
		if r == nil {
			return nil, dotnet.InvalidOperation("Empty or invalid YAML content.")
		}
		return configFromObj(r.(*yamlx.Obj)), nil
	}
	return nil, formatOutOfRange()
}

// DeserializeRules is ConfigSerializer.Deserialize<RulesExportDto>.
func DeserializeRules(content string, f Format) (*RulesExportDto, error) {
	switch f {
	case JSON:
		v, err := decodeJSON(content, readRulesJSON)
		if err != nil {
			return nil, err
		}
		if v == nil {
			return nil, dotnet.InvalidOperation("Empty or invalid JSON content.")
		}
		return v, nil
	case YAML:
		r, err := yamlx.Deserialize(content, yRules)
		if err != nil {
			return nil, err
		}
		if r == nil {
			return nil, dotnet.InvalidOperation("Empty or invalid YAML content.")
		}
		return rulesFromObj(r.(*yamlx.Obj)), nil
	}
	return nil, formatOutOfRange()
}
