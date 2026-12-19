package configport

import (
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

// Reading with JsonSerializer's default options: property names matched case-sensitively,
// unknown properties skipped, the last of duplicate properties winning, no comments or trailing
// commas, numbers only from JSON numbers, and C# `required` properties enforced.

type jprop struct {
	name     string
	required bool
	read     func(d *jsonx.Dec) error
}

func jstr(dst **string) func(*jsonx.Dec) error {
	return func(d *jsonx.Dec) error {
		v, err := d.ReadString()
		if err != nil {
			return err
		}
		*dst = v
		return nil
	}
}

func jbool(dst *bool) func(*jsonx.Dec) error {
	return func(d *jsonx.Dec) error {
		v, err := d.ReadBool()
		if err != nil {
			return err
		}
		*dst = v
		return nil
	}
}

func jint(dst *int32) func(*jsonx.Dec) error {
	return func(d *jsonx.Dec) error {
		v, err := d.ReadInt(32, "System.Int32")
		if err != nil {
			return err
		}
		*dst = int32(v)
		return nil
	}
}

// readObject reads a class-typed value whose first token is current; isNull reports a JSON null.
func readObject(d *jsonx.Dec, typeName string, props []jprop) (isNull bool, err error) {
	switch d.Tok() {
	case jsonx.TokNull:
		return true, nil
	case jsonx.TokStartObject:
	default:
		return false, d.CannotConvert(typeName)
	}
	seen := make([]bool, len(props))
	for {
		if err := d.Next(); err != nil {
			return false, err
		}
		if d.Tok() == jsonx.TokEndObject {
			break
		}
		name := d.R.String()
		idx := -1
		for i, p := range props {
			if p.name == name {
				idx = i
				break
			}
		}
		d.PushProp(name)
		if err := d.Next(); err != nil {
			return false, err
		}
		if idx < 0 {
			if err := d.Skip(); err != nil {
				return false, err
			}
		} else {
			if err := props[idx].read(d); err != nil {
				return false, err
			}
			seen[idx] = true
		}
		d.Pop()
	}
	var missing []string
	for i, p := range props {
		if p.required && !seen[i] {
			missing = append(missing, p.name)
		}
	}
	if len(missing) > 0 {
		s := ""
		for i, m := range missing {
			if i > 0 {
				s += ", "
			}
			s += "'" + m + "'"
		}
		return false, jsonx.FailBare("JSON deserialization for type '" + typeName + "' was missing required properties including: " + s + ".")
	}
	return false, nil
}

func listTypeName(elem string) string {
	return "System.Collections.Generic.List`1[" + ns + elem + "]"
}

// readList reads a List<T> property: nil for a JSON null.
func readList[T any](d *jsonx.Dec, elem string, item func(d *jsonx.Dec) (*T, error)) ([]*T, error) {
	switch d.Tok() {
	case jsonx.TokNull:
		return nil, nil
	case jsonx.TokStartArray:
	default:
		return nil, d.CannotConvert(listTypeName(elem))
	}
	out := []*T{}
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

func readInstance(d *jsonx.Dec) (*InstanceDto, error) {
	x := newInstanceDto()
	null, err := readObject(d, ns+"InstanceDto", []jprop{
		{"Name", true, jstr(&x.Name)}, {"SourceType", true, jstr(&x.SourceType)}, {"BaseUrl", true, jstr(&x.BaseUrl)},
		{"Enabled", false, jbool(&x.Enabled)}, {"TimeoutSeconds", false, jint(&x.TimeoutSeconds)},
		{"VerifySsl", false, jbool(&x.VerifySsl)}, {"ExtraConfigJson", false, jstr(&x.ExtraConfigJson)},
	})
	if err != nil || null {
		return nil, err
	}
	return x, nil
}

func readStorage(d *jsonx.Dec) (*StoragePathDto, error) {
	x := newStoragePathDto()
	null, err := readObject(d, ns+"StoragePathDto", []jprop{
		{"Name", true, jstr(&x.Name)}, {"Path", true, jstr(&x.Path)}, {"Enabled", false, jbool(&x.Enabled)},
		{"FolderSizeScanIntervalMinutes", false, jint(&x.FolderSizeScanIntervalMinutes)},
	})
	if err != nil || null {
		return nil, err
	}
	return x, nil
}

func readRule(d *jsonx.Dec) (*RuleDto, error) {
	x := newRuleDto()
	null, err := readObject(d, ns+"RuleDto", []jprop{
		{"Name", true, jstr(&x.Name)}, {"Description", false, jstr(&x.Description)}, {"Enabled", false, jbool(&x.Enabled)},
		{"Priority", false, jint(&x.Priority)}, {"StopOnMatch", false, jbool(&x.StopOnMatch)}, {"DryRun", false, jbool(&x.DryRun)},
		{"CronExpression", true, jstr(&x.CronExpression)}, {"TimeZoneId", false, jstr(&x.TimeZoneId)},
		{"ConditionTreeJson", true, jstr(&x.ConditionTreeJson)}, {"AdvancedSql", false, jstr(&x.AdvancedSql)},
		{"AdvancedSqlWhere", false, jstr(&x.AdvancedSqlWhere)}, {"UseAdvancedSql", false, jbool(&x.UseAdvancedSql)},
		{"ActionsJson", true, jstr(&x.ActionsJson)}, {"TargetInstanceIdsJson", true, jstr(&x.TargetInstanceIdsJson)},
	})
	if err != nil || null {
		return nil, err
	}
	return x, nil
}

func readSettings(d *jsonx.Dec) (*AppSettingsDto, error) {
	x := newAppSettingsDto()
	null, err := readObject(d, ns+"AppSettingsDto", []jprop{
		{"ParallelismLevel", false, jstr(&x.ParallelismLevel)}, {"GlobalDryRun", false, jbool(&x.GlobalDryRun)},
		{"GlobalKillSwitch", false, jbool(&x.GlobalKillSwitch)}, {"Theme", false, jstr(&x.Theme)},
		{"LogLevel", false, jstr(&x.LogLevel)}, {"TimeZoneId", false, jstr(&x.TimeZoneId)},
	})
	if err != nil || null {
		return nil, err
	}
	return x, nil
}

// decodeJSON runs JsonSerializer.Deserialize<T>(content): the root value or nil for "null".
func decodeJSON[T any](content string, read func(d *jsonx.Dec) (*T, error)) (*T, error) {
	d := jsonx.NewDec([]byte(content))
	if err := d.Begin(); err != nil {
		return nil, err
	}
	v, err := read(d)
	if err != nil {
		return nil, err
	}
	if err := d.End(); err != nil {
		return nil, err
	}
	return v, nil
}

func readConfigJSON(d *jsonx.Dec) (*ConfigExportDto, error) {
	x := newConfigExportDto()
	null, err := readObject(d, ns+"ConfigExportDto", []jprop{
		{"Instances", false, func(d *jsonx.Dec) (err error) { x.Instances, err = readList(d, "InstanceDto", readInstance); return }},
		{"StoragePaths", false, func(d *jsonx.Dec) (err error) {
			x.StoragePaths, err = readList(d, "StoragePathDto", readStorage)
			return
		}},
		{"AppSettings", false, func(d *jsonx.Dec) (err error) { x.AppSettings, err = readSettings(d); return }},
	})
	if err != nil || null {
		return nil, err
	}
	return x, nil
}

func readRulesJSON(d *jsonx.Dec) (*RulesExportDto, error) {
	x := newRulesExportDto()
	null, err := readObject(d, ns+"RulesExportDto", []jprop{
		{"Rules", false, func(d *jsonx.Dec) (err error) { x.Rules, err = readList(d, "RuleDto", readRule); return }},
	})
	if err != nil || null {
		return nil, err
	}
	return x, nil
}
