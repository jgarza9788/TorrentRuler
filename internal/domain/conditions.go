package domain

import (
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

// ComparisonOperator mirrors the C# enum (serialized by name).
type ComparisonOperator int

const (
	OpEq ComparisonOperator = iota
	OpNe
	OpGt
	OpGte
	OpLt
	OpLte
	OpLike
	OpNotLike
	OpContains
	OpMatches
	OpNotMatches
	OpIn
	OpNotIn
	OpIsNull
	OpIsNotNull
)

var ComparisonOperatorNames = []string{"Eq", "Ne", "Gt", "Gte", "Lt", "Lte", "Like", "NotLike", "Contains", "Matches", "NotMatches", "In", "NotIn", "IsNull", "IsNotNull"}

func (o ComparisonOperator) String() string { return enumName(int(o), ComparisonOperatorNames) }

type LogicalOperator int

const (
	And LogicalOperator = iota
	Or
)

var LogicalOperatorNames = []string{"And", "Or"}

func (o LogicalOperator) String() string { return enumName(int(o), LogicalOperatorNames) }

// ConditionNode is one of *GroupNode, *ComparisonNode, *NotNode, *ExistsNode; a nil
// ConditionNode is a JSON null.
type ConditionNode interface{ conditionNode() }

// GroupNode: Children nil means JSON null; entries may be nil.
type GroupNode struct {
	Operator LogicalOperator
	Children []ConditionNode
}

type ComparisonNode struct {
	Field    *string
	Operator ComparisonOperator
	Value    *jsonx.Element // nil when absent or null
}

type NotNode struct{ Child ConditionNode }

type ExistsNode struct {
	Source    *string
	Condition ConditionNode
	Negate    bool
}

func (*GroupNode) conditionNode()      {}
func (*ComparisonNode) conditionNode() {}
func (*NotNode) conditionNode()        {}
func (*ExistsNode) conditionNode()     {}

const conditionNodeType = "TorrentRuler.Core.Domain.Conditions.ConditionNode"

// ParseConditionNode is JsonSerializer.Deserialize<ConditionNode>(json) with default options.
func ParseConditionNode(json string) (ConditionNode, error) {
	d := jsonx.NewDec([]byte(json))
	if err := d.Begin(); err != nil {
		return nil, err
	}
	n, err := readConditionNode(d)
	if err != nil {
		return nil, err
	}
	if err := d.End(); err != nil {
		return nil, err
	}
	return n, nil
}

// readPolymorphicStart reads the discriminator of a polymorphic object whose StartObject is
// the current token, returning the id.
func readPolymorphicStart(d *jsonx.Dec, discriminator, baseType string) (string, error) {
	if err := d.Next(); err != nil {
		return "", err
	}
	if d.Tok() == jsonx.TokEndObject {
		return "", d.FailNotSupported("The JSON payload for polymorphic interface or abstract type '" + baseType + "' must specify a type discriminator.")
	}
	if d.R.StringErr() != "" {
		return "", d.CannotConvert(baseType)
	}
	name := d.R.String()
	if name != discriminator {
		return "", d.FailNotSupported("The JSON payload for polymorphic interface or abstract type '" + baseType + "' must specify a type discriminator.")
	}
	d.PushProp(discriminator)
	if err := d.Next(); err != nil {
		return "", err
	}
	var id string
	switch d.Tok() {
	case jsonx.TokString:
		id = d.R.String()
	case jsonx.TokNumber, jsonx.TokTrue, jsonx.TokFalse, jsonx.TokNull:
		id = "\x00" + d.R.RawValue()
	default:
		return "", d.CannotConvert("System.String")
	}
	d.Pop()
	// .NET reads on to the next property name (looking for more metadata) before resolving
	// the type, so that is where an unrecognized id or a duplicate discriminator is reported.
	if err := d.Next(); err != nil {
		return "", err
	}
	if d.Tok() == jsonx.TokPropertyName && d.R.String() == discriminator {
		d.PushProp(discriminator)
		return "", d.Fail("Deserialized object contains a duplicate '" + discriminator + "' metadata property.")
	}
	return id, nil
}

func unrecognized(d *jsonx.Dec, id string) error {
	if len(id) > 0 && id[0] == 0 {
		id = id[1:]
	}
	return d.Fail("Read unrecognized type discriminator id '" + id + "'.")
}

// eachProperty iterates the remaining properties of an object whose discriminator was read;
// fn handles a known property (the value's first token is current) and returns false for
// unknown ones, which are skipped.
func eachProperty(d *jsonx.Dec, discriminator string, fn func(name string) (bool, error)) error {
	for first := true; ; first = false {
		if !first {
			if err := d.Next(); err != nil {
				return err
			}
		}
		if d.Tok() == jsonx.TokEndObject {
			return nil
		}
		name := d.R.String()
		d.PushProp(name)
		if name == discriminator {
			return d.Fail("Deserialized object contains a duplicate '" + discriminator + "' metadata property.")
		}
		if err := d.Next(); err != nil {
			return err
		}
		handled, err := fn(name)
		if err != nil {
			return err
		}
		if !handled {
			if err := d.Skip(); err != nil {
				return err
			}
		}
		d.Pop()
	}
}

func missingRequired(typeName string, missing []string) error {
	s := ""
	for i, m := range missing {
		if i > 0 {
			s += ", "
		}
		s += "'" + m + "'"
	}
	return jsonx.FailBare("JSON deserialization for type '" + typeName + "' was missing required properties including: " + s + ".")
}

func readConditionNode(d *jsonx.Dec) (ConditionNode, error) {
	switch d.Tok() {
	case jsonx.TokNull:
		return nil, nil
	case jsonx.TokStartObject:
	default:
		return nil, d.CannotConvert(conditionNodeType)
	}
	id, err := readPolymorphicStart(d, "kind", conditionNodeType)
	if err != nil {
		return nil, err
	}
	switch id {
	case "group":
		n := &GroupNode{}
		var hasOp, hasChildren bool
		err = eachProperty(d, "kind", func(name string) (bool, error) {
			switch name {
			case "Operator":
				v, err := d.ReadEnum(LogicalOperatorNames, "TorrentRuler.Core.Domain.Conditions.LogicalOperator", ParseEnum)
				n.Operator = LogicalOperator(v)
				hasOp = true
				return true, err
			case "Children":
				hasChildren = true
				c, err := readNodeList(d)
				n.Children = c
				return true, err
			}
			return false, nil
		})
		if err != nil {
			return nil, err
		}
		var missing []string
		if !hasOp {
			missing = append(missing, "Operator")
		}
		if !hasChildren {
			missing = append(missing, "Children")
		}
		if missing != nil {
			return nil, missingRequired("TorrentRuler.Core.Domain.Conditions.GroupNode", missing)
		}
		return n, nil
	case "comparison":
		n := &ComparisonNode{}
		var hasField, hasOp bool
		err = eachProperty(d, "kind", func(name string) (bool, error) {
			switch name {
			case "Field":
				hasField = true
				s, err := d.ReadString()
				n.Field = s
				return true, err
			case "Operator":
				hasOp = true
				v, err := d.ReadEnum(ComparisonOperatorNames, "TorrentRuler.Core.Domain.Conditions.ComparisonOperator", ParseEnum)
				n.Operator = ComparisonOperator(v)
				return true, err
			case "Value":
				if d.Tok() == jsonx.TokNull {
					n.Value = nil
					return true, nil
				}
				e, err := d.ReadElement()
				n.Value = e
				return true, err
			}
			return false, nil
		})
		if err != nil {
			return nil, err
		}
		var missing []string
		if !hasField {
			missing = append(missing, "Field")
		}
		if !hasOp {
			missing = append(missing, "Operator")
		}
		if missing != nil {
			return nil, missingRequired("TorrentRuler.Core.Domain.Conditions.ComparisonNode", missing)
		}
		return n, nil
	case "not":
		n := &NotNode{}
		var hasChild bool
		err = eachProperty(d, "kind", func(name string) (bool, error) {
			if name == "Child" {
				hasChild = true
				c, err := readConditionNode(d)
				n.Child = c
				return true, err
			}
			return false, nil
		})
		if err != nil {
			return nil, err
		}
		if !hasChild {
			return nil, missingRequired("TorrentRuler.Core.Domain.Conditions.NotNode", []string{"Child"})
		}
		return n, nil
	case "exists":
		n := &ExistsNode{}
		var hasSource, hasCond bool
		err = eachProperty(d, "kind", func(name string) (bool, error) {
			switch name {
			case "Source":
				hasSource = true
				s, err := d.ReadString()
				n.Source = s
				return true, err
			case "Condition":
				hasCond = true
				c, err := readConditionNode(d)
				n.Condition = c
				return true, err
			case "Negate":
				b, err := d.ReadBool()
				n.Negate = b
				return true, err
			}
			return false, nil
		})
		if err != nil {
			return nil, err
		}
		var missing []string
		if !hasSource {
			missing = append(missing, "Source")
		}
		if !hasCond {
			missing = append(missing, "Condition")
		}
		if missing != nil {
			return nil, missingRequired("TorrentRuler.Core.Domain.Conditions.ExistsNode", missing)
		}
		return n, nil
	}
	return nil, unrecognized(d, id)
}

func readNodeList(d *jsonx.Dec) ([]ConditionNode, error) {
	if d.Tok() == jsonx.TokNull {
		return nil, nil
	}
	if d.Tok() != jsonx.TokStartArray {
		return nil, d.CannotConvert("System.Collections.Generic.List`1[" + conditionNodeType + "]")
	}
	out := []ConditionNode{}
	for i := 0; ; i++ {
		d.PushIndex(i)
		if err := d.Next(); err != nil {
			return nil, err
		}
		if d.Tok() == jsonx.TokEndArray {
			d.Pop()
			return out, nil
		}
		n, err := readConditionNode(d)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
		d.Pop()
	}
}
