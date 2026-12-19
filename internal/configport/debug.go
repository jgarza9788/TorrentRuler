package configport

import (
	"sort"
	"strconv"
	"strings"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
	"github.com/jgarza9788/torrentruler/internal/yamlx"
)

// Dump renders a DTO graph the way the differential-test oracle does: TypeName{Prop=value;...}
// with properties in ordinal order.
func Dump(v any) string {
	type kv struct{ k, v string }
	obj := func(name string, fields []kv) string {
		sort.Slice(fields, func(i, j int) bool { return fields[i].k < fields[j].k })
		var sb strings.Builder
		sb.WriteString(name + "{")
		for _, f := range fields {
			sb.WriteString(f.k + "=" + f.v + ";")
		}
		return sb.String() + "}"
	}
	s := func(p *string) string {
		if p == nil {
			return "null"
		}
		return yamlx.Esc(p)
	}
	b := func(x bool) string { return strconv.FormatBool(x) }
	i := func(x int32) string { return strconv.Itoa(int(x)) }
	switch x := v.(type) {
	case *ConfigExportDto:
		if x == nil {
			return "null"
		}
		var inst, st []string
		for _, e := range x.Instances {
			inst = append(inst, Dump(e))
		}
		for _, e := range x.StoragePaths {
			st = append(st, Dump(e))
		}
		il, sl := "null", "null"
		if x.Instances != nil {
			il = "[" + strings.Join(inst, ",") + "]"
		}
		if x.StoragePaths != nil {
			sl = "[" + strings.Join(st, ",") + "]"
		}
		return obj("ConfigExportDto", []kv{{"Instances", il}, {"StoragePaths", sl}, {"AppSettings", Dump(x.AppSettings)}})
	case *RulesExportDto:
		if x == nil {
			return "null"
		}
		var rs []string
		for _, e := range x.Rules {
			rs = append(rs, Dump(e))
		}
		rl := "null"
		if x.Rules != nil {
			rl = "[" + strings.Join(rs, ",") + "]"
		}
		return obj("RulesExportDto", []kv{{"Rules", rl}})
	case *InstanceDto:
		if x == nil {
			return "null"
		}
		return obj("InstanceDto", []kv{{"Name", s(x.Name)}, {"SourceType", s(x.SourceType)}, {"BaseUrl", s(x.BaseUrl)}, {"Enabled", b(x.Enabled)}, {"TimeoutSeconds", i(x.TimeoutSeconds)}, {"VerifySsl", b(x.VerifySsl)}, {"ExtraConfigJson", s(x.ExtraConfigJson)}})
	case *StoragePathDto:
		if x == nil {
			return "null"
		}
		return obj("StoragePathDto", []kv{{"Name", s(x.Name)}, {"Path", s(x.Path)}, {"Enabled", b(x.Enabled)}, {"FolderSizeScanIntervalMinutes", i(x.FolderSizeScanIntervalMinutes)}})
	case *RuleDto:
		if x == nil {
			return "null"
		}
		return obj("RuleDto", []kv{{"Name", s(x.Name)}, {"Description", s(x.Description)}, {"Enabled", b(x.Enabled)}, {"Priority", i(x.Priority)}, {"StopOnMatch", b(x.StopOnMatch)}, {"DryRun", b(x.DryRun)}, {"CronExpression", s(x.CronExpression)}, {"TimeZoneId", s(x.TimeZoneId)}, {"ConditionTreeJson", s(x.ConditionTreeJson)}, {"AdvancedSql", s(x.AdvancedSql)}, {"AdvancedSqlWhere", s(x.AdvancedSqlWhere)}, {"UseAdvancedSql", b(x.UseAdvancedSql)}, {"ActionsJson", s(x.ActionsJson)}, {"TargetInstanceIdsJson", s(x.TargetInstanceIdsJson)}})
	case *AppSettingsDto:
		if x == nil {
			return "null"
		}
		return obj("AppSettingsDto", []kv{{"ParallelismLevel", s(x.ParallelismLevel)}, {"GlobalDryRun", b(x.GlobalDryRun)}, {"GlobalKillSwitch", b(x.GlobalKillSwitch)}, {"Theme", s(x.Theme)}, {"LogLevel", s(x.LogLevel)}, {"TimeZoneId", s(x.TimeZoneId)}})
	}
	panic("configport.Dump: unknown type")
}

// DescribeError renders an exception as "X Type: message" for the harnesses.
func DescribeError(err error) string {
	msg := err.Error()
	typ := dotnet.TypeOf(err)
	if je, ok := err.(*jsonx.JsonError); ok {
		typ = "JsonException"
		if je.NotSupported {
			typ = "NotSupportedException"
		}
	}
	if ye, ok := err.(*yamlx.Error); ok {
		typ = ye.Class
	}
	return "X " + typ + ": " + yamlx.Esc(&msg)
}
