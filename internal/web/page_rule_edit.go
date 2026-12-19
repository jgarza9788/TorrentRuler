package web

import (
	"sort"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/engine"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
	"github.com/jgarza9788/torrentruler/internal/snapshot"
)

var (
	reID       = &field{name: "Id", typ: ftNullInt}
	reName     = &field{name: "Name", typ: ftString, validators: []validator{{kind: vRequired}}}
	reDesc     = &field{name: "Description", typ: ftNullString}
	reEnabled  = &field{name: "Enabled", typ: ftBool}
	rePriority = &field{name: "Priority", typ: ftInt}
	reStop     = &field{name: "StopOnMatch", display: "Stop processing lower-priority rules for a matched torrent", typ: ftBool}
	reDryRun   = &field{name: "DryRun", display: "Dry-run (preview only for this rule)", typ: ftBool}
	reCron     = &field{name: "CronExpression", display: "Cron expression", typ: ftString, validators: []validator{{kind: vRequired}}}
	reTZ       = &field{name: "TimeZoneId", typ: ftString, validators: []validator{{kind: vRequired}}}
	reTargets  = &field{name: "TargetInstanceIds", display: "Target qBittorrent instances", typ: ftIntList}
	reUseAdv   = &field{name: "UseAdvancedSql", typ: ftBool}
	reAdvSQL   = &field{name: "AdvancedSql", display: "Query", typ: ftNullString}
	reCond     = &field{name: "ConditionTreeJson", typ: ftString}
	reActions  = &field{name: "ActionsJson", typ: ftString}
)

var ruleEditFields = []*field{reID, reName, reDesc, reEnabled, rePriority, reStop, reDryRun, reCron, reTZ, reTargets, reUseAdv, reAdvSQL, reCond, reActions}

// ruleInput is EditModel.InputModel. Strings are nil when model binding set them to null.
type ruleInput struct {
	id                       *int
	name                     *string
	description              *string
	enabled                  bool
	priority                 int
	stopOnMatch, dryRun      bool
	cron, tz                 *string
	targets                  []int
	useAdv                   bool
	advSQL                   *string
	conditionJSON, actionsJS *string
}

func newRuleInput() ruleInput {
	return ruleInput{name: sp(""), enabled: true, cron: sp("0 3 * * *"), tz: sp("UTC"), targets: []int{},
		conditionJSON: sp(`{"kind":"group","Operator":"And","Children":[]}`), actionsJS: sp("[]")}
}

type ruleEditState struct {
	in               ruleInput
	qbtInstances     []*domain.Instance
	allInstances     []*domain.Instance
	storagePathNames []string
}

func strAny(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func (in *ruleInput) value(f *field) any {
	switch f {
	case reID:
		if in.id == nil {
			return nil
		}
		return int64(*in.id)
	case reName:
		return strAny(in.name)
	case reDesc:
		return strAny(in.description)
	case reEnabled:
		return in.enabled
	case rePriority:
		return int64(in.priority)
	case reStop:
		return in.stopOnMatch
	case reDryRun:
		return in.dryRun
	case reCron:
		return strAny(in.cron)
	case reTZ:
		return strAny(in.tz)
	case reTargets:
		return in.targets
	case reUseAdv:
		return in.useAdv
	case reAdvSQL:
		return strAny(in.advSQL)
	case reCond:
		return strAny(in.conditionJSON)
	case reActions:
		return strAny(in.actionsJS)
	}
	return nil
}

func setStr(dst **string) func(boundValue) {
	return func(v boundValue) {
		if v.isNil {
			*dst = nil
			return
		}
		s := v.s
		*dst = &s
	}
}

// bindIntListProp is the collection binder for a List<int> property: unset when the key has no
// values (the initializer's list stays).
func (b *binder) bindIntListProp(key string) ([]int, bool) {
	vals, ok := b.vp.values(key)
	if !ok {
		return nil, false
	}
	b.ms.setValue(key, vals)
	out := []int{}
	for _, s := range vals {
		if isWhiteOnly(s) {
			continue
		}
		v, ok := int32Converter(s)
		if !ok {
			// The element's metadata (int) has no display name: the short form of the message.
			b.ms.AddError(key, "The value '"+s+"' is not valid.")
			continue
		}
		out = append(out, int(v))
	}
	return out, true
}

func (st *ruleEditState) bindInput(x *Ctx) {
	in := &st.in
	props := []propBinding{
		{f: reID, get: func() any { return in.value(reID) }, set: func(v boundValue) {
			if v.isNil {
				in.id = nil
			} else {
				i := int(v.i)
				in.id = &i
			}
		}},
		{f: reName, get: func() any { return in.value(reName) }, set: setStr(&in.name)},
		{f: reDesc, get: func() any { return in.value(reDesc) }, set: setStr(&in.description)},
		{f: reEnabled, get: func() any { return in.enabled }, set: func(v boundValue) { in.enabled = v.b }},
		{f: rePriority, get: func() any { return int64(in.priority) }, set: func(v boundValue) { in.priority = int(v.i) }},
		{f: reStop, get: func() any { return in.stopOnMatch }, set: func(v boundValue) { in.stopOnMatch = v.b }},
		{f: reDryRun, get: func() any { return in.dryRun }, set: func(v boundValue) { in.dryRun = v.b }},
		{f: reCron, get: func() any { return in.value(reCron) }, set: setStr(&in.cron)},
		{f: reTZ, get: func() any { return in.value(reTZ) }, set: setStr(&in.tz)},
		{f: reTargets, get: func() any { return in.targets }},
		{f: reUseAdv, get: func() any { return in.useAdv }, set: func(v boundValue) { in.useAdv = v.b }},
		{f: reAdvSQL, get: func() any { return in.value(reAdvSQL) }, set: setStr(&in.advSQL)},
		{f: reCond, get: func() any { return in.value(reCond) }, set: setStr(&in.conditionJSON)},
		{f: reActions, get: func() any { return in.value(reActions) }, set: setStr(&in.actionsJS)},
	}
	b := x.newBinder()
	prefix := b.modelName("Input")
	for _, p := range props {
		key := join(prefix, p.f.name)
		if p.f == reTargets {
			if l, ok := b.bindIntListProp(key); ok {
				in.targets = l
			}
			continue
		}
		if v := b.bindSimple(key, p.f); v.set {
			p.set(v)
		}
	}
	b.validateModel(prefix, props)
}

func init() {
	registerPage(&pageDef{
		route: "/Rules/Edit", segs: []string{"Rules", "Edit"}, idParam: true,
		newState: func(x *Ctx) any {
			st := &ruleEditState{in: newRuleInput()}
			if x.R.Method != "GET" && x.R.Method != "HEAD" {
				st.bindInput(x)
			}
			return st
		},
		handlers: []handlerDef{
			{method: "GET", fn: ruleEditGet},
			{method: "POST", name: "Save", fn: ruleEditSave},
			{method: "POST", name: "PreviewCondition", fn: ruleEditPreviewCondition},
			{method: "POST", name: "DryRun", fn: ruleEditDryRun},
			{method: "POST", name: "ValidateAdvancedSql", fn: ruleEditValidateSQL},
			{method: "POST", name: "PreviewSchedule", fn: ruleEditPreviewSchedule},
		},
	})
	pageRenderers["/Rules/Edit"] = renderRuleEdit
}

// bindParamNullInt binds an int? handler parameter.
func (b *binder) bindParamNullInt(name string) *int {
	f := &field{name: name, display: name, typ: ftNullInt}
	v := b.bindSimple(b.modelName(name), f)
	if !v.set || v.isNil {
		return nil
	}
	i := int(v.i)
	return &i
}

func ruleEditGet(x *Ctx, sti any) error {
	st := sti.(*ruleEditState)
	b := x.newBinder()
	id := b.bindParamNullInt("id")
	sql := b.bindParamString("sql")
	if id == nil {
		st.in.useAdv = sql != nil && !domain.IsNullOrWhiteSpace(*sql)
		if st.in.useAdv {
			st.in.advSQL = sql
		} else {
			st.in.advSQL = sp(domain.AdvancedSQLNewRule)
		}
		s, err := x.S.Store.Settings(x.Ctx)
		if err != nil {
			return err
		}
		st.in.tz = sp(s.TimeZoneID)
	} else {
		rule, err := x.S.Store.RuleByID(x.Ctx, *id)
		if err != nil {
			return err
		}
		if rule == nil {
			return x.notFound()
		}
		targets, isNull, err := domain.ParseIntList(rule.TargetInstanceIDsJSON)
		if err != nil {
			return err
		}
		if isNull || targets == nil {
			targets = []int{}
		}
		rid := rule.ID
		st.in = ruleInput{id: &rid, name: sp(rule.Name), description: rule.Description, enabled: rule.Enabled,
			priority: rule.Priority, stopOnMatch: rule.StopOnMatch, dryRun: rule.DryRun, cron: sp(rule.CronExpression),
			tz: sp(rule.TimeZoneID), targets: targets, useAdv: rule.UseAdvancedSQL, advSQL: rule.AdvancedSQL,
			conditionJSON: sp(rule.ConditionTreeJSON), actionsJS: sp(rule.ActionsJSON)}
	}
	if err := st.loadReferenceData(x); err != nil {
		return err
	}
	return x.renderPage(pageByRoute("/Rules/Edit"), st)
}

func (st *ruleEditState) loadReferenceData(x *Ctx) error {
	all, err := x.S.Store.InstancesByName(x.Ctx)
	if err != nil {
		return err
	}
	st.allInstances = all
	st.qbtInstances = nil
	for _, i := range all {
		if i.SourceType == domain.Qbittorrent {
			st.qbtInstances = append(st.qbtInstances, i)
		}
	}
	names, err := x.S.Store.StoragePathNames(x.Ctx, true)
	if err != nil {
		return err
	}
	st.storagePathNames = names
	return nil
}

// jsonDeserializeNullArg is what JsonSerializer.Deserialize(null) throws.
func jsonDeserializeNullArg() error {
	return dotnet.NewException("ArgumentNullException", "Value cannot be null. (Parameter 'json')")
}

func ruleEditSave(x *Ctx, sti any) error {
	st := sti.(*ruleEditState)
	in := &st.in
	cr, err := engine.ValidateCron(in.cron, in.tz)
	if err != nil {
		return err
	}
	if !cr.IsValid {
		x.ms.AddError("Input.CronExpression", strOrEmpty(cr.ErrorMessage))
	}
	if in.useAdv {
		if in.advSQL == nil || domain.IsNullOrWhiteSpace(*in.advSQL) {
			x.ms.AddError("Input.AdvancedSql", "Advanced SQL cannot be empty.")
		} else {
			snap, err := snapshot.New()
			if err != nil {
				return err
			}
			v, err := engine.ValidateAdvancedSQL(snap, *in.advSQL, engine.Lenient)
			snap.Close()
			if err != nil {
				return err
			}
			if !v.IsValid {
				x.ms.AddError("Input.AdvancedSql", v.ErrorMessage)
			}
		}
	} else {
		err := func() error {
			if in.conditionJSON == nil {
				return jsonDeserializeNullArg()
			}
			tree, err := domain.ParseConditionNode(*in.conditionJSON)
			if err != nil {
				return err
			}
			if tree == nil {
				return dotnet.InvalidOperation("Condition cannot be empty.")
			}
			_, err = engine.Compile(tree, engine.Lenient, nil)
			return err
		}()
		if err != nil {
			x.ms.AddError("Input.ConditionTreeJson", "Condition is invalid: "+err.Error())
		}
	}
	var actions []domain.ActionDefinition
	actionsNull := true
	func() {
		if in.actionsJS == nil {
			x.ms.AddError("Input.ActionsJson", "Actions are invalid: "+jsonDeserializeNullArg().Error())
			return
		}
		l, isNull, err := domain.ParseActions(*in.actionsJS)
		if err != nil {
			x.ms.AddError("Input.ActionsJson", "Actions are invalid: "+err.Error())
			return
		}
		actions, actionsNull = l, isNull
	}()
	if actionsNull || len(actions) == 0 {
		x.ms.AddError("Input.ActionsJson", "At least one action is required.")
	}
	p := pageByRoute("/Rules/Edit")
	if !x.ms.IsValid() {
		if err := st.loadReferenceData(x); err != nil {
			return err
		}
		return x.renderPage(p, st)
	}
	now := dotnet.TruncateTicks(dotnet.UtcNow())
	w := x.S.Store.Begin()
	var rule *domain.Rule
	var orig domain.Rule
	if in.id != nil {
		existing, err := x.S.Store.RuleByID(x.Ctx, *in.id)
		if err != nil {
			return err
		}
		if existing == nil {
			return x.notFound()
		}
		rule = existing
		orig = *existing
	} else {
		rule = &domain.Rule{TargetInstanceIDsJSON: "[]", CreatedAt: now}
	}
	rule.Name = strOrEmpty(in.name)
	rule.Description = in.description
	rule.Enabled = in.enabled
	rule.Priority = in.priority
	rule.StopOnMatch = in.stopOnMatch
	rule.DryRun = in.dryRun
	rule.CronExpression = strOrEmpty(in.cron)
	rule.TimeZoneID = strOrEmpty(in.tz)
	rule.UseAdvancedSQL = in.useAdv
	rule.AdvancedSQL = in.advSQL
	rule.ConditionTreeJSON = strOrEmpty(in.conditionJSON)
	rule.ActionsJSON = strOrEmpty(in.actionsJS)
	rule.TargetInstanceIDsJSON = intListJSON(in.targets)
	rule.UpdatedAt = now
	if in.id != nil {
		w.UpdateRule(&orig, rule)
	} else {
		w.InsertRule(rule)
	}
	if err := w.Save(x.Ctx); err != nil {
		return err
	}
	x.addToast("success", "Saved rule \""+rule.Name+"\".", nil)
	return x.redirect(x.pageURL("/Rules/Index", ""))
}

func intListJSON(l []int) string {
	w := jsonx.NewWriter(false)
	w.StartArray()
	for _, v := range l {
		w.Int(int64(v))
	}
	w.EndArray()
	return w.String()
}

func ruleEditPreviewCondition(x *Ctx, sti any) error {
	st := sti.(*ruleEditState)
	in := &st.in
	sqlText, err := func() (string, error) {
		if in.conditionJSON == nil {
			return "", jsonDeserializeNullArg()
		}
		tree, err := domain.ParseConditionNode(*in.conditionJSON)
		if err != nil {
			return "", err
		}
		if tree == nil {
			return "", dotnet.InvalidOperation("Condition is empty.")
		}
		var targets []int
		if len(in.targets) > 0 {
			targets = in.targets
		}
		res, err := engine.FieldContext(x.Ctx, x.S.Store)
		if err != nil {
			return "", err
		}
		q, err := engine.Compile(tree, res, targets)
		if err != nil {
			return "", err
		}
		return q.ToDisplaySQL(), nil
	}()
	if err != nil {
		if dotnet.IsA(err, "OperationCanceledException") {
			return err
		}
		x.status = 400
		return x.content("Invalid condition: "+err.Error(), "text/plain")
	}
	return x.content(sqlText, "text/plain")
}

func ruleEditDryRun(x *Ctx, sti any) error {
	in := &sti.(*ruleEditState).in
	draft := engine.RuleDraft{ConditionTreeJSON: strOrEmpty(in.conditionJSON), UseAdvancedSQL: in.useAdv,
		AdvancedSQL: in.advSQL, ActionsJSON: strOrEmpty(in.actionsJS), TargetInstanceIDs: in.targets}
	preview := x.S.Svc.NewRunner().DryRun(x.Ctx, draft)
	return x.partial(func(w *hw) { w.dryRunResult(preview) })
}

func ruleEditValidateSQL(x *Ctx, sti any) error {
	in := &sti.(*ruleEditState).in
	snap, err := x.S.Svc.NewRunner().BuildSandboxSnapshot(x.Ctx)
	if err != nil {
		return err
	}
	defer snap.Close()
	res, err := engine.FieldContext(x.Ctx, x.S.Store)
	if err != nil {
		return err
	}
	preview, err := engine.PreviewAdvancedSQL(x.Ctx, snap, strOrEmpty(in.advSQL), res)
	if err != nil {
		return err
	}
	return x.partial(func(w *hw) { w.advancedSQLPreview(preview) })
}

func ruleEditPreviewSchedule(x *Ctx, sti any) error {
	in := &sti.(*ruleEditState).in
	v, err := engine.ValidateCron(in.cron, in.tz)
	if err != nil {
		return err
	}
	if !v.IsValid {
		return x.partial(func(w *hw) { w.schedulePreview(v.ErrorMessage, nil, nil) })
	}
	desc := engine.DescribeCron(in.cron)
	next, err := engine.ScheduleNextRuns(*in.cron, *in.tz, nowTicks(), 5)
	if err != nil {
		return err
	}
	d := desc + " (" + *in.tz + ")"
	return x.partial(func(w *hw) { w.schedulePreview(nil, &d, next) })
}

// ---- view helpers ----

func (st *ruleEditState) isNew() bool { return st.in.id == nil }

func (st *ruleEditState) ref(f *field) fieldRef {
	return fieldRef{name: "Input." + f.name, f: f, value: st.in.value(f), group: ruleEditFields}
}

// sourceCatalogJSON is EditModel.SourceCatalogJson.
func (st *ruleEditState) sourceCatalogJSON() string {
	w := jsonx.NewWriter(false)
	w.StartArray()
	for _, key := range engine.CatalogTypeKeys {
		t, _ := engine.CatalogType(key)
		w.StartObject()
		w.Key("type")
		w.Str(t.TypeKey)
		w.Key("label")
		w.Str(t.DisplayName)
		w.Key("correlation")
		w.Str([]string{"Anchor", "PathKey", "Standalone"}[t.Correlation])
		w.Key("isAnchor")
		w.Bool(t.Correlation == engine.CorrelationAnchor)
		w.Key("instances")
		w.StartArray()
		if t.TypeKey == domain.StorageTypeKey {
			for _, n := range st.storagePathNames {
				w.Str(n)
			}
		} else {
			for _, i := range st.allInstances {
				if domain.TypeKey(i.SourceType) == t.TypeKey {
					w.Str(i.Name)
				}
			}
		}
		w.EndArray()
		w.Key("fields")
		w.StartArray()
		fields := t.Fields.Values()
		sort.SliceStable(fields, func(i, j int) bool { return fields[i].Key < fields[j].Key })
		for _, f := range fields {
			w.StartObject()
			w.Key("key")
			w.Str(f.Key)
			w.Key("valueType")
			w.Str(f.ValueType.String())
			w.Key("isAggregate")
			w.Bool(f.IsAggregate())
			w.Key("kind")
			if f.KindFilter == "" {
				w.Null()
			} else {
				w.Str(f.KindFilter)
			}
			w.Key("description")
			w.Str(f.Description)
			w.Key("example")
			if f.ExampleValue == "" {
				w.Null()
			} else {
				w.Str(f.ExampleValue)
			}
			w.EndObject()
		}
		w.EndArray()
		w.EndObject()
	}
	w.EndArray()
	return w.String()
}

func jsonString(s string) string {
	w := jsonx.NewWriter(false)
	w.Str(s)
	return w.String()
}

func (st *ruleEditState) targetsContain(id int) bool {
	for _, t := range st.in.targets {
		if t == id {
			return true
		}
	}
	return false
}
