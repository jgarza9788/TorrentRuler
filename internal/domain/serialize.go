package domain

import (
	"strconv"

	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

// WriteConditionNode serializes a node the way JsonSerializer.Serialize<ConditionNode> does.
// It returns the JSON path of a value that can't be serialized, or "".
func WriteConditionNode(w *jsonx.Writer, n ConditionNode) string {
	return writeNode(w, n, "$")
}

func writeNode(w *jsonx.Writer, n ConditionNode, path string) (bad string) {
	keep := func(p string) {
		if bad == "" {
			bad = p
		}
	}
	switch v := n.(type) {
	case nil:
		w.Null()
	case *GroupNode:
		w.StartObject()
		w.Key("kind")
		w.Str("group")
		w.Key("Operator")
		writeEnum(w, int(v.Operator), LogicalOperatorNames)
		w.Key("Children")
		if v.Children == nil {
			w.Null()
		} else {
			w.StartArray()
			for i, c := range v.Children {
				if p := writeNode(w, c, path+".Children["+itoa(i)+"]"); p != "" {
					keep(p)
				}
			}
			w.EndArray()
		}
		w.EndObject()
	case *ComparisonNode:
		w.StartObject()
		w.Key("kind")
		w.Str("comparison")
		w.Key("Field")
		w.StrP(v.Field)
		w.Key("Operator")
		writeEnum(w, int(v.Operator), ComparisonOperatorNames)
		w.Key("Value")
		if v.Value == nil {
			w.Null()
		} else {
			if !v.Value.Serializable() {
				keep(path + ".Value")
			}
			w.Element(v.Value)
		}
		w.EndObject()
	case *NotNode:
		w.StartObject()
		w.Key("kind")
		w.Str("not")
		w.Key("Child")
		if p := writeNode(w, v.Child, path+".Child"); p != "" {
			keep(p)
		}
		w.EndObject()
	case *ExistsNode:
		w.StartObject()
		w.Key("kind")
		w.Str("exists")
		w.Key("Source")
		w.StrP(v.Source)
		w.Key("Condition")
		if p := writeNode(w, v.Condition, path+".Condition"); p != "" {
			keep(p)
		}
		w.Key("Negate")
		w.Bool(v.Negate)
		w.EndObject()
	}
	return bad
}

func itoa(i int) string { return strconv.Itoa(i) }

// SerializeConditionNode returns the compact JSON, or JsonSerializer's InvalidOperationException
// when a captured value can't be written.
func SerializeConditionNode(n ConditionNode) (string, error) {
	w := jsonx.NewWriter(false)
	if p := WriteConditionNode(w, n); p != "" {
		return "", dotnet.InvalidOperation(jsonx.SerializeFailedMessage(p))
	}
	return w.String(), nil
}

func writeEnum(w *jsonx.Writer, v int, names []string) {
	if v >= 0 && v < len(names) {
		w.Str(names[v])
	} else {
		w.Int(int64(v))
	}
}

func writeTags(w *jsonx.Writer, tags []*string) {
	if tags == nil {
		w.Null()
		return
	}
	w.StartArray()
	for _, t := range tags {
		w.StrP(t)
	}
	w.EndArray()
}

// WriteAction serializes an action like JsonSerializer.Serialize<ActionDefinition>.
func WriteAction(w *jsonx.Writer, a ActionDefinition) {
	if a == nil {
		w.Null()
		return
	}
	w.StartObject()
	w.Key("type")
	switch v := a.(type) {
	case *AddTagsAction:
		w.Str("add_tags")
		w.Key("Tags")
		writeTags(w, v.Tags)
	case *RemoveTagsAction:
		w.Str("remove_tags")
		w.Key("Tags")
		writeTags(w, v.Tags)
	case *SetCategoryAction:
		w.Str("set_category")
		w.Key("Category")
		w.StrP(v.Category)
	case *MoveAction:
		w.Str("move")
		w.Key("DestinationPath")
		w.StrP(v.DestinationPath)
		w.Key("WaitForCompletion")
		w.Bool(v.WaitForCompletion)
	case *SetUploadLimitAction:
		w.Str("set_upload_limit")
		w.Key("LimitBytesPerSec")
		w.Int(v.LimitBytesPerSec)
	case *SetDownloadLimitAction:
		w.Str("set_download_limit")
		w.Key("LimitBytesPerSec")
		w.Int(v.LimitBytesPerSec)
	case *StartTorrentAction:
		w.Str("start")
	case *StopTorrentAction:
		w.Str("stop")
	case *ExportTorrentAction:
		w.Str("export_torrent")
		w.Key("DestinationPath")
		w.StrP(v.DestinationPath)
		w.Key("Layout")
		writeEnum(w, int(v.Layout), TorrentExportLayoutNames)
	}
	w.EndObject()
}

// SerializeActions returns the compact JSON of a list.
func SerializeActions(list []ActionDefinition) string {
	w := jsonx.NewWriter(false)
	if list == nil {
		w.Null()
		return w.String()
	}
	w.StartArray()
	for _, a := range list {
		WriteAction(w, a)
	}
	w.EndArray()
	return w.String()
}
