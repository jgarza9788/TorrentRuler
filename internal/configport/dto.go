// Package configport is config and rule import/export (TorrentRuler.Infrastructure.Config):
// the DTOs, their JSON (System.Text.Json) and YAML (YamlDotNet) forms, and the
// export / import / preview operations.
package configport

import (
	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/yamlx"
)

// DTOs. A nil pointer or nil slice is a .NET null; credential fields are deliberately absent so
// exported files never carry secrets.

type InstanceDto struct {
	Name            *string
	SourceType      *string
	BaseUrl         *string
	Enabled         bool
	TimeoutSeconds  int32
	VerifySsl       bool
	ExtraConfigJson *string
}

type StoragePathDto struct {
	Name                          *string
	Path                          *string
	Enabled                       bool
	FolderSizeScanIntervalMinutes int32
}

type RuleDto struct {
	Name                  *string
	Description           *string
	Enabled               bool
	Priority              int32
	StopOnMatch           bool
	DryRun                bool
	CronExpression        *string
	TimeZoneId            *string
	ConditionTreeJson     *string
	AdvancedSql           *string
	AdvancedSqlWhere      *string // legacy: read on import, never written
	UseAdvancedSql        bool
	ActionsJson           *string
	TargetInstanceIdsJson *string
}

type AppSettingsDto struct {
	ParallelismLevel *string
	GlobalDryRun     bool
	GlobalKillSwitch bool
	Theme            *string
	LogLevel         *string
	TimeZoneId       *string
}

type ConfigExportDto struct {
	Instances    []*InstanceDto // nil = null
	StoragePaths []*StoragePathDto
	AppSettings  *AppSettingsDto
}

type RulesExportDto struct {
	Rules []*RuleDto
}

func sp(s string) *string { return &s }

func newInstanceDto() *InstanceDto {
	return &InstanceDto{Enabled: true, TimeoutSeconds: 30, VerifySsl: true}
}
func newStoragePathDto() *StoragePathDto {
	return &StoragePathDto{Enabled: true, FolderSizeScanIntervalMinutes: 60}
}
func newRuleDto() *RuleDto { return &RuleDto{Enabled: true, TimeZoneId: sp("UTC")} }
func newAppSettingsDto() *AppSettingsDto {
	return &AppSettingsDto{ParallelismLevel: sp("Medium"), Theme: sp("system"), LogLevel: sp("Information"), TimeZoneId: sp("UTC")}
}
func newConfigExportDto() *ConfigExportDto {
	return &ConfigExportDto{Instances: []*InstanceDto{}, StoragePaths: []*StoragePathDto{}, AppSettings: newAppSettingsDto()}
}
func newRulesExportDto() *RulesExportDto { return &RulesExportDto{Rules: []*RuleDto{}} }

// EffectiveAdvancedSql is the query to store: AdvancedSql when present, else the legacy WHERE
// expression converted to a full query.
func (r *RuleDto) EffectiveAdvancedSql() *string {
	if r.AdvancedSql != nil {
		return r.AdvancedSql
	}
	return domain.FromLegacyWhere(r.AdvancedSqlWhere)
}

// ---- .NET type names ----

const (
	ns       = "TorrentRuler.Infrastructure.Config."
	infraAsm = ", TorrentRuler.Infrastructure, Version=1.0.0.0, Culture=neutral, PublicKeyToken=null"
)

func classType(name string) *yamlx.Type {
	return &yamlx.Type{Kind: yamlx.KClass, Name: ns + name, AQN: ns + name + infraAsm}
}

var (
	yInstance    = classType("InstanceDto")
	yStorage     = classType("StoragePathDto")
	yRule        = classType("RuleDto")
	yAppSettings = classType("AppSettingsDto")
	yConfig      = classType("ConfigExportDto")
	yRules       = classType("RulesExportDto")
	yInstances   = yamlx.ListOf(yInstance)
	yStorages    = yamlx.ListOf(yStorage)
	yRuleList    = yamlx.ListOf(yRule)
)

func str(name string) yamlx.Prop { return yamlx.Prop{Name: name, Type: yamlx.TString} }
func strDef(name, def string) yamlx.Prop {
	return yamlx.Prop{Name: name, Type: yamlx.TString, Default: func() any { return def }}
}
func boolP(name string, def bool) yamlx.Prop {
	return yamlx.Prop{Name: name, Type: yamlx.TBool, Default: func() any { return def }}
}
func intP(name string, def int32) yamlx.Prop {
	return yamlx.Prop{Name: name, Type: yamlx.TInt, Default: func() any { return def }}
}

func init() {
	yInstance.Props = []yamlx.Prop{str("Name"), str("SourceType"), str("BaseUrl"), boolP("Enabled", true), intP("TimeoutSeconds", 30), boolP("VerifySsl", true), str("ExtraConfigJson")}
	yStorage.Props = []yamlx.Prop{str("Name"), str("Path"), boolP("Enabled", true), intP("FolderSizeScanIntervalMinutes", 60)}
	yRule.Props = []yamlx.Prop{str("Name"), str("Description"), boolP("Enabled", true), intP("Priority", 0), boolP("StopOnMatch", false), boolP("DryRun", false), str("CronExpression"), strDef("TimeZoneId", "UTC"), str("ConditionTreeJson"), str("AdvancedSql"), str("AdvancedSqlWhere"), boolP("UseAdvancedSql", false), str("ActionsJson"), str("TargetInstanceIdsJson")}
	yAppSettings.Props = []yamlx.Prop{strDef("ParallelismLevel", "Medium"), boolP("GlobalDryRun", false), boolP("GlobalKillSwitch", false), strDef("Theme", "system"), strDef("LogLevel", "Information"), strDef("TimeZoneId", "UTC")}
	yConfig.Props = []yamlx.Prop{
		{Name: "Instances", Type: yInstances, Default: func() any { return &yamlx.List{T: yInstances} }},
		{Name: "StoragePaths", Type: yStorages, Default: func() any { return &yamlx.List{T: yStorages} }},
		{Name: "AppSettings", Type: yAppSettings, Default: func() any { return newObj(yAppSettings) }},
	}
	yRules.Props = []yamlx.Prop{{Name: "Rules", Type: yRuleList, Default: func() any { return &yamlx.List{T: yRuleList} }}}
}

func newObj(t *yamlx.Type) *yamlx.Obj {
	o := &yamlx.Obj{T: t, Vals: make([]any, len(t.Props))}
	for i, p := range t.Props {
		if p.Default != nil {
			o.Vals[i] = p.Default()
		}
	}
	return o
}

// ---- yamlx values -> DTOs ----

func ystr(v any) *string {
	if v == nil {
		return nil
	}
	s := v.(string)
	return &s
}

func objOrNil(v any) *yamlx.Obj {
	if v == nil {
		return nil
	}
	return v.(*yamlx.Obj)
}

func instanceFromObj(o *yamlx.Obj) *InstanceDto {
	if o == nil {
		return nil
	}
	return &InstanceDto{Name: ystr(o.Get("Name")), SourceType: ystr(o.Get("SourceType")), BaseUrl: ystr(o.Get("BaseUrl")),
		Enabled: o.Get("Enabled").(bool), TimeoutSeconds: o.Get("TimeoutSeconds").(int32), VerifySsl: o.Get("VerifySsl").(bool),
		ExtraConfigJson: ystr(o.Get("ExtraConfigJson"))}
}

func storageFromObj(o *yamlx.Obj) *StoragePathDto {
	if o == nil {
		return nil
	}
	return &StoragePathDto{Name: ystr(o.Get("Name")), Path: ystr(o.Get("Path")), Enabled: o.Get("Enabled").(bool),
		FolderSizeScanIntervalMinutes: o.Get("FolderSizeScanIntervalMinutes").(int32)}
}

func ruleFromObj(o *yamlx.Obj) *RuleDto {
	if o == nil {
		return nil
	}
	return &RuleDto{Name: ystr(o.Get("Name")), Description: ystr(o.Get("Description")), Enabled: o.Get("Enabled").(bool),
		Priority: o.Get("Priority").(int32), StopOnMatch: o.Get("StopOnMatch").(bool), DryRun: o.Get("DryRun").(bool),
		CronExpression: ystr(o.Get("CronExpression")), TimeZoneId: ystr(o.Get("TimeZoneId")),
		ConditionTreeJson: ystr(o.Get("ConditionTreeJson")), AdvancedSql: ystr(o.Get("AdvancedSql")),
		AdvancedSqlWhere: ystr(o.Get("AdvancedSqlWhere")), UseAdvancedSql: o.Get("UseAdvancedSql").(bool),
		ActionsJson: ystr(o.Get("ActionsJson")), TargetInstanceIdsJson: ystr(o.Get("TargetInstanceIdsJson"))}
}

func settingsFromObj(o *yamlx.Obj) *AppSettingsDto {
	if o == nil {
		return nil
	}
	return &AppSettingsDto{ParallelismLevel: ystr(o.Get("ParallelismLevel")), GlobalDryRun: o.Get("GlobalDryRun").(bool),
		GlobalKillSwitch: o.Get("GlobalKillSwitch").(bool), Theme: ystr(o.Get("Theme")), LogLevel: ystr(o.Get("LogLevel")),
		TimeZoneId: ystr(o.Get("TimeZoneId"))}
}

func listItems(v any) ([]any, bool) {
	if v == nil {
		return nil, false
	}
	return v.(*yamlx.List).Items, true
}

func configFromObj(o *yamlx.Obj) *ConfigExportDto {
	d := &ConfigExportDto{AppSettings: settingsFromObj(objOrNil(o.Get("AppSettings")))}
	if items, ok := listItems(o.Get("Instances")); ok {
		d.Instances = []*InstanceDto{}
		for _, it := range items {
			d.Instances = append(d.Instances, instanceFromObj(objOrNil(it)))
		}
	}
	if items, ok := listItems(o.Get("StoragePaths")); ok {
		d.StoragePaths = []*StoragePathDto{}
		for _, it := range items {
			d.StoragePaths = append(d.StoragePaths, storageFromObj(objOrNil(it)))
		}
	}
	return d
}

func rulesFromObj(o *yamlx.Obj) *RulesExportDto {
	d := &RulesExportDto{}
	if items, ok := listItems(o.Get("Rules")); ok {
		d.Rules = []*RuleDto{}
		for _, it := range items {
			d.Rules = append(d.Rules, ruleFromObj(objOrNil(it)))
		}
	}
	return d
}
