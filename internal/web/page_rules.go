package web

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/engine"
	"github.com/jgarza9788/torrentruler/internal/netregex"
	"github.com/jgarza9788/torrentruler/internal/third_party/regexp2"
)

const ruleUndoKey = "qf.undo.rule"

type ruleRow struct {
	rule         *domain.Rule
	scheduleText string
	nextRun      *int64 // UTC ticks
	lastRun      *domain.RunRecord
}

var ruleFilters = [][2]string{{"enabled", "Enabled"}, {"disabled", "Disabled"}, {"dryrun", "Dry run"}, {"failed", "Failed last run"}}

// applyRuleListQuery is RuleListQuery.Apply.
func applyRuleListQuery(rows []ruleRow, sortKey *string, desc bool, filter *string) []ruleRow {
	f := ""
	if filter != nil {
		f = *filter
	}
	var filtered []ruleRow
	for _, r := range rows {
		keep := true
		switch f {
		case "enabled":
			keep = r.rule.Enabled
		case "disabled":
			keep = !r.rule.Enabled
		case "dryrun":
			keep = r.rule.DryRun
		case "failed":
			keep = r.lastRun != nil && (r.lastRun.Outcome == domain.RunFailed || r.lastRun.Outcome == domain.RunPartialFailure)
		}
		if keep {
			filtered = append(filtered, r)
		}
	}
	s := ""
	if sortKey != nil {
		s = *sortKey
	}
	byID := func(a, b ruleRow) int { return a.rule.ID - b.rule.ID }
	order := func(cmp func(a, b ruleRow) int) []ruleRow {
		out := append([]ruleRow(nil), filtered...)
		sort.SliceStable(out, func(i, j int) bool {
			c := cmp(out[i], out[j])
			if desc {
				c = -c
			}
			if c != 0 {
				return c < 0
			}
			return byID(out[i], out[j]) < 0
		})
		return out
	}
	nullsLast := func(key func(ruleRow) *int64) []ruleRow {
		var with, without []ruleRow
		for _, r := range filtered {
			if key(r) != nil {
				with = append(with, r)
			} else {
				without = append(without, r)
			}
		}
		sort.SliceStable(with, func(i, j int) bool {
			a, b := *key(with[i]), *key(with[j])
			if a != b {
				if desc {
					return a > b
				}
				return a < b
			}
			return with[i].rule.ID < with[j].rule.ID
		})
		sort.SliceStable(without, func(i, j int) bool { return without[i].rule.ID < without[j].rule.ID })
		return append(with, without...)
	}
	switch s {
	case "name":
		return order(func(a, b ruleRow) int { return dotnet.CompareOrdinalIgnoreCase(a.rule.Name, b.rule.Name) })
	case "lastRun":
		return nullsLast(func(r ruleRow) *int64 {
			if r.lastRun != nil {
				t := dotnet.Ticks(r.lastRun.StartedAt)
				return &t
			}
			if r.rule.LastRunAt != nil {
				t := dotnet.Ticks(*r.rule.LastRunAt)
				return &t
			}
			return nil
		})
	case "nextRun":
		return nullsLast(func(r ruleRow) *int64 { return r.nextRun })
	}
	return order(func(a, b ruleRow) int {
		switch {
		case a.rule.Priority < b.rule.Priority:
			return -1
		case a.rule.Priority > b.rule.Priority:
			return 1
		}
		return 0
	})
}

var (
	rlSort   = &field{name: "Sort", typ: ftNullString}
	rlDesc   = &field{name: "Desc", typ: ftBool}
	rlFilter = &field{name: "Filter", typ: ftNullString}
)

type rulesState struct {
	sort, filter *string
	desc         bool
	rows         []ruleRow
	total        int
}

func bindNullString(b *binder, f *field) *string {
	v := b.bindSimple(b.modelName(f.name), f)
	if !v.set || v.isNil {
		return nil
	}
	s := v.s
	return &s
}

func newRulesState(x *Ctx) any {
	b := x.newBinder()
	st := &rulesState{}
	st.sort = bindNullString(b, rlSort)
	if v := b.bindSimple(b.modelName("Desc"), rlDesc); v.set {
		st.desc = v.b
	}
	st.filter = bindNullString(b, rlFilter)
	return st
}

func strOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func boolStr(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

// routeValues for "new { Sort, Desc, Filter }".
func (st *rulesState) routeValues() []rv {
	return []rv{{"Sort", strOrEmpty(st.sort)}, {"Desc", boolStr(st.desc)}, {"Filter", strOrEmpty(st.filter)}}
}

func init() {
	registerPage(&pageDef{
		route: "/Rules/Index", segs: []string{"Rules", "Index"},
		newState: newRulesState,
		handlers: []handlerDef{
			{method: "GET", fn: rulesGet},
			{method: "POST", name: "Bulk", fn: rulesBulk},
			{method: "POST", name: "SetPriority", fn: rulesSetPriority},
			{method: "POST", name: "ToggleEnabled", fn: rulesToggleEnabled},
			{method: "POST", name: "Delete", fn: rulesDelete},
			{method: "POST", name: "RestoreDeleted", fn: rulesRestoreDeleted},
			{method: "POST", name: "Duplicate", fn: rulesDuplicate},
			{method: "POST", name: "RunNow", fn: rulesRunNow},
		},
	})
	pageRenderers["/Rules/Index"] = renderRules
}

func rulesGet(x *Ctx, sti any) error {
	st := sti.(*rulesState)
	rules, err := x.S.Store.AllRules(x.Ctx)
	if err != nil {
		return err
	}
	st.total = len(rules)
	lastRuns, err := x.S.Store.LastRunPerRule(x.Ctx)
	if err != nil {
		return err
	}
	now := dotnet.UtcNow()
	var rows []ruleRow
	for _, r := range rules {
		row := ruleRow{rule: r, scheduleText: engine.DescribeCron(&r.CronExpression), lastRun: lastRuns[r.ID]}
		at, err := engine.NextRunAt(r, now)
		if err != nil {
			return err
		}
		if at != nil {
			t := dotnet.Ticks(*at)
			row.nextRun = &t
		}
		rows = append(rows, row)
	}
	st.rows = applyRuleListQuery(rows, st.sort, st.desc, st.filter)
	return x.renderPage(pageByRoute("/Rules/Index"), st)
}

// handler parameter binding helpers

func (b *binder) bindParamInt(name string) int {
	f := &field{name: name, display: name, typ: ftInt}
	key := b.modelName(name)
	v := b.bindSimple(key, f)
	if !v.set {
		if _, ok := b.vp.values(key); !ok {
			// ParameterBinder: a required (non-nullable) parameter that was not bound
			b.ms.AddError(key, "The "+name+" field is required.")
		}
		return 0
	}
	return int(v.i)
}

func (b *binder) bindParamString(name string) *string {
	f := &field{name: name, display: name, typ: ftString}
	key := b.modelName(name)
	v := b.bindSimple(key, f)
	if !v.set || v.isNil {
		return nil
	}
	s := v.s
	return &s
}

// bindParamIntArray is the collection binder for an int[] parameter: every value of the key,
// converted; empty and unconvertible values are left out.
func (b *binder) bindParamIntArray(name string) []int {
	key := b.modelName(name)
	vals, ok := b.vp.values(key)
	out := []int{}
	if !ok {
		return out
	}
	b.ms.setValue(key, vals)
	for _, s := range vals {
		if isWhiteOnly(s) {
			continue
		}
		v, ok := int32Converter(s)
		if !ok {
			b.ms.AddError(key, "The value '"+s+"' is not valid.")
			continue
		}
		out = append(out, int(v))
	}
	return out
}

func rulesBulk(x *Ctx, sti any) error {
	st := sti.(*rulesState)
	b := x.newBinder()
	op := b.bindParamString("op")
	ids := b.bindParamIntArray("ids")
	rules, err := x.S.Store.RulesByIDs(x.Ctx, ids)
	if err != nil {
		return err
	}
	if len(rules) == 0 {
		x.addToast("info", "No rules selected.", nil)
		return x.redirect(x.pageURL("/Rules/Index", ""))
	}
	n := itoa(len(rules))
	opv := strOrEmpty(op)
	switch {
	case op != nil && (opv == "enable" || opv == "disable"):
		now := dotnet.TruncateTicks(dotnet.UtcNow())
		w := x.S.Store.Begin()
		for _, r := range rules {
			orig := *r
			r.Enabled = opv == "enable"
			r.UpdatedAt = now
			w.UpdateRule(&orig, r)
		}
		if err := w.Save(x.Ctx); err != nil {
			return err
		}
		verb := "Disabled"
		if opv == "enable" {
			verb = "Enabled"
		}
		x.addToast("success", verb+" "+n+" rule(s).", nil)
	case op != nil && opv == "run":
		for _, r := range rules {
			if err := x.S.Svc.NewRunner().Run(x.Ctx, r.ID); err != nil {
				return err
			}
		}
		x.addToast("success", "Ran "+n+" rule(s). See History for the results.", nil)
	case op != nil && opv == "delete":
		w := x.S.Store.Begin()
		for _, r := range rules {
			w.DeleteRule(r)
		}
		if err := w.Save(x.Ctx); err != nil {
			return err
		}
		x.addToast("success", "Deleted "+n+" rule(s).", nil)
	default:
		x.addToast("error", "Unknown bulk action \""+opv+"\".", nil)
	}
	return x.redirect(x.pageURL("/Rules/Index", "", st.routeValues()...))
}

func rulesSetPriority(x *Ctx, _ any) error {
	b := x.newBinder()
	id := b.bindParamInt("id")
	priority := b.bindParamInt("priority")
	rule, err := x.S.Store.RuleByID(x.Ctx, id)
	if err != nil {
		return err
	}
	if rule == nil {
		return x.notFound()
	}
	orig := *rule
	rule.Priority = priority
	rule.UpdatedAt = dotnet.TruncateTicks(dotnet.UtcNow())
	w := x.S.Store.Begin()
	w.UpdateRule(&orig, rule)
	if err := w.Save(x.Ctx); err != nil {
		return err
	}
	x.triggerToast("success", "\""+rule.Name+"\" priority set to "+itoa(priority)+".")
	x.status = 204
	return nil
}

func rulesToggleEnabled(x *Ctx, sti any) error {
	st := sti.(*rulesState)
	id := x.newBinder().bindParamInt("id")
	rule, err := x.S.Store.RuleByID(x.Ctx, id)
	if err != nil {
		return err
	}
	if rule != nil {
		orig := *rule
		rule.Enabled = !rule.Enabled
		rule.UpdatedAt = dotnet.TruncateTicks(dotnet.UtcNow())
		w := x.S.Store.Begin()
		w.UpdateRule(&orig, rule)
		if err := w.Save(x.Ctx); err != nil {
			return err
		}
		verb := "Disabled"
		if rule.Enabled {
			verb = "Enabled"
		}
		x.addToast("success", verb+" \""+rule.Name+"\".", nil)
	}
	return x.redirect(x.pageURL("/Rules/Index", "", st.routeValues()...))
}

func rulesDelete(x *Ctx, _ any) error {
	id := x.newBinder().bindParamInt("id")
	rule, err := x.S.Store.RuleByID(x.Ctx, id)
	if err != nil {
		return err
	}
	if rule != nil {
		w := x.S.Store.Begin()
		w.DeleteRule(rule)
		if err := w.Save(x.Ctx); err != nil {
			return err
		}
		x.tempData().Set(ruleUndoKey, serializeRule(rule))
		x.addToast("success", "Deleted rule \""+rule.Name+"\".", sp("/Rules?handler=RestoreDeleted"))
	}
	return x.redirect(x.pageURL("/Rules/Index", ""))
}

func rulesRestoreDeleted(x *Ctx, _ any) error {
	td := x.tempData()
	json, ok := td.Get(ruleUndoKey)
	td.Remove(ruleUndoKey)
	var rule *domain.Rule
	if ok {
		r, err := deserializeRule(json)
		if err != nil {
			return err
		}
		rule = r
	}
	if rule == nil {
		x.addToast("info", "Nothing to undo.", nil)
		return x.redirect(x.pageURL("/Rules/Index", ""))
	}
	taken, err := x.S.Store.RuleExistsWithName(x.Ctx, rule.Name)
	if err != nil {
		return err
	}
	if taken {
		x.addToast("error", "Can't restore \""+rule.Name+"\": another rule now has that name.", nil)
		return x.redirect(x.pageURL("/Rules/Index", ""))
	}
	idTaken, err := x.S.Store.RuleExistsWithID(x.Ctx, rule.ID)
	if err != nil {
		return err
	}
	if idTaken {
		rule.ID = 0
	}
	rule.UpdatedAt = dotnet.TruncateTicks(dotnet.UtcNow())
	w := x.S.Store.Begin()
	w.InsertRule(rule)
	if err := w.Save(x.Ctx); err != nil {
		return err
	}
	x.addToast("success", "Restored rule \""+rule.Name+"\".", nil)
	return x.redirect(x.pageURL("/Rules/Index", ""))
}

var copySuffix = netregex.MustCompile(`\s*\(copy(?: \d+)?\)$`, regexp2.None)

func rulesDuplicate(x *Ctx, _ any) error {
	id := x.newBinder().bindParamInt("id")
	rule, err := x.S.Store.RuleByID(x.Ctx, id)
	if err != nil {
		return err
	}
	if rule == nil {
		return x.redirect(x.pageURL("/Rules/Index", ""))
	}
	now := dotnet.TruncateTicks(dotnet.UtcNow())
	baseName, err := copySuffix.Replace(rule.Name, "")
	if err != nil {
		return err
	}
	taken, err := x.S.Store.RuleNamesStartingWith(x.Ctx, baseName)
	if err != nil {
		return err
	}
	has := func(s string) bool {
		for _, t := range taken {
			if t == s {
				return true
			}
		}
		return false
	}
	candidate := baseName + " (copy)"
	for n := 2; has(candidate); n++ {
		candidate = baseName + " (copy " + itoa(n) + ")"
	}
	cp := &domain.Rule{
		Name: candidate, Description: rule.Description, Enabled: false, Priority: rule.Priority,
		StopOnMatch: rule.StopOnMatch, DryRun: rule.DryRun, CronExpression: rule.CronExpression,
		TimeZoneID: rule.TimeZoneID, ConditionTreeJSON: rule.ConditionTreeJSON, AdvancedSQL: rule.AdvancedSQL,
		UseAdvancedSQL: rule.UseAdvancedSQL, ActionsJSON: rule.ActionsJSON, TargetInstanceIDsJSON: rule.TargetInstanceIDsJSON,
		CreatedAt: now, UpdatedAt: now,
	}
	w := x.S.Store.Begin()
	w.InsertRule(cp)
	if err := w.Save(x.Ctx); err != nil {
		return err
	}
	x.addToast("success", "Created \""+cp.Name+"\" (disabled until you enable it).", nil)
	return x.redirect(x.pageURL("/Rules/Edit", "", rv{"id", itoa(cp.ID)}))
}

func rulesRunNow(x *Ctx, sti any) error {
	st := sti.(*rulesState)
	id := x.newBinder().bindParamInt("id")
	gate := x.S.Svc.Gate
	if !gate.TryEnter(id) {
		x.addToast("info", "That rule is already running.", nil)
		return x.redirect(x.pageURL("/Rules/Index", ""))
	}
	err := func() error {
		defer gate.Exit(id)
		return x.S.Svc.NewRunner().Run(x.Ctx, id)
	}()
	if err != nil {
		return err
	}
	run, err := x.S.Store.LatestRunForRule(x.Ctx, id)
	if err != nil {
		return err
	}
	namep, err := x.S.Store.RuleNameByID(x.Ctx, id)
	if err != nil {
		return err
	}
	name := "Rule"
	if namep != nil {
		name = *namep
	}
	switch {
	case run == nil:
		x.addToast("info", "\""+name+"\" did not run.", nil)
	case run.Outcome == domain.RunFailed:
		x.addToast("error", "\""+name+"\" failed: "+strOrEmpty(run.ErrorMessage), nil)
	default:
		kind := "success"
		if run.ActionsFailedCount > 0 {
			kind = "error"
		}
		x.addToast(kind, "\""+name+"\" ran: "+itoa(run.MatchedCount)+" matched, "+itoa(run.ActionsExecutedCount)+" applied, "+itoa(run.ActionsFailedCount)+" failed.", nil)
	}
	return x.redirect(x.pageURL("/Rules/Index", "", st.routeValues()...))
}

// ---- view ----

func (st *rulesState) sortURL(x *Ctx, key string) string {
	var desc bool
	if (st.sort != nil && *st.sort == key) || (st.sort == nil && key == "priority") {
		desc = !st.desc
	} else {
		desc = key == "lastRun"
	}
	return x.pageURL("/Rules/Index", "", rv{"Sort", key}, rv{"Desc", boolStr(desc)}, rv{"Filter", strOrEmpty(st.filter)})
}

func (st *rulesState) currentSort() string {
	if st.sort == nil {
		return "priority"
	}
	return *st.sort
}

func (st *rulesState) ariaSort(key string) string {
	if st.currentSort() != key {
		return ""
	}
	if st.desc {
		return ` aria-sort="descending"`
	}
	return ` aria-sort="ascending"`
}

func (st *rulesState) sortIcon(key string) string {
	switch {
	case st.currentSort() != key:
		return "ti-arrows-sort"
	case st.desc:
		return "ti-sort-descending"
	}
	return "ti-sort-ascending"
}

// formTag writes a <form method="post"> processed by the form tag helpers with an action
// generated for handler/route values: extra attributes (already rendered, leading space each)
// come after method, then action; body writes the content.
func (w *hw) postForm(before, after string, action string, body func()) {
	w.raw("<form" + before + ` method="post"` + after + ` action="` + HtmlEncode(action) + `">`)
	w.beginForm()
	body()
	w.raw(w.endForm(true))
	w.raw("</form>")
}

// enabledTag is _EnabledTag.cshtml.
func (w *hw) enabledTag(row ruleRow) {
	x := w.x
	r := row.rule
	action := x.pageURL(x.page, "ToggleEnabled", rv{"id", itoa(r.ID)}, rv{"Sort", x.queryFirst("Sort")}, rv{"Desc", x.queryFirst("Desc")}, rv{"Filter", x.queryFirst("Filter")})
	cls, pressed, state, verb, label := "qf-badge-secondary", "false", "disabled", "enable", "Disabled"
	if r.Enabled {
		cls, pressed, state, verb, label = "qf-badge-success", "true", "enabled", "disable", "Enabled"
	}
	w.postForm("", ` class="d-inline"`, action, func() {
		w.raw("\n    <button type=\"submit\" class=\"qf-badge qf-badge-button " + cls + "\"\n            aria-pressed=\"" + pressed + "\"\n            aria-label=\"")
		w.enc(r.Name)
		w.raw(" is " + state + ". Click to " + verb + " it.\"\n            title=\"Click to " + verb + "\">\n        <span class=\"qf-badge-dot\" aria-hidden=\"true\"></span>" + label + "\n    </button>\n")
	})
	w.raw("\n")
}

// lastRunCell is _LastRunCell.cshtml.
func (w *hw) lastRunCell(row ruleRow) {
	if run := row.lastRun; run != nil {
		w.raw("    <div class=\"d-flex flex-wrap align-items-center gap-1\">\n        ")
		w.statusBadge(run.Outcome)
		w.raw("\n        <span class=\"small text-secondary\">")
		w.relativeTime(run.StartedAt)
		w.raw("</span>\n    </div>\n    <div class=\"small text-secondary\">\n        ")
		w.enc(itoa(run.MatchedCount))
		w.raw(" matched · <span")
		if run.ActionsExecutedCount > 0 {
			w.raw(` class="text-success"`)
		}
		w.raw(">")
		w.enc(itoa(run.ActionsExecutedCount))
		w.raw(" applied</span>")
		if run.ActionsFailedCount > 0 {
			w.raw("<span class=\"text-danger\"> · ")
			w.enc(itoa(run.ActionsFailedCount))
			w.raw(" failed</span>")
		}
		w.raw("    </div>\n")
	} else if row.rule.LastRunAt != nil {
		w.raw("    <span class=\"small text-secondary\">")
		w.relativeTime(*row.rule.LastRunAt)
		w.raw("</span>\n")
	} else {
		w.raw("    <span class=\"small text-secondary\">never</span>\n")
	}
}

// ruleActions is _RuleActions.cshtml.
func (w *hw) ruleActions(row ruleRow) {
	x := w.x
	r := row.rule
	id := itoa(r.ID)
	name := HtmlEncode(r.Name)
	w.raw("<div class=\"qf-row-actions\">\n    ")
	w.postForm("", "", x.pageURL(x.page, "RunNow", rv{"id", id}, rv{"Sort", x.queryFirst("Sort")}, rv{"Desc", x.queryFirst("Desc")}, rv{"Filter", x.queryFirst("Filter")}), func() {
		w.raw("\n        <button type=\"submit\" class=\"btn btn-sm btn-success qf-ico-btn\" aria-label=\"Run " + name + " now\" title=\"Run now\">\n            <i class=\"ti ti-player-play\" aria-hidden=\"true\"></i><span class=\"qf-act-label\">Run now</span>\n        </button>\n    ")
	})
	w.raw("\n    <a class=\"btn btn-sm btn-outline-secondary qf-ico-btn\" aria-label=\"Edit " + name + "\" title=\"Edit\" href=\"" + HtmlEncode(x.pageURL("/Rules/Edit", "", rv{"id", id})) + "\">\n        <i class=\"ti ti-pencil\" aria-hidden=\"true\"></i><span class=\"qf-act-label\">Edit</span>\n    </a>\n    ")
	w.postForm("", "", x.pageURL(x.page, "Duplicate", rv{"id", id}), func() {
		w.raw("\n        <button type=\"submit\" class=\"btn btn-sm btn-outline-secondary qf-ico-btn\" aria-label=\"Duplicate " + name + "\" title=\"Duplicate\">\n            <i class=\"ti ti-copy\" aria-hidden=\"true\"></i><span class=\"qf-act-label\">Duplicate</span>\n        </button>\n    ")
	})
	w.raw("\n    ")
	w.postForm("", ` data-confirm="Delete rule &quot;`+name+`&quot;? You can undo this right after." data-confirm-ok="Delete"`, x.pageURL(x.page, "Delete", rv{"id", id}), func() {
		w.raw("\n        <button type=\"submit\" class=\"btn btn-sm btn-danger qf-ico-btn\" aria-label=\"Delete " + name + "\" title=\"Delete\">\n            <i class=\"ti ti-trash\" aria-hidden=\"true\"></i><span class=\"qf-act-label\">Delete</span>\n        </button>\n    ")
	})
	w.raw("\n</div>\n")
}

func renderRules(x *Ctx, w *hw, sti any, v *view) {
	st := sti.(*rulesState)
	v.title = "Rules"
	now := nowTicks()
	w.raw("\n<div class=\"qf-card\" x-data=\"{ selected: [] }\">\n    <div class=\"qf-card-header flex-wrap gap-2\">\n        <h2>Rules</h2>\n        <div class=\"d-flex align-items-center gap-2\">\n")
	if st.total > 0 {
		w.raw("                <input type=\"search\" class=\"form-control form-control-sm qf-table-filter\"\n                       data-table-filter placeholder=\"Filter&hellip;\" aria-label=\"Filter rules by text\" />\n")
	}
	w.raw("            <a class=\"btn btn-sm btn-primary qf-ico-btn text-nowrap\" aria-label=\"Add rule\" href=\"" + HtmlEncode(x.pageURL("/Rules/Edit", "")) + "\"><i class=\"ti ti-plus\" aria-hidden=\"true\"></i><span class=\"d-none d-sm-inline\">Add rule</span></a>\n        </div>\n    </div>\n\n")
	if st.total > 0 {
		w.raw("        <div class=\"qf-rules-toolbar\">\n            <nav class=\"qf-chips\" aria-label=\"Show rules\">\n                <a class=\"qf-chip")
		if st.filter == nil {
			w.raw(` active" aria-current="true"`)
		} else {
			w.raw(`"`)
		}
		w.raw(" href=\"" + HtmlEncode(x.pageURL("/Rules/Index", "", rv{"Sort", strOrEmpty(st.sort)}, rv{"Desc", boolStr(st.desc)})) + "\">All</a>\n")
		for _, f := range ruleFilters {
			on := st.filter != nil && *st.filter == f[0]
			w.raw("                    <a class=\"qf-chip")
			if on {
				w.raw(` active" aria-current="true"`)
			} else {
				w.raw(`"`)
			}
			fv := f[0]
			if on {
				fv = ""
			}
			w.raw(" href=\"" + HtmlEncode(x.pageURL("/Rules/Index", "", rv{"Filter", fv}, rv{"Sort", strOrEmpty(st.sort)}, rv{"Desc", boolStr(st.desc)})) + "\">")
			w.enc(f[1])
			w.raw("</a>\n")
		}
		w.raw("            </nav>\n\n            ")
		bulk := x.pageURL(x.page, "Bulk", rv{"Sort", strOrEmpty(st.sort)}, rv{"Desc", boolStr(st.desc)}, rv{"Filter", strOrEmpty(st.filter)})
		w.postForm(` id="bulkForm"`, ` class="qf-bulk-bar" x-show="selected.length > 0" x-cloak`, bulk, func() {
			w.raw(`
                <span class="small"><strong x-text="selected.length"></strong> selected</span>
                <button type="submit" name="op" value="enable" class="btn btn-sm btn-outline-secondary qf-ico-btn"><i class="ti ti-toggle-right" aria-hidden="true"></i>Enable</button>
                <button type="submit" name="op" value="disable" class="btn btn-sm btn-outline-secondary qf-ico-btn"><i class="ti ti-toggle-left" aria-hidden="true"></i>Disable</button>
                <button type="submit" name="op" value="run" class="btn btn-sm btn-outline-secondary qf-ico-btn"><i class="ti ti-player-play" aria-hidden="true"></i>Run</button>
                <button type="submit" name="op" value="delete" class="btn btn-sm btn-outline-danger qf-ico-btn"
                        :data-confirm="` + "`Delete ${selected.length} selected rule(s)? This can't be undone.`" + `" data-confirm-ok="Delete"><i class="ti ti-trash" aria-hidden="true"></i>Delete</button>
            `)
		})
		w.raw("\n        </div>\n")
	}
	w.raw("\n    <div class=\"qf-card-body p-0\">\n")
	switch {
	case st.total == 0:
		w.raw("            ")
		w.emptyState("checklist", "No rules yet",
			"A rule is a schedule, a condition and one or more actions. Start from scratch, or import the examples from Settings.",
			sp("Create your first rule"), sp(x.pageURL("/Rules/Edit", "")))
		w.raw("\n")
	case len(st.rows) == 0:
		w.raw("            <div class=\"qf-empty\">\n                <i class=\"ti ti-filter-off qf-empty-icon\" aria-hidden=\"true\"></i>\n                <div class=\"qf-empty-title\">No rules match this filter</div>\n")
		w.raw("                <a class=\"btn btn-sm btn-outline-secondary\" href=\"" + HtmlEncode(x.pageURL("/Rules/Index", "", rv{"Sort", strOrEmpty(st.sort)}, rv{"Desc", boolStr(st.desc)})) + "\">Show all rules</a>\n            </div>\n")
	default:
		ids := make([]string, len(st.rows))
		for i, r := range st.rows {
			ids[i] = itoa(r.rule.ID)
		}
		w.raw(`            <div class="d-none d-md-block qf-table-wrap">
                <table class="table table-sm align-middle mb-0 qf-rules-table">
                    <thead>
                    <tr>
                        <th class="qf-col-check">
                            <input type="checkbox" class="form-check-input" aria-label="Select all rules"
                                   :checked="selected.length === ` + itoa(len(st.rows)) + `"
                                   @change="selected = $event.target.checked ? [` + HtmlEncode(strings.Join(ids, ",")) + `] : []" />
                        </th>
                        <th class="qf-col-status">Status</th>
`)
		hdr := func(cls, key, label string) {
			w.raw("                        <th class=\"" + cls + "\"" + st.ariaSort(key) + "><a href=\"" + HtmlEncode(st.sortURL(x, key)) + "\" class=\"qf-sort\">" + label + " <i class=\"ti " + st.sortIcon(key) + "\" aria-hidden=\"true\"></i></a></th>\n")
		}
		hdr("qf-col-priority", "priority", "Priority")
		hdr("qf-col-name", "name", "Name")
		w.raw("                        <th class=\"qf-col-schedule\">Schedule</th>\n")
		hdr("qf-col-nextrun", "nextRun", "Next run")
		hdr("qf-col-lastrun", "lastRun", "Last run")
		w.raw("                        <th class=\"text-end qf-col-actions\">Actions</th>\n                    </tr>\n                    </thead>\n                    <tbody>\n")
		for _, row := range st.rows {
			r := row.rule
			id := itoa(r.ID)
			name := HtmlEncode(r.Name)
			w.raw("                        <tr data-href=\"" + HtmlEncode(x.pageURL("/Rules/Edit", "", rv{"id", id})) + "\"")
			if !r.Enabled {
				w.raw(` class="qf-row-muted"`)
			}
			w.raw(">\n                            <td class=\"qf-col-check\">\n                                <input type=\"checkbox\" class=\"form-check-input\" name=\"ids\" value=\"" + id + "\" form=\"bulkForm\"\n                                       aria-label=\"Select " + name + "\" x-model.number=\"selected\" />\n                            </td>\n                            <td class=\"qf-col-status\">")
			w.enabledTag(row)
			w.raw("</td>\n                            <td class=\"qf-col-priority\">\n                                <input type=\"number\" name=\"priority\" value=\"" + itoa(r.Priority) + "\" class=\"form-control form-control-sm qf-priority-input\"\n                                       aria-label=\"Priority of " + name + " (lower runs first)\"\n                                       hx-post=\"?handler=SetPriority&id=" + id + "\" hx-trigger=\"change\" hx-swap=\"none\" />\n                            </td>\n")
			title := r.Name
			if r.Description != nil && *r.Description != "" {
				title = r.Name + "\n" + *r.Description
			}
			w.raw("                            <td class=\"qf-col-name\" title=\"" + HtmlEncode(title) + "\">\n                                <div class=\"qf-ellipsis\">\n")
			if r.DryRun {
				w.raw("                                        <span class=\"qf-badge qf-badge-warning me-1\" title=\"This rule previews its actions instead of applying them\">dry run</span>\n")
			}
			w.raw("                                    <a class=\"fw-medium qf-rule-link\" href=\"" + HtmlEncode(x.pageURL("/Rules/Edit", "", rv{"id", id})) + "\">" + name + "</a>\n                                </div>\n")
			if r.Description != nil && *r.Description != "" {
				w.raw("                                    <div class=\"small text-secondary qf-ellipsis\">" + HtmlEncode(*r.Description) + "</div>\n")
			}
			w.raw("                            </td>\n                            <td class=\"qf-col-schedule\" title=\"" + HtmlEncode(row.scheduleText) + " — " + HtmlEncode(r.CronExpression) + " (" + HtmlEncode(r.TimeZoneID) + ")\">\n                                <span class=\"qf-ellipsis d-block\">" + HtmlEncode(row.scheduleText) + "</span>\n                            </td>\n                            <td class=\"qf-col-nextrun\">\n")
			switch {
			case !r.Enabled:
				w.raw("                                    <span class=\"text-secondary\">—</span>\n")
			case row.nextRun != nil:
				w.raw("                                    <span title=\"" + HtmlEncode(dotnet.FormatDateTimeOffset(toLocal(ticksToTime(*row.nextRun)), "ddd MMM d, HH:mm")) + "\">" + HtmlEncode(formatUntil(*row.nextRun, now)) + "</span>\n")
			default:
				w.raw("                                    <span class=\"text-danger\">invalid schedule</span>\n")
			}
			w.raw("                            </td>\n                            <td class=\"qf-col-lastrun\">\n                                ")
			w.lastRunCell(row)
			w.raw("\n                            </td>\n                            <td class=\"text-end qf-col-actions\">\n                                ")
			w.ruleActions(row)
			w.raw("\n                            </td>\n                        </tr>\n")
		}
		w.raw("                    </tbody>\n                </table>\n            </div>\n            <div class=\"d-md-none qf-row-card-list\">\n")
		for _, row := range st.rows {
			r := row.rule
			id := itoa(r.ID)
			name := HtmlEncode(r.Name)
			w.raw("                <div class=\"qf-row-card")
			if !r.Enabled {
				w.raw(" qf-row-muted")
			}
			w.raw("\">\n                    <div class=\"qf-row-card-top\">\n                        <input type=\"checkbox\" class=\"form-check-input\" name=\"ids\" value=\"" + id + "\" form=\"bulkForm\"\n                               aria-label=\"Select " + name + "\" x-model.number=\"selected\" />\n")
			w.raw("                        <a class=\"qf-row-card-title flex-grow-1\" href=\"" + HtmlEncode(x.pageURL("/Rules/Edit", "", rv{"id", id})) + "\">" + name + "</a>\n                    </div>\n                    <div class=\"d-flex flex-wrap gap-1\">\n                        ")
			w.enabledTag(row)
			w.raw("\n")
			if r.DryRun {
				w.raw(" <span class=\"qf-badge qf-badge-warning\">dry run</span> ")
			}
			w.raw("                    </div>\n                    <dl class=\"qf-row-card-meta\">\n                        <dt>Priority</dt><dd>" + itoa(r.Priority) + "</dd>\n                        <dt>Schedule</dt><dd title=\"" + HtmlEncode(r.CronExpression) + " (" + HtmlEncode(r.TimeZoneID) + ")\">" + HtmlEncode(row.scheduleText) + "</dd>\n                        <dt>Next run</dt>\n                        <dd>")
			next := "—"
			if r.Enabled {
				if row.nextRun != nil {
					next = formatUntil(*row.nextRun, now)
				} else {
					next = "invalid schedule"
				}
			}
			w.enc(next)
			w.raw("</dd>\n                        <dt>Last run</dt><dd>")
			w.lastRunCell(row)
			w.raw("</dd>\n                    </dl>\n                    <div class=\"mt-2\">")
			w.ruleActions(row)
			w.raw("</div>\n                </div>\n")
		}
		w.raw("            </div>\n")
	}
	w.raw("    </div>\n</div>\n")
}

var _ = math.Floor
var _ = strconv.Itoa
