package engine

import (
	"github.com/jgarza9788/torrentruler/internal/dtparse"
	"sort"
	"strconv"
	"strings"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

// Param is one bound parameter: name ($pN) and value (int64, float64 or string).
type Param struct {
	Name  string
	Value any
}

// CompiledQuery is the compiled SQL and its parameters in binding order.
type CompiledQuery struct {
	SQL    string
	Params []Param
}

// ToDisplaySQL writes every parameter into the SQL as a literal (longest names first).
func (q *CompiledQuery) ToDisplaySQL() string {
	sql := q.SQL
	ps := append([]Param(nil), q.Params...)
	// OrderByDescending(name length) is a stable sort.
	sort.SliceStable(ps, func(i, j int) bool { return len(ps[i].Name) > len(ps[j].Name) })
	for _, p := range ps {
		sql = strings.ReplaceAll(sql, p.Name, displayLiteral(p.Value))
	}
	return sql
}

func displayLiteral(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case bool:
		if x {
			return "1"
		}
		return "0"
	case string:
		return "'" + strings.ReplaceAll(x, "'", "''") + "'"
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return jsonx.FormatDouble(x)
	}
	return "''"
}

type compileCtx struct {
	paramCounter int
	aliasCounter int
	params       []Param
}

func (c *compileCtx) addParam(v any) string {
	name := "$p" + strconv.Itoa(c.paramCounter)
	c.paramCounter++
	c.params = append(c.params, Param{name, v})
	return name
}

func (c *compileCtx) nextAlias(prefix string) string {
	a := prefix + strconv.Itoa(c.aliasCounter)
	c.aliasCounter++
	return a
}

const anchorAlias = "t"

type scope struct {
	typ      *SourceTypeDefinition
	instance string
	alias    string
}

func (s scope) isAnchor() bool {
	return s.typ.Correlation == CorrelationAnchor && s.alias == anchorAlias
}
func (s scope) source() string { return s.typ.TypeKey + "." + s.instance }

// FormatError is a FormatException (e.g. JsonElement.GetInt64 on a non-integer).
type FormatError struct{ Msg string }

func (e *FormatError) Error() string { return e.Msg }

// Compile is ConditionSqlCompiler.Compile.
func Compile(root domain.ConditionNode, resolution *FieldResolutionContext, targetInstanceIDs []int) (*CompiledQuery, error) {
	anchorType, _ := CatalogType(domain.TypeKey(domain.AnchorType))
	ctx := &compileCtx{}
	sc := scope{anchorType, domain.Wildcard, anchorAlias}
	pred, err := compileNode(root, sc, resolution, ctx)
	if err != nil {
		return nil, err
	}
	where := []string{"(" + pred + ")"}
	if len(targetInstanceIDs) > 0 {
		var ph []string
		for _, id := range targetInstanceIDs {
			ph = append(ph, ctx.addParam(id))
		}
		where = append(where, anchorAlias+".instance_id IN ("+strings.Join(ph, ",")+")")
	}
	sql := "SELECT DISTINCT " + anchorAlias + ".instance_id AS instance_id, " + anchorAlias + ".hash AS torrent_hash " +
		"FROM " + anchorType.TableName + " " + anchorAlias + " WHERE " + strings.Join(where, " AND ")
	return &CompiledQuery{SQL: sql, Params: ctx.params}, nil
}

func compileNode(node domain.ConditionNode, sc scope, res *FieldResolutionContext, ctx *compileCtx) (string, error) {
	switch n := node.(type) {
	case *domain.GroupNode:
		return compileGroup(n, sc, res, ctx)
	case *domain.NotNode:
		inner, err := compileNode(n.Child, sc, res, ctx)
		if err != nil {
			return "", err
		}
		return "NOT (" + inner + ")", nil
	case *domain.ComparisonNode:
		return compileComparison(n, sc, res, ctx)
	case *domain.ExistsNode:
		return compileExists(n, sc, res, ctx)
	}
	return "", NullRefError{}
}

func compileGroup(g *domain.GroupNode, sc scope, res *FieldResolutionContext, ctx *compileCtx) (string, error) {
	if g.Children == nil {
		return "", NullRefError{}
	}
	if len(g.Children) == 0 {
		if g.Operator == domain.And {
			return "1=1", nil
		}
		return "0=1", nil
	}
	op := " OR "
	if g.Operator == domain.And {
		op = " AND "
	}
	parts := make([]string, 0, len(g.Children))
	for _, c := range g.Children {
		s, err := compileNode(c, sc, res, ctx)
		if err != nil {
			return "", err
		}
		parts = append(parts, "("+s+")")
	}
	return strings.Join(parts, op), nil
}

func resolveType(typeKey, reference string) (*SourceTypeDefinition, error) {
	if t, ok := CatalogType(typeKey); ok {
		return t, nil
	}
	return nil, compileErr("Unknown source type '" + typeKey + "' in '" + reference + "'. Valid types: " + strings.Join(CatalogTypeKeys, ", ") + ".")
}

func compileComparison(c *domain.ComparisonNode, sc scope, res *FieldResolutionContext, ctx *compileCtx) (string, error) {
	key, perr := ParseFieldKey(c.Field)
	if perr != "" {
		return "", compileErr(perr)
	}
	field := domain.Str(c.Field)
	typ, err := resolveType(key.Type, field)
	if err != nil {
		return "", err
	}
	fd, ok := typ.Fields.Get(key.Field)
	if !ok {
		return "", compileErr("Unknown field '" + key.Field + "' for source type '" + key.Type + "'. Available: " + strings.Join(typ.Fields.SortedKeys(), ", ") + ".")
	}
	if err := validateInstance(key.Type, key.Instance, res); err != nil {
		return "", err
	}
	if !sc.isAnchor() {
		if key.Source() != sc.source() {
			return "", compileErr("Field '" + field + "' does not belong to this check's source '" + sc.source() + "'.")
		}
		if fd.IsAggregate() {
			return "", compileErr("'" + field + "' is an aggregate over all matching rows; use it on its own rather than inside a related-source check.")
		}
		kindClause := ""
		if fd.KindFilter != "" {
			kindClause = sc.alias + ".kind = " + ctx.addParam(fd.KindFilter) + " AND "
		}
		expr, err := fd.ResolveRow(sc.alias)
		if err != nil {
			return "", err
		}
		op, err := compileOperator(expr, fd.ValueType, c, ctx)
		if err != nil {
			return "", err
		}
		return kindClause + "(" + op + ")", nil
	}
	switch typ.Correlation {
	case CorrelationAnchor:
		return compileAnchorComparison(c, key, fd, res, ctx)
	case CorrelationPathKey:
		if fd.IsAggregate() {
			return compileAggregateComparison(c, key, typ, fd, ctx)
		}
		return compileCorrelatedComparison(c, key, typ, fd, ctx)
	case CorrelationStandalone:
		return compileStandaloneComparison(c, key, typ, fd, ctx)
	}
	return "", compileErr("Source type '" + key.Type + "' cannot be compared against.")
}

func compileAnchorComparison(c *domain.ComparisonNode, key FieldKey, fd *FieldDefinition, res *FieldResolutionContext, ctx *compileCtx) (string, error) {
	expr, err := fd.ResolveRow(anchorAlias)
	if err != nil {
		return "", err
	}
	if key.IsWildcardInstance() {
		return compileOperator(expr, fd.ValueType, c, ctx)
	}
	instanceParam := ctx.addParam(canonicalName(key, res))
	pred, err := compileOperator(expr, fd.ValueType, c, ctx)
	if err != nil {
		return "", err
	}
	return anchorAlias + ".instance = " + instanceParam + " AND (" + pred + ")", nil
}

func compileCorrelatedComparison(c *domain.ComparisonNode, key FieldKey, typ *SourceTypeDefinition, fd *FieldDefinition, ctx *compileCtx) (string, error) {
	alias := ctx.nextAlias(typ.AliasPrefix)
	where := correlationClauses(key, alias, ctx, fd)
	expr, err := fd.ResolveRow(alias)
	if err != nil {
		return "", err
	}
	op, err := compileOperator(expr, fd.ValueType, c, ctx)
	if err != nil {
		return "", err
	}
	where = append(where, "("+op+")")
	return "EXISTS (SELECT 1 FROM " + typ.TableName + " " + alias + " WHERE " + strings.Join(where, " AND ") + ")", nil
}

func compileAggregateComparison(c *domain.ComparisonNode, key FieldKey, typ *SourceTypeDefinition, fd *FieldDefinition, ctx *compileCtx) (string, error) {
	alias := ctx.nextAlias(typ.AliasPrefix)
	where := correlationClauses(key, alias, ctx, fd)
	aggExpr, err := fd.ResolveAggregate(alias)
	if err != nil {
		return "", err
	}
	inner := "(SELECT " + aggExpr + " FROM " + typ.TableName + " " + alias + " WHERE " + strings.Join(where, " AND ") + ")"
	expr := inner
	if fd.AggregateWrapper != "" {
		expr = strings.ReplaceAll(fd.AggregateWrapper, "{inner}", inner)
	}
	return compileOperator(expr, fd.ValueType, c, ctx)
}

func compileStandaloneComparison(c *domain.ComparisonNode, key FieldKey, typ *SourceTypeDefinition, fd *FieldDefinition, ctx *compileCtx) (string, error) {
	alias := ctx.nextAlias(typ.AliasPrefix)
	var where []string
	if !key.IsWildcardInstance() {
		where = append(where, alias+".instance = "+ctx.addParam(key.Instance))
	}
	expr, err := fd.ResolveRow(alias)
	if err != nil {
		return "", err
	}
	op, err := compileOperator(expr, fd.ValueType, c, ctx)
	if err != nil {
		return "", err
	}
	where = append(where, "("+op+")")
	return "EXISTS (SELECT 1 FROM " + typ.TableName + " " + alias + " WHERE " + strings.Join(where, " AND ") + ")", nil
}

func compileExists(e *domain.ExistsNode, sc scope, res *FieldResolutionContext, ctx *compileCtx) (string, error) {
	if !sc.isAnchor() {
		return "", compileErr("A related-source check cannot be nested inside another one.")
	}
	typeKey, instance, serr := ParseSource(e.Source)
	if serr != "" {
		return "", compileErr(serr)
	}
	source := domain.Str(e.Source)
	typ, err := resolveType(typeKey, source)
	if err != nil {
		return "", err
	}
	if typ.Correlation == CorrelationAnchor {
		return "", compileErr("'" + source + "' is the torrent itself; compare its fields directly rather than through a related-source check.")
	}
	if err := validateInstance(typeKey, instance, res); err != nil {
		return "", err
	}
	alias := ctx.nextAlias(typ.AliasPrefix)
	instanceParam := ""
	if instance != domain.Wildcard {
		instanceParam = ctx.addParam(instance)
	}
	inner, err := compileNode(e.Condition, scope{typ, instance, alias}, res, ctx)
	if err != nil {
		return "", err
	}
	var where []string
	if typ.Correlation == CorrelationPathKey {
		where = append(where, alias+".path_key = "+anchorAlias+".path_key")
	}
	if instanceParam != "" {
		where = append(where, alias+".instance = "+instanceParam)
	}
	where = append(where, "("+inner+")")
	prefix := "EXISTS"
	if e.Negate {
		prefix = "NOT EXISTS"
	}
	return prefix + " (SELECT 1 FROM " + typ.TableName + " " + alias + " WHERE " + strings.Join(where, " AND ") + ")", nil
}

func correlationClauses(key FieldKey, alias string, ctx *compileCtx, fd *FieldDefinition) []string {
	where := []string{alias + ".path_key = " + anchorAlias + ".path_key"}
	if !key.IsWildcardInstance() {
		where = append(where, alias+".instance = "+ctx.addParam(key.Instance))
	}
	if fd.KindFilter != "" {
		where = append(where, alias+".kind = "+ctx.addParam(fd.KindFilter))
	}
	return where
}

func validateInstance(typeKey, instance string, res *FieldResolutionContext) error {
	if instance == domain.Wildcard || !res.ValidatesInstances {
		return nil
	}
	configured := res.NamesFor(typeKey)
	for _, n := range configured {
		if domain.EqualsIgnoreCase(n, instance) {
			return nil
		}
	}
	if actual, ok := res.TypeOf(instance); ok {
		return compileErr("'" + instance + "' is a " + actual + " instance, not a " + typeKey + " instance.")
	}
	known := "(none configured)"
	if len(configured) > 0 {
		known = strings.Join(configured, ", ")
	}
	return compileErr("No " + typeKey + " instance named '" + instance + "'. Configured: " + known + ". Use '" + typeKey + "." + domain.Wildcard + "' to match any.")
}

func canonicalName(key FieldKey, res *FieldResolutionContext) string {
	for _, n := range res.NamesFor(key.Type) {
		if domain.EqualsIgnoreCase(n, key.Instance) {
			return n
		}
	}
	return key.Instance
}

func compileOperator(expr string, vt FieldValueType, c *domain.ComparisonNode, ctx *compileCtx) (string, error) {
	field := domain.Str(c.Field)
	switch c.Operator {
	case domain.OpIsNull:
		return expr + " IS NULL", nil
	case domain.OpIsNotNull:
		return expr + " IS NOT NULL", nil
	case domain.OpIn, domain.OpNotIn:
		if c.Value == nil || c.Value.Kind != jsonx.KindArray {
			return "", compileErr("Field '" + field + "': " + c.Operator.String() + " requires an array value.")
		}
		var ph []string
		for _, item := range c.Value.Items {
			v, err := convertValue(item, vt, field)
			if err != nil {
				return "", err
			}
			ph = append(ph, ctx.addParam(v))
		}
		if len(ph) == 0 {
			if c.Operator == domain.OpIn {
				return "0=1", nil
			}
			return "1=1", nil
		}
		op := "NOT IN"
		if c.Operator == domain.OpIn {
			op = "IN"
		}
		return expr + " " + op + " (" + strings.Join(ph, ",") + ")", nil
	case domain.OpContains:
		if vt != TypeText {
			return "", compileErr("Field '" + field + "': Contains only applies to text fields.")
		}
		v, err := requireScalarString(c)
		if err != nil {
			return "", err
		}
		return expr + " LIKE " + ctx.addParam("%"+v+"%"), nil
	case domain.OpLike, domain.OpNotLike:
		v, err := requireScalarString(c)
		if err != nil {
			return "", err
		}
		p := ctx.addParam(v)
		op := "NOT LIKE"
		if c.Operator == domain.OpLike {
			op = "LIKE"
		}
		return expr + " " + op + " " + p, nil
	case domain.OpMatches, domain.OpNotMatches:
		if vt != TypeText {
			return "", compileErr("Field '" + field + "': " + c.Operator.String() + " only applies to text fields.")
		}
		v, err := requireScalarString(c)
		if err != nil {
			return "", err
		}
		p := ctx.addParam(v)
		op := "NOT REGEXP"
		if c.Operator == domain.OpMatches {
			op = "REGEXP"
		}
		return expr + " " + op + " " + p, nil
	}
	var sqlOp string
	switch c.Operator {
	case domain.OpEq:
		sqlOp = "="
	case domain.OpNe:
		sqlOp = "!="
	case domain.OpGt:
		sqlOp = ">"
	case domain.OpGte:
		sqlOp = ">="
	case domain.OpLt:
		sqlOp = "<"
	case domain.OpLte:
		sqlOp = "<="
	default:
		return "", compileErr("Unsupported operator " + c.Operator.String() + ".")
	}
	if c.Value == nil {
		return "", compileErr("Field '" + field + "': operator " + c.Operator.String() + " requires a value.")
	}
	v, err := convertValue(c.Value, vt, field)
	if err != nil {
		return "", err
	}
	return expr + " " + sqlOp + " " + ctx.addParam(v), nil
}

func requireScalarString(c *domain.ComparisonNode) (string, error) {
	if c.Value == nil || c.Value.Kind != jsonx.KindString {
		return "", compileErr("Field '" + domain.Str(c.Field) + "': " + c.Operator.String() + " requires a string value.")
	}
	if c.Value.StrErr != "" {
		return "", dotnet.InvalidOperation(c.Value.StrErr)
	}
	return c.Value.Str, nil
}

// FormatExceptionMessage is FormatException's default message.
const FormatExceptionMessage = "One of the identified items was in an invalid format."

func convertValue(v *jsonx.Element, vt FieldValueType, fieldKey string) (any, error) {
	switch {
	case vt == TypeInteger && v.Kind == jsonx.KindNumber:
		n, ok := jsonx.ParseIntToken(v.Raw, 64)
		if !ok {
			return nil, &FormatError{FormatExceptionMessage}
		}
		return n, nil
	case vt == TypeReal && v.Kind == jsonx.KindNumber:
		f, ok := jsonx.ParseDoubleToken(v.Raw)
		if !ok {
			return nil, &FormatError{FormatExceptionMessage}
		}
		return f, nil
	case vt == TypeBoolean && (v.Kind == jsonx.KindTrue || v.Kind == jsonx.KindFalse):
		if v.Kind == jsonx.KindTrue {
			return int64(1), nil
		}
		return int64(0), nil
	case (vt == TypeDateTime || vt == TypeText) && v.Kind == jsonx.KindString && v.StrErr != "":
		return nil, dotnet.InvalidOperation(v.StrErr)
	case vt == TypeDateTime && v.Kind == jsonx.KindString:
		if o, ok := dtparse.TryParseOffset(v.Str, dtparse.AssumeUniversal); ok {
			return dotnet.FormatO(o.Time()), nil
		}
	case vt == TypeText && v.Kind == jsonx.KindString:
		return v.Str, nil
	}
	return nil, compileErr("Field '" + fieldKey + "': value does not match the expected type " + vt.String() + ".")
}

func (e *FormatError) ExceptionType() string { return "FormatException" }
