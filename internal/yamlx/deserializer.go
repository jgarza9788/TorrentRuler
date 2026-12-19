package yamlx

import (
	"github.com/jgarza9788/torrentruler/internal/dotnet"
)

// ---- the deserializer's view of .NET types ----

// Kind classifies a Type.
type Kind int

const (
	KString   Kind = iota // System.String
	KBool                 // System.Boolean
	KInt                  // System.Int32
	KDouble               // System.Double (the !!float tag)
	KDateTime             // System.DateTime (the !!timestamp tag)
	KObject               // System.Object
	KDict                 // Dictionary<object, object> (the !!map tag, or a mapping where object is expected)
	KList                 // List<T>
	KClass                // a DTO class with a public parameterless constructor
)

// Type describes a .NET type the deserializer can meet.
type Type struct {
	Kind  Kind
	Name  string // Type.FullName
	AQN   string // Type.AssemblyQualifiedName
	Elem  *Type  // KList: the item type
	Props []Prop // KClass: the public writable properties
}

// Prop is a writable property of a KClass type. Default gives the value a new instance starts
// with (nil for null / zero).
type Prop struct {
	Name    string
	Type    *Type
	Default func() any
}

const coreLib = ", System.Private.CoreLib, Version=9.0.0.0, Culture=neutral, PublicKeyToken=7cec85d7bea7798e"

var (
	TString   = &Type{Kind: KString, Name: "System.String", AQN: "System.String" + coreLib}
	TBool     = &Type{Kind: KBool, Name: "System.Boolean", AQN: "System.Boolean" + coreLib}
	TInt      = &Type{Kind: KInt, Name: "System.Int32", AQN: "System.Int32" + coreLib}
	TDouble   = &Type{Kind: KDouble, Name: "System.Double", AQN: "System.Double" + coreLib}
	TDateTime = &Type{Kind: KDateTime, Name: "System.DateTime", AQN: "System.DateTime" + coreLib}
	TObject   = &Type{Kind: KObject, Name: "System.Object", AQN: "System.Object" + coreLib}
	TDict     = &Type{Kind: KDict, Name: "System.Collections.Generic.Dictionary`2[[System.Object" + coreLib + "],[System.Object" + coreLib + "]]"}
	TListObj  = ListOf(TObject)
)

func init() { TDict.AQN = TDict.Name + coreLib }

// ListOf is List<elem>.
func ListOf(elem *Type) *Type {
	n := "System.Collections.Generic.List`1[[" + elem.AQN + "]]"
	return &Type{Kind: KList, Name: n, AQN: n + coreLib, Elem: elem}
}

// Obj is an instance of a KClass type: property values by index.
type Obj struct {
	T    *Type
	Vals []any
}

// Get returns a property's value by name.
func (o *Obj) Get(name string) any {
	for i, p := range o.T.Props {
		if p.Name == name {
			return o.Vals[i]
		}
	}
	panic("yamlx: no property " + name)
}

// List is a List<T> instance.
type List struct {
	T     *Type
	Items []any
}

// Dict is a Dictionary<object, object> instance (its entries are never observed).
type Dict struct{}

// DateTime is a System.DateTime value.
type DateTime struct {
	Ticks int64
	Kind  int // 0 Unspecified, 1 Utc, 2 Local
}

func valueValueType(t *Type) bool {
	switch t.Kind {
	case KBool, KInt, KDouble, KDateTime:
		return true
	}
	return false
}

func defaultOf(t *Type) any {
	switch t.Kind {
	case KBool:
		return false
	case KInt:
		return int32(0)
	case KDouble:
		return float64(0)
	case KDateTime:
		return DateTime{}
	}
	return nil
}

func typeOf(v any) *Type {
	switch x := v.(type) {
	case string:
		return TString
	case bool:
		return TBool
	case int32:
		return TInt
	case float64:
		return TDouble
	case DateTime:
		return TDateTime
	case *Dict:
		return TDict
	case *List:
		return x.T
	case *Obj:
		return x.T
	}
	panic("yamlx: unknown value type")
}

// ---- promises and the alias state ----

type promise struct {
	hasValue bool
	value    any
	alias    *event
	handlers []func(any)
}

func (p *promise) set(v any) {
	if p.hasValue {
		throw(invalidOp("Value already set"))
	}
	p.hasValue = true
	p.value = v
	for _, h := range p.handlers {
		h(v)
	}
}

type aliasState struct {
	order []string
	m     map[string]*promise
}

func (a *aliasState) get(k string) (*promise, bool) { p, ok := a.m[k]; return p, ok }
func (a *aliasState) put(k string, p *promise) {
	if _, ok := a.m[k]; !ok {
		a.order = append(a.order, k)
	}
	a.m[k] = p
}

// ---- Deserializer ----

type deserializer struct {
	p     *parser
	state *aliasState // created on first use (SerializerState.Get<AliasState>)
}

func (d *deserializer) aliases() *aliasState {
	if d.state == nil {
		d.state = &aliasState{m: map[string]*promise{}}
	}
	return d.state
}

// Deserialize is IDeserializer.Deserialize(input, root) for a deserializer built with
// PascalCaseNamingConvention and IgnoreUnmatchedProperties: the root value (nil for an empty
// document) or the exception .NET would throw.
func Deserialize(input string, root *Type) (result any, err error) {
	defer catch(&err)
	d := &deserializer{p: newParser(to16(input))}
	_, hasStream := d.p.tryConsume(evStreamStart)
	_, hasDoc := d.p.tryConsume(evDocumentStart)
	if !d.p.acceptKind(evDocumentEnd) && !d.p.acceptKind(evStreamEnd) {
		result = d.deserializeValue(root)
		d.onDeserialization()
	}
	if hasDoc {
		d.p.consume(evDocumentEnd)
	}
	if hasStream {
		d.p.consume(evStreamEnd)
	}
	return result, nil
}

func (d *deserializer) onDeserialization() {
	if d.state == nil {
		return
	}
	for _, k := range d.state.order {
		if p := d.state.m[k]; !p.hasValue {
			throw(yamlErr("AnchorNotFoundException", p.alias.start, p.alias.end, "Anchor '"+p.alias.anchor+"' not found"))
		}
	}
}

// deserializeValue is AliasValueDeserializer.DeserializeValue; it returns a *promise for a
// reference to an anchor whose value is not known yet.
func (d *deserializer) deserializeValue(expected *Type) any {
	if ev, ok := d.p.tryConsume(evAlias); ok {
		pr, found := d.aliases().get(ev.anchor)
		if !found {
			throw(yamlErr("AnchorNotFoundException", ev.start, ev.end, "Alias $"+ev.anchor+" cannot precede anchor declaration"))
		}
		if !pr.hasValue {
			return pr
		}
		return pr.value
	}
	anchor := ""
	if ev := d.p.acceptNode(); ev != nil && ev.anchor != "" {
		anchor = ev.anchor
		st := d.aliases()
		if _, ok := st.get(anchor); !ok {
			st.put(anchor, &promise{alias: &event{kind: evAlias, anchor: anchor, start: emptyMark, end: emptyMark}})
		}
	}
	obj := d.nodeValue(expected)
	if anchor != "" {
		st := d.aliases()
		pr, ok := st.get(anchor)
		switch {
		case !ok:
			st.put(anchor, &promise{hasValue: true, value: obj})
		case !pr.hasValue:
			pr.set(obj)
		default:
			st.put(anchor, &promise{hasValue: true, value: obj})
		}
	}
	return obj
}

func wrapDeser(start, end Mark, inner error) error {
	return &Error{Class: "YamlException", Start: start, End: end, Msg: "Exception during deserialization", Inner: inner}
}

// nodeValue is NodeValueDeserializer.DeserializeValue.
func (d *deserializer) nodeValue(expected *Type) any {
	ev := d.p.acceptNode()
	typ := d.typeFromEvent(ev, expected)
	start, end := emptyMark, emptyMark
	if ev != nil {
		start, end = ev.start, ev.end
	}
	var result any
	handled := false
	err := try(func() {
		if v, ok := d.runDeserializers(typ); ok {
			result = changeType(v, expected)
			handled = true
		}
	})
	if err != nil {
		if isYaml(err) {
			throw(err)
		}
		throw(wrapDeser(start, end, err))
	}
	if !handled {
		throw(yamlErr("YamlException", start, end, "No node deserializer was able to deserialize the node into type "+expected.AQN))
	}
	return result
}

var tagTypes = map[string]*Type{
	"tag:yaml.org,2002:map":       TDict,
	"tag:yaml.org,2002:str":       TString,
	"tag:yaml.org,2002:bool":      TBool,
	"tag:yaml.org,2002:float":     TDouble,
	"tag:yaml.org,2002:int":       TInt,
	"tag:yaml.org,2002:timestamp": TDateTime,
}

func (d *deserializer) typeFromEvent(ev *event, cur *Type) *Type {
	// MappingNodeTypeResolver (no mappings), YamlConvertible/YamlSerializable (no such types)
	if ev != nil && ev.tag != nil {
		if t, ok := tagTypes[*ev.tag]; ok {
			return t
		}
		throw(yamlErr("YamlException", ev.start, ev.end, "Encountered an unresolved tag '"+*ev.tag+"'"))
	}
	if cur.Kind == KObject && ev != nil {
		switch ev.kind {
		case evSequenceStart:
			return TListObj
		case evMappingStart:
			return TDict
		}
	}
	return cur
}

// runDeserializers tries the node deserializers in order.
func (d *deserializer) runDeserializers(typ *Type) (any, bool) {
	// NullNodeDeserializer
	if ev := d.p.acceptNode(); ev != nil && nodeIsNull(ev) {
		d.p.skipThisAndNestedEvents()
		return nil, true
	}
	// ScalarNodeDeserializer
	if ev, ok := d.p.tryConsume(evScalar); ok {
		return d.scalar(ev, typ), true
	}
	switch typ.Kind {
	case KDict: // DictionaryNodeDeserializer
		d.dictionary()
		return &Dict{}, true
	case KList: // CollectionNodeDeserializer
		return d.collection(typ), true
	}
	// ObjectNodeDeserializer
	if _, ok := d.p.tryConsume(evMappingStart); ok {
		return d.object(typ), true
	}
	return nil, false
}

func nodeIsNull(ev *event) bool {
	if ev.tag != nil && *ev.tag == "tag:yaml.org,2002:null" {
		return true
	}
	if ev.kind == evScalar && ev.style == StylePlain && !ev.isKey {
		switch ev.value {
		case "", "~", "null", "Null", "NULL":
			return true
		}
	}
	return false
}

func (d *deserializer) scalar(ev *event, typ *Type) any {
	switch typ.Kind {
	case KBool:
		return parseYamlBool(ev.value)
	case KInt:
		return parseYamlInt(ev.value)
	case KDouble:
		f, ok := parseYamlDouble(ev.value)
		if !ok {
			throw(dotnet.NewException("FormatException", "The input string '"+ev.value+"' was not in a correct format."))
		}
		return f
	case KString:
		return ev.value
	case KDateTime:
		return parseDateTime(ev.value)
	case KObject:
		return ev.value
	}
	return changeType(ev.value, typ)
}

// dictionary is DictionaryDeserializer.Deserialize for Dictionary<object, object>. The entries
// themselves are never observed (a dictionary can only become "(Collection)" or fail to
// convert), so only the work and the failures are reproduced.
func (d *deserializer) dictionary() {
	d.p.consume(evMappingStart)
	for {
		if _, ok := d.p.tryConsume(evMappingEnd); ok {
			return
		}
		key := d.deserializeValue(TObject)
		value := d.deserializeValue(TObject)
		vp, valueIsPromise := value.(*promise)
		if kp, ok := key.(*promise); ok {
			if !valueIsPromise {
				kp.handlers = append(kp.handlers, func(v any) {
					if v == nil {
						throw(dotnet.ArgumentNull("key"))
					}
				})
				continue
			}
			hasFirst := false
			var k any
			kp.handlers = append(kp.handlers, func(v any) {
				if hasFirst {
					if v == nil {
						throw(dotnet.ArgumentNull("key"))
					}
				} else {
					k = v
					hasFirst = true
				}
			})
			vp.handlers = append(vp.handlers, func(v any) {
				if hasFirst {
					if k == nil {
						throw(dotnet.ArgumentNull("key"))
					}
				} else {
					hasFirst = true
				}
			})
			continue
		}
		if key == nil {
			throw(argException("tKey", "Empty key names are not supported yet."))
		}
		_ = vp
	}
}

// collection is CollectionNodeDeserializer for List<T>.
func (d *deserializer) collection(typ *Type) any {
	list := &List{T: typ}
	d.p.consume(evSequenceStart)
	for {
		if _, ok := d.p.tryConsume(evSequenceEnd); ok {
			return list
		}
		obj := d.deserializeValue(typ.Elem)
		if pr, ok := obj.(*promise); ok {
			index := len(list.Items)
			if valueValueType(typ.Elem) {
				list.Items = append(list.Items, defaultOf(typ.Elem))
			} else {
				list.Items = append(list.Items, nil)
			}
			pr.handlers = append(pr.handlers, func(v any) {
				list.Items[index] = changeType(v, typ.Elem)
			})
		} else {
			list.Items = append(list.Items, changeType(obj, typ.Elem))
		}
	}
}

// create is DefaultObjectFactory.Create.
func create(typ *Type) any {
	switch typ.Kind {
	case KString, KObject:
		if typ.Kind == KObject {
			return &Dict{} // unreachable: object mappings become dictionaries first
		}
		throw(dotnet.NewException("InvalidOperationException", "Failed to create an instance of type 'System.String'."))
	case KBool, KInt, KDouble, KDateTime:
		return defaultOf(typ)
	case KClass:
		o := &Obj{T: typ, Vals: make([]any, len(typ.Props))}
		for i, p := range typ.Props {
			if p.Default != nil {
				o.Vals[i] = p.Default()
			}
		}
		return o
	}
	panic("yamlx: cannot create " + typ.Name)
}

// object is ObjectNodeDeserializer (the MappingStart is already consumed).
func (d *deserializer) object(typ *Type) any {
	value := create(typ)
	obj, _ := value.(*Obj)
	for {
		if _, ok := d.p.tryConsume(evMappingEnd); ok {
			return value
		}
		key := d.p.consume(evScalar)
		err := try(func() {
			idx := -1
			if obj != nil {
				for i, p := range typ.Props {
					if p.Name == key.value {
						idx = i
						break
					}
				}
			}
			if idx < 0 {
				d.p.skipThisAndNestedEvents()
				return
			}
			prop := typ.Props[idx]
			v := d.deserializeValue(prop.Type)
			if pr, ok := v.(*promise); ok {
				pr.handlers = append(pr.handlers, func(x any) {
					obj.Vals[idx] = writeValue(changeType(x, prop.Type), prop.Type)
				})
			} else {
				obj.Vals[idx] = writeValue(changeType(v, prop.Type), prop.Type)
			}
		})
		if err != nil {
			if isYaml(err) {
				throw(err)
			}
			throw(wrapDeser(key.start, key.end, err))
		}
	}
}

// writeValue is PropertyInfo.SetValue: null assigned to a value type stores its default.
func writeValue(v any, t *Type) any {
	if v == nil && valueValueType(t) {
		return defaultOf(t)
	}
	return v
}
