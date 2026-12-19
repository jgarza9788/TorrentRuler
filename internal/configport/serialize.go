package configport

import (
	"strconv"

	"github.com/jgarza9788/torrentruler/internal/jsonx"
	"github.com/jgarza9788/torrentruler/internal/yamlx"
)

// ---- YAML (YamlDotNet Serializer, PascalCase naming, default settings) ----

type yamlOut struct{ e yamlx.Emitter }

func (y *yamlOut) key(name string) {
	y.e.Emit(yamlx.EmitEvent{Kind: yamlx.EScalar, Value: name, Style: yamlx.StyleAny})
}

func (y *yamlOut) str(p *string) {
	if p == nil {
		y.null()
		return
	}
	y.e.Emit(yamlx.EmitEvent{Kind: yamlx.EScalar, Value: *p, Style: yamlx.StyleAny})
}

func (y *yamlOut) null() {
	y.e.Emit(yamlx.EmitEvent{Kind: yamlx.EScalar, Value: "", NullTag: true, Style: yamlx.StylePlain})
}

func (y *yamlOut) boolean(b bool) {
	y.e.Emit(yamlx.EmitEvent{Kind: yamlx.EScalar, Value: strconv.FormatBool(b), Style: yamlx.StylePlain})
}

func (y *yamlOut) integer(n int32) {
	y.e.Emit(yamlx.EmitEvent{Kind: yamlx.EScalar, Value: strconv.Itoa(int(n)), Style: yamlx.StylePlain})
}

func (y *yamlOut) startMap() { y.e.Emit(yamlx.EmitEvent{Kind: yamlx.EMappingStart}) }
func (y *yamlOut) endMap()   { y.e.Emit(yamlx.EmitEvent{Kind: yamlx.EMappingEnd}) }
func (y *yamlOut) startSeq() { y.e.Emit(yamlx.EmitEvent{Kind: yamlx.ESequenceStart}) }
func (y *yamlOut) endSeq()   { y.e.Emit(yamlx.EmitEvent{Kind: yamlx.ESequenceEnd}) }

func (y *yamlOut) document(body func()) string {
	y.e.Emit(yamlx.EmitEvent{Kind: yamlx.EStreamStart})
	y.e.Emit(yamlx.EmitEvent{Kind: yamlx.EDocumentStart})
	body()
	y.e.Emit(yamlx.EmitEvent{Kind: yamlx.EDocumentEnd})
	y.e.Emit(yamlx.EmitEvent{Kind: yamlx.EStreamEnd})
	return y.e.String()
}

func seqYAML[T any](y *yamlOut, items []*T, item func(*T)) {
	if items == nil {
		y.null()
		return
	}
	y.startSeq()
	for _, it := range items {
		if it == nil {
			y.null()
		} else {
			item(it)
		}
	}
	y.endSeq()
}

func (y *yamlOut) instance(x *InstanceDto) {
	y.startMap()
	y.key("Name")
	y.str(x.Name)
	y.key("SourceType")
	y.str(x.SourceType)
	y.key("BaseUrl")
	y.str(x.BaseUrl)
	y.key("Enabled")
	y.boolean(x.Enabled)
	y.key("TimeoutSeconds")
	y.integer(x.TimeoutSeconds)
	y.key("VerifySsl")
	y.boolean(x.VerifySsl)
	y.key("ExtraConfigJson")
	y.str(x.ExtraConfigJson)
	y.endMap()
}

func (y *yamlOut) storage(x *StoragePathDto) {
	y.startMap()
	y.key("Name")
	y.str(x.Name)
	y.key("Path")
	y.str(x.Path)
	y.key("Enabled")
	y.boolean(x.Enabled)
	y.key("FolderSizeScanIntervalMinutes")
	y.integer(x.FolderSizeScanIntervalMinutes)
	y.endMap()
}

func (y *yamlOut) settings(x *AppSettingsDto) {
	if x == nil {
		y.null()
		return
	}
	y.startMap()
	y.key("ParallelismLevel")
	y.str(x.ParallelismLevel)
	y.key("GlobalDryRun")
	y.boolean(x.GlobalDryRun)
	y.key("GlobalKillSwitch")
	y.boolean(x.GlobalKillSwitch)
	y.key("Theme")
	y.str(x.Theme)
	y.key("LogLevel")
	y.str(x.LogLevel)
	y.key("TimeZoneId")
	y.str(x.TimeZoneId)
	y.endMap()
}

func (y *yamlOut) rule(x *RuleDto) {
	y.startMap()
	y.key("Name")
	y.str(x.Name)
	y.key("Description")
	y.str(x.Description)
	y.key("Enabled")
	y.boolean(x.Enabled)
	y.key("Priority")
	y.integer(x.Priority)
	y.key("StopOnMatch")
	y.boolean(x.StopOnMatch)
	y.key("DryRun")
	y.boolean(x.DryRun)
	y.key("CronExpression")
	y.str(x.CronExpression)
	y.key("TimeZoneId")
	y.str(x.TimeZoneId)
	y.key("ConditionTreeJson")
	y.str(x.ConditionTreeJson)
	y.key("AdvancedSql")
	y.str(x.AdvancedSql)
	if x.AdvancedSqlWhere != nil { // [YamlMember(DefaultValuesHandling = OmitNull)]
		y.key("AdvancedSqlWhere")
		y.str(x.AdvancedSqlWhere)
	}
	y.key("UseAdvancedSql")
	y.boolean(x.UseAdvancedSql)
	y.key("ActionsJson")
	y.str(x.ActionsJson)
	y.key("TargetInstanceIdsJson")
	y.str(x.TargetInstanceIdsJson)
	y.endMap()
}

func configYAML(d *ConfigExportDto) string {
	y := &yamlOut{}
	return y.document(func() {
		y.startMap()
		y.key("Instances")
		seqYAML(y, d.Instances, y.instance)
		y.key("StoragePaths")
		seqYAML(y, d.StoragePaths, y.storage)
		y.key("AppSettings")
		y.settings(d.AppSettings)
		y.endMap()
	})
}

func rulesYAML(d *RulesExportDto) string {
	y := &yamlOut{}
	return y.document(func() {
		y.startMap()
		y.key("Rules")
		seqYAML(y, d.Rules, y.rule)
		y.endMap()
	})
}

// ---- JSON (JsonSerializer, WriteIndented) ----

func seqJSON[T any](w *jsonx.Writer, items []*T, item func(*jsonx.Writer, *T)) {
	if items == nil {
		w.Null()
		return
	}
	w.StartArray()
	for _, it := range items {
		if it == nil {
			w.Null()
		} else {
			item(w, it)
		}
	}
	w.EndArray()
}

func instanceJSON(w *jsonx.Writer, x *InstanceDto) {
	w.StartObject()
	w.Key("Name")
	w.StrP(x.Name)
	w.Key("SourceType")
	w.StrP(x.SourceType)
	w.Key("BaseUrl")
	w.StrP(x.BaseUrl)
	w.Key("Enabled")
	w.Bool(x.Enabled)
	w.Key("TimeoutSeconds")
	w.Int(int64(x.TimeoutSeconds))
	w.Key("VerifySsl")
	w.Bool(x.VerifySsl)
	w.Key("ExtraConfigJson")
	w.StrP(x.ExtraConfigJson)
	w.EndObject()
}

func storageJSON(w *jsonx.Writer, x *StoragePathDto) {
	w.StartObject()
	w.Key("Name")
	w.StrP(x.Name)
	w.Key("Path")
	w.StrP(x.Path)
	w.Key("Enabled")
	w.Bool(x.Enabled)
	w.Key("FolderSizeScanIntervalMinutes")
	w.Int(int64(x.FolderSizeScanIntervalMinutes))
	w.EndObject()
}

func settingsJSON(w *jsonx.Writer, x *AppSettingsDto) {
	if x == nil {
		w.Null()
		return
	}
	w.StartObject()
	w.Key("ParallelismLevel")
	w.StrP(x.ParallelismLevel)
	w.Key("GlobalDryRun")
	w.Bool(x.GlobalDryRun)
	w.Key("GlobalKillSwitch")
	w.Bool(x.GlobalKillSwitch)
	w.Key("Theme")
	w.StrP(x.Theme)
	w.Key("LogLevel")
	w.StrP(x.LogLevel)
	w.Key("TimeZoneId")
	w.StrP(x.TimeZoneId)
	w.EndObject()
}

func ruleJSON(w *jsonx.Writer, x *RuleDto) {
	w.StartObject()
	w.Key("Name")
	w.StrP(x.Name)
	w.Key("Description")
	w.StrP(x.Description)
	w.Key("Enabled")
	w.Bool(x.Enabled)
	w.Key("Priority")
	w.Int(int64(x.Priority))
	w.Key("StopOnMatch")
	w.Bool(x.StopOnMatch)
	w.Key("DryRun")
	w.Bool(x.DryRun)
	w.Key("CronExpression")
	w.StrP(x.CronExpression)
	w.Key("TimeZoneId")
	w.StrP(x.TimeZoneId)
	w.Key("ConditionTreeJson")
	w.StrP(x.ConditionTreeJson)
	w.Key("AdvancedSql")
	w.StrP(x.AdvancedSql)
	if x.AdvancedSqlWhere != nil { // [JsonIgnore(Condition = WhenWritingNull)]
		w.Key("AdvancedSqlWhere")
		w.StrP(x.AdvancedSqlWhere)
	}
	w.Key("UseAdvancedSql")
	w.Bool(x.UseAdvancedSql)
	w.Key("ActionsJson")
	w.StrP(x.ActionsJson)
	w.Key("TargetInstanceIdsJson")
	w.StrP(x.TargetInstanceIdsJson)
	w.EndObject()
}

func configJSON(d *ConfigExportDto) string {
	w := jsonx.NewWriter(true)
	w.StartObject()
	w.Key("Instances")
	seqJSON(w, d.Instances, instanceJSON)
	w.Key("StoragePaths")
	seqJSON(w, d.StoragePaths, storageJSON)
	w.Key("AppSettings")
	settingsJSON(w, d.AppSettings)
	w.EndObject()
	return w.String()
}

func rulesJSON(d *RulesExportDto) string {
	w := jsonx.NewWriter(true)
	w.StartObject()
	w.Key("Rules")
	seqJSON(w, d.Rules, ruleJSON)
	w.EndObject()
	return w.String()
}

// SerializeConfig is ConfigSerializer.Serialize<ConfigExportDto>.
func SerializeConfig(d *ConfigExportDto, f Format) (string, error) {
	switch f {
	case JSON:
		return configJSON(d), nil
	case YAML:
		return configYAML(d), nil
	}
	return "", formatOutOfRange()
}

// SerializeRules is ConfigSerializer.Serialize<RulesExportDto>.
func SerializeRules(d *RulesExportDto, f Format) (string, error) {
	switch f {
	case JSON:
		return rulesJSON(d), nil
	case YAML:
		return rulesYAML(d), nil
	}
	return "", formatOutOfRange()
}
