package domain

import (
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

// ActionDefinition is one of the *XxxAction types; nil is a JSON null entry.
type ActionDefinition interface {
	// TypeName is the C# class name (ActionResult.ActionType).
	TypeName() string
}

// Tags: nil slice is JSON null; nil entries are JSON null strings.
type AddTagsAction struct{ Tags []*string }
type RemoveTagsAction struct{ Tags []*string }
type SetCategoryAction struct{ Category *string }
type MoveAction struct {
	DestinationPath   *string
	WaitForCompletion bool
}
type SetUploadLimitAction struct{ LimitBytesPerSec int64 }
type SetDownloadLimitAction struct{ LimitBytesPerSec int64 }
type StartTorrentAction struct{}
type StopTorrentAction struct{}

type TorrentExportLayout int

const (
	LayoutFlat TorrentExportLayout = iota
	LayoutPerCategory
)

var TorrentExportLayoutNames = []string{"Flat", "PerCategory"}

func (l TorrentExportLayout) String() string { return enumName(int(l), TorrentExportLayoutNames) }

type ExportTorrentAction struct {
	DestinationPath *string
	Layout          TorrentExportLayout
}

func (*AddTagsAction) TypeName() string          { return "AddTagsAction" }
func (*RemoveTagsAction) TypeName() string       { return "RemoveTagsAction" }
func (*SetCategoryAction) TypeName() string      { return "SetCategoryAction" }
func (*MoveAction) TypeName() string             { return "MoveAction" }
func (*SetUploadLimitAction) TypeName() string   { return "SetUploadLimitAction" }
func (*SetDownloadLimitAction) TypeName() string { return "SetDownloadLimitAction" }
func (*StartTorrentAction) TypeName() string     { return "StartTorrentAction" }
func (*StopTorrentAction) TypeName() string      { return "StopTorrentAction" }
func (*ExportTorrentAction) TypeName() string    { return "ExportTorrentAction" }

const actionDefinitionType = "TorrentRuler.Core.Domain.Actions.ActionDefinition"

// ParseActions is JsonSerializer.Deserialize<List<ActionDefinition>>(json). A JSON null root
// returns (nil, true, nil).
func ParseActions(json string) (list []ActionDefinition, isNull bool, err error) {
	d := jsonx.NewDec([]byte(json))
	if err := d.Begin(); err != nil {
		return nil, false, err
	}
	if d.Tok() == jsonx.TokNull {
		if err := d.End(); err != nil {
			return nil, false, err
		}
		return nil, true, nil
	}
	if d.Tok() != jsonx.TokStartArray {
		return nil, false, d.CannotConvert("System.Collections.Generic.List`1[" + actionDefinitionType + "]")
	}
	out := []ActionDefinition{}
	for i := 0; ; i++ {
		d.PushIndex(i)
		if err := d.Next(); err != nil {
			return nil, false, err
		}
		if d.Tok() == jsonx.TokEndArray {
			break // a root list's path keeps the index
		}
		a, err := readAction(d)
		if err != nil {
			return nil, false, err
		}
		out = append(out, a)
		d.Pop()
	}
	if err := d.End(); err != nil {
		return nil, false, err
	}
	return out, false, nil
}

func readAction(d *jsonx.Dec) (ActionDefinition, error) {
	switch d.Tok() {
	case jsonx.TokNull:
		return nil, nil
	case jsonx.TokStartObject:
	default:
		return nil, d.CannotConvert(actionDefinitionType)
	}
	id, err := readPolymorphicStart(d, "type", actionDefinitionType)
	if err != nil {
		return nil, err
	}
	const ns = "TorrentRuler.Core.Domain.Actions."
	switch id {
	case "add_tags", "remove_tags":
		var tags []*string
		has := false
		err := eachProperty(d, "type", func(name string) (bool, error) {
			if name == "Tags" {
				has = true
				t, _, err := d.ReadStringList()
				tags = t
				return true, err
			}
			return false, nil
		})
		if err != nil {
			return nil, err
		}
		if id == "add_tags" {
			if !has {
				return nil, missingRequired(ns+"AddTagsAction", []string{"Tags"})
			}
			return &AddTagsAction{Tags: tags}, nil
		}
		if !has {
			return nil, missingRequired(ns+"RemoveTagsAction", []string{"Tags"})
		}
		return &RemoveTagsAction{Tags: tags}, nil
	case "set_category":
		a := &SetCategoryAction{}
		has := false
		err := eachProperty(d, "type", func(name string) (bool, error) {
			if name == "Category" {
				has = true
				s, err := d.ReadString()
				a.Category = s
				return true, err
			}
			return false, nil
		})
		if err != nil {
			return nil, err
		}
		if !has {
			return nil, missingRequired(ns+"SetCategoryAction", []string{"Category"})
		}
		return a, nil
	case "move":
		a := &MoveAction{WaitForCompletion: true}
		has := false
		err := eachProperty(d, "type", func(name string) (bool, error) {
			switch name {
			case "DestinationPath":
				has = true
				s, err := d.ReadString()
				a.DestinationPath = s
				return true, err
			case "WaitForCompletion":
				b, err := d.ReadBool()
				a.WaitForCompletion = b
				return true, err
			}
			return false, nil
		})
		if err != nil {
			return nil, err
		}
		if !has {
			return nil, missingRequired(ns+"MoveAction", []string{"DestinationPath"})
		}
		return a, nil
	case "set_upload_limit", "set_download_limit":
		var v int64
		has := false
		err := eachProperty(d, "type", func(name string) (bool, error) {
			if name == "LimitBytesPerSec" {
				has = true
				n, err := d.ReadInt(64, "System.Int64")
				v = n
				return true, err
			}
			return false, nil
		})
		if err != nil {
			return nil, err
		}
		if id == "set_upload_limit" {
			if !has {
				return nil, missingRequired(ns+"SetUploadLimitAction", []string{"LimitBytesPerSec"})
			}
			return &SetUploadLimitAction{LimitBytesPerSec: v}, nil
		}
		if !has {
			return nil, missingRequired(ns+"SetDownloadLimitAction", []string{"LimitBytesPerSec"})
		}
		return &SetDownloadLimitAction{LimitBytesPerSec: v}, nil
	case "start", "stop":
		err := eachProperty(d, "type", func(string) (bool, error) { return false, nil })
		if err != nil {
			return nil, err
		}
		if id == "start" {
			return &StartTorrentAction{}, nil
		}
		return &StopTorrentAction{}, nil
	case "export_torrent":
		a := &ExportTorrentAction{}
		has := false
		err := eachProperty(d, "type", func(name string) (bool, error) {
			switch name {
			case "DestinationPath":
				has = true
				s, err := d.ReadString()
				a.DestinationPath = s
				return true, err
			case "Layout":
				v, err := d.ReadEnum(TorrentExportLayoutNames, ns+"TorrentExportLayout", ParseEnum)
				a.Layout = TorrentExportLayout(v)
				return true, err
			}
			return false, nil
		})
		if err != nil {
			return nil, err
		}
		if !has {
			return nil, missingRequired(ns+"ExportTorrentAction", []string{"DestinationPath"})
		}
		return a, nil
	}
	return nil, unrecognized(d, id)
}

// ParseIntList is JsonSerializer.Deserialize<List<int>>(json); JSON null gives (nil, true, nil).
func ParseIntList(json string) ([]int, bool, error) {
	d := jsonx.NewDec([]byte(json))
	if err := d.Begin(); err != nil {
		return nil, false, err
	}
	if d.Tok() == jsonx.TokNull {
		if err := d.End(); err != nil {
			return nil, false, err
		}
		return nil, true, nil
	}
	l, err := d.ReadIntList()
	if err != nil {
		return nil, false, err
	}
	if err := d.End(); err != nil {
		return nil, false, err
	}
	return l, false, nil
}
