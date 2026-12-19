package web

import (
	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/engine"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

// actionResult is a deserialized ActionResult (TorrentHash/ActionType may be null).
type actionResult struct {
	InstanceID  int
	TorrentHash *string
	ActionType  *string
	Outcome     engine.ActionOutcome
	Error       *string
}

// readActionResults is JsonSerializer.Deserialize<List<ActionResult>>(json) with default
// options: a nil list for "null", nil entries for null elements; any error is a JsonException.
func readActionResults(json string) (list []*actionResult, isNull bool, err error) {
	d := jsonx.NewDec([]byte(json))
	if err := d.Begin(); err != nil {
		return nil, false, err
	}
	if d.Tok() == jsonx.TokNull {
		return nil, true, d.End()
	}
	if d.Tok() != jsonx.TokStartArray {
		return nil, false, d.CannotConvert("List<ActionResult>")
	}
	list = []*actionResult{}
	for {
		if err := d.Next(); err != nil {
			return nil, false, err
		}
		if d.Tok() == jsonx.TokEndArray {
			break
		}
		r, err := readActionResult(d)
		if err != nil {
			return nil, false, err
		}
		list = append(list, r)
	}
	return list, false, d.End()
}

func readActionResult(d *jsonx.Dec) (*actionResult, error) {
	switch d.Tok() {
	case jsonx.TokNull:
		return nil, nil
	case jsonx.TokStartObject:
	default:
		return nil, d.CannotConvert("ActionResult")
	}
	r := &actionResult{}
	var seen [4]bool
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
		switch name {
		case "InstanceId":
			var v int64
			v, err = d.ReadInt(32, "System.Int32")
			r.InstanceID, seen[0] = int(v), true
		case "TorrentHash":
			r.TorrentHash, err = d.ReadString()
			seen[1] = true
		case "ActionType":
			r.ActionType, err = d.ReadString()
			seen[2] = true
		case "Outcome":
			var v int64
			v, err = d.ReadInt(32, "ActionOutcome")
			r.Outcome, seen[3] = engine.ActionOutcome(v), true
		case "Error":
			r.Error, err = d.ReadString()
		default:
			err = d.Skip()
		}
		if err != nil {
			return nil, err
		}
	}
	for _, s := range seen {
		if !s {
			return nil, jsonx.FailBare("JSON deserialization for type 'ActionResult' was missing required properties.")
		}
	}
	return r, nil
}

var _ = domain.RunSuccess
