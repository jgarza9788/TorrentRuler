package web

import (
	"strings"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

// formatSTJDate is System.Text.Json's DateTimeOffset text: "O" with the fraction's trailing
// zeros (and an all-zero fraction) dropped.
func formatSTJDate(t time.Time) string {
	s := dotnet.FormatO(t) // yyyy-MM-ddTHH:mm:ss.fffffffzzz
	frac := strings.TrimRight(s[20:27], "0")
	if frac == "" {
		return s[:19] + s[27:]
	}
	return s[:20] + frac + s[27:]
}

// serializeRule is JsonSerializer.Serialize(rule) with default options.
func serializeRule(r *domain.Rule) string {
	w := jsonx.NewWriter(false)
	w.StartObject()
	w.Key("Id")
	w.Int(int64(r.ID))
	w.Key("Name")
	w.Str(r.Name)
	w.Key("Description")
	w.StrP(r.Description)
	w.Key("Enabled")
	w.Bool(r.Enabled)
	w.Key("Priority")
	w.Int(int64(r.Priority))
	w.Key("StopOnMatch")
	w.Bool(r.StopOnMatch)
	w.Key("DryRun")
	w.Bool(r.DryRun)
	w.Key("CronExpression")
	w.Str(r.CronExpression)
	w.Key("TimeZoneId")
	w.Str(r.TimeZoneID)
	w.Key("ConditionTreeJson")
	w.Str(r.ConditionTreeJSON)
	w.Key("AdvancedSql")
	w.StrP(r.AdvancedSQL)
	w.Key("UseAdvancedSql")
	w.Bool(r.UseAdvancedSQL)
	w.Key("ActionsJson")
	w.Str(r.ActionsJSON)
	w.Key("TargetInstanceIdsJson")
	w.Str(r.TargetInstanceIDsJSON)
	w.Key("CreatedAt")
	w.Str(formatSTJDate(r.CreatedAt))
	w.Key("UpdatedAt")
	w.Str(formatSTJDate(r.UpdatedAt))
	w.Key("LastRunAt")
	if r.LastRunAt == nil {
		w.Null()
	} else {
		w.Str(formatSTJDate(*r.LastRunAt))
	}
	w.EndObject()
	return w.String()
}

// deserializeRule is JsonSerializer.Deserialize<Rule>(json): nil for "null"; the required
// members (Name, CronExpression, ConditionTreeJson, ActionsJson, TargetInstanceIdsJson) must be
// present. Errors are JsonExceptions.
func deserializeRule(json string) (*domain.Rule, error) {
	d := jsonx.NewDec([]byte(json))
	if err := d.Begin(); err != nil {
		return nil, err
	}
	if d.Tok() == jsonx.TokNull {
		return nil, d.End()
	}
	if d.Tok() != jsonx.TokStartObject {
		return nil, d.CannotConvert("TorrentRuler.Core.Domain.Rule")
	}
	r := &domain.Rule{Enabled: true, TimeZoneID: "UTC"}
	required := map[string]bool{}
	reqStr := func(dst *string, name string) error {
		v, err := d.ReadString()
		if err != nil {
			return err
		}
		required[name] = true
		if v == nil {
			// a null for a non-nullable string is accepted by default (RespectNullableAnnotations off)
			*dst = ""
			return nil
		}
		*dst = *v
		return nil
	}
	date := func(nullable bool) (*time.Time, error) {
		if d.Tok() == jsonx.TokNull && nullable {
			return nil, nil
		}
		if d.Tok() != jsonx.TokString {
			return nil, d.CannotConvert("System.DateTimeOffset")
		}
		t, ok := dotnet.ParseJSONDateTimeOffset(d.R.String())
		if !ok {
			return nil, d.CannotConvert("System.DateTimeOffset")
		}
		return &t, nil
	}
	for {
		if err := d.Next(); err != nil {
			return nil, err
		}
		if d.Tok() == jsonx.TokEndObject {
			break
		}
		name := d.R.String()
		if err := d.Next(); err != nil {
			return nil, err
		}
		var err error
		var n int64
		switch name {
		case "Id":
			n, err = d.ReadInt(32, "System.Int32")
			r.ID = int(n)
		case "Name":
			err = reqStr(&r.Name, name)
		case "Description":
			r.Description, err = d.ReadString()
		case "Enabled":
			r.Enabled, err = d.ReadBool()
		case "Priority":
			n, err = d.ReadInt(32, "System.Int32")
			r.Priority = int(n)
		case "StopOnMatch":
			r.StopOnMatch, err = d.ReadBool()
		case "DryRun":
			r.DryRun, err = d.ReadBool()
		case "CronExpression":
			err = reqStr(&r.CronExpression, name)
		case "TimeZoneId":
			var v *string
			v, err = d.ReadString()
			r.TimeZoneID = ""
			if v != nil {
				r.TimeZoneID = *v
			}
		case "ConditionTreeJson":
			err = reqStr(&r.ConditionTreeJSON, name)
		case "AdvancedSql":
			r.AdvancedSQL, err = d.ReadString()
		case "UseAdvancedSql":
			r.UseAdvancedSQL, err = d.ReadBool()
		case "ActionsJson":
			err = reqStr(&r.ActionsJSON, name)
		case "TargetInstanceIdsJson":
			err = reqStr(&r.TargetInstanceIDsJSON, name)
		case "CreatedAt", "UpdatedAt":
			var t *time.Time
			t, err = date(false)
			if err == nil {
				if name == "CreatedAt" {
					r.CreatedAt = *t
				} else {
					r.UpdatedAt = *t
				}
			}
		case "LastRunAt":
			r.LastRunAt, err = date(true)
		default:
			err = d.Skip()
		}
		if err != nil {
			return nil, err
		}
	}
	if err := d.End(); err != nil {
		return nil, err
	}
	for _, k := range []string{"Name", "CronExpression", "ConditionTreeJson", "ActionsJson", "TargetInstanceIdsJson"} {
		if !required[k] {
			return nil, jsonx.FailBare("JSON deserialization for type 'TorrentRuler.Core.Domain.Rule' was missing required properties including: '" + k + "'.")
		}
	}
	return r, nil
}
