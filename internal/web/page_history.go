package web

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/engine"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
	"github.com/jgarza9788/torrentruler/internal/tzinfo"
)

const (
	historyPageSize = 50
	historyWindow   = 5000
)

var (
	hRuleID   = &field{name: "RuleId", typ: ftNullInt}
	hOutcome  = &field{name: "Outcome", typ: ftNullEnum, enumNames: domain.RunOutcomeNames}
	hFrom     = &field{name: "From", typ: ftNullDateTime}
	hTo       = &field{name: "To", typ: ftNullDateTime}
	hRange    = &field{name: "Range", typ: ftNullString}
	hApplied  = &field{name: "AppliedOnly", typ: ftBool}
	hFailures = &field{name: "FailuresOnly", typ: ftBool}
	hPage     = &field{name: "PageNumber", typ: ftInt}
)

// historyRange is one HistoryQuery.Ranges entry.
type historyRange struct {
	key, label string
	span       int64 // ticks
}

var historyRanges = []historyRange{
	{"1h", "1h", tzinfo.TicksPerHour},
	{"24h", "24h", 24 * tzinfo.TicksPerHour},
	{"7d", "7d", 7 * tzinfo.TicksPerDay},
}

type historyState struct {
	ruleID       *int
	outcome      *domain.RunOutcome
	from, to     *int64 // DateTime ticks
	rng          *string
	appliedOnly  bool
	failuresOnly bool
	pageNumber   int

	groups        [][]*domain.RunRecord
	ruleNames     map[int]string
	allRules      []*domain.Rule
	totalCount    int
	firstIndex    int
	lastIndex     int
	maxDurationMs float64
}

func newHistoryState(x *Ctx) any {
	b := x.newBinder()
	st := &historyState{pageNumber: 1, ruleNames: map[int]string{}}
	if v := b.bindSimple(b.modelName(hRuleID.name), hRuleID); v.set {
		if v.isNil {
			st.ruleID = nil
		} else {
			i := int(v.i)
			st.ruleID = &i
		}
	}
	if v := b.bindSimple(b.modelName(hOutcome.name), hOutcome); v.set {
		if v.isNil {
			st.outcome = nil
		} else {
			o := domain.RunOutcome(v.i)
			st.outcome = &o
		}
	}
	for _, p := range []struct {
		f   *field
		dst **int64
	}{{hFrom, &st.from}, {hTo, &st.to}} {
		if v := b.bindSimple(b.modelName(p.f.name), p.f); v.set {
			if v.isNil {
				*p.dst = nil
			} else {
				t := v.i
				*p.dst = &t
			}
		}
	}
	st.rng = bindNullString(b, hRange)
	if v := b.bindSimple(b.modelName(hApplied.name), hApplied); v.set {
		st.appliedOnly = v.b
	}
	if v := b.bindSimple(b.modelName(hFailures.name), hFailures); v.set {
		st.failuresOnly = v.b
	}
	if v := b.bindSimple(b.modelName(hPage.name), hPage); v.set {
		st.pageNumber = int(v.i)
	}
	return st
}

func init() {
	registerPage(&pageDef{
		route: "/History/Index", segs: []string{"History", "Index"},
		newState: newHistoryState,
		handlers: []handlerDef{{method: "GET", fn: historyGet}},
	})
	pageRenderers["/History/Index"] = renderHistory
}

func (st *historyState) totalPages() int {
	return max(1, int(math.Ceil(float64(st.totalCount)/float64(historyPageSize))))
}

func (st *historyState) hasFilters() bool {
	return st.ruleID != nil || st.outcome != nil || st.from != nil || st.to != nil || st.rng != nil || st.appliedOnly || st.failuresOnly
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// dateOnlyTicks is DateTime.Date.
func dateOnlyTicks(t int64) int64 { return t - t%tzinfo.TicksPerDay }

func historyGet(x *Ctx, sti any) error {
	st := sti.(*historyState)
	rules, err := x.S.Store.RulesByName(x.Ctx)
	if err != nil {
		return err
	}
	st.allRules = rules
	for _, r := range rules {
		st.ruleNames[r.ID] = r.Name
	}
	candidates, err := x.S.Store.LatestRuns(x.Ctx, historyWindow)
	if err != nil {
		return err
	}
	filtered, err := st.apply(candidates, nowTicks())
	if err != nil {
		return err
	}
	page, total := pageRuns(filtered, st.pageNumber, historyPageSize)

	st.totalCount = total
	st.pageNumber = clampInt(st.pageNumber, 1, st.totalPages())
	if total != 0 {
		st.firstIndex = (st.pageNumber-1)*historyPageSize + 1
		st.lastIndex = st.firstIndex + len(page) - 1
	} else {
		st.lastIndex = len(page)
	}
	st.groups = groupRuns(page)
	for _, r := range page {
		st.maxDurationMs = math.Max(st.maxDurationMs, durationMs(r))
	}
	return x.renderPage(pageByRoute("/History/Index"), st)
}

// pageRuns is HistoryQuery.Page: the requested page (clamped into range) and the total.
func pageRuns(runs []*domain.RunRecord, pageNumber, pageSize int) ([]*domain.RunRecord, int) {
	pages := max(1, int(math.Ceil(float64(len(runs))/float64(pageSize))))
	p := clampInt(pageNumber, 1, pages)
	start := min((p-1)*pageSize, len(runs))
	return runs[start:min(start+pageSize, len(runs))], len(runs)
}

// apply is HistoryQuery.Apply.
func (st *historyState) apply(runs []*domain.RunRecord, now int64) ([]*domain.RunRecord, error) {
	var since, fromT, toT *int64
	var rangeHit bool
	for _, r := range historyRanges {
		if st.rng != nil && r.key == *st.rng {
			s := now - r.span
			since = &s
			rangeHit = true
			break
		}
	}
	if !rangeHit {
		if st.from != nil {
			f := dateOnlyTicks(*st.from)
			fromT = &f
		}
		if st.to != nil {
			t := dateOnlyTicks(*st.to) + tzinfo.TicksPerDay
			if t > tzinfo.MaxTicks {
				return nil, dotnet.NewException("ArgumentOutOfRangeException", "The added or subtracted value results in an un-representable DateTime. (Parameter 'value')")
			}
			toT = &t
		}
	}
	out := []*domain.RunRecord{}
	for _, r := range runs {
		if st.ruleID != nil && r.RuleID != *st.ruleID {
			continue
		}
		if st.outcome != nil && r.Outcome != *st.outcome {
			continue
		}
		started := dotnet.Ticks(r.StartedAt)
		if since != nil && started < *since {
			continue
		}
		if fromT != nil && started < *fromT {
			continue
		}
		if toT != nil && started >= *toT {
			continue
		}
		if st.appliedOnly && r.ActionsExecutedCount <= 0 {
			continue
		}
		if st.failuresOnly && !isFailureRun(r) {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

func isFailureRun(r *domain.RunRecord) bool {
	return r.Outcome == domain.RunFailed || r.Outcome == domain.RunPartialFailure || r.ActionsFailedCount > 0
}

func isQuietRun(r *domain.RunRecord) bool {
	return r.ActionsExecutedCount == 0 && r.ActionsFailedCount == 0 && r.ErrorMessage == nil
}

// groupRuns is HistoryQuery.Group.
func groupRuns(runs []*domain.RunRecord) [][]*domain.RunRecord {
	var groups [][]*domain.RunRecord
	var cur []*domain.RunRecord
	for _, run := range runs {
		if len(cur) > 0 && !(isQuietRun(run) && isQuietRun(cur[0]) && run.RuleID == cur[0].RuleID && run.Outcome == cur[0].Outcome) {
			groups = append(groups, cur)
			cur = nil
		}
		cur = append(cur, run)
	}
	if len(cur) > 0 {
		groups = append(groups, cur)
	}
	return groups
}

// durationMs is IndexModel.DurationMs.
func durationMs(r *domain.RunRecord) float64 {
	if r.FinishedAt == nil {
		return 0
	}
	return math.Max(0, float64(dotnet.Ticks(*r.FinishedAt)-dotnet.Ticks(r.StartedAt))/10000)
}

// route is IndexModel.Route: the page's filter values with one changed (has: key given).
func (st *historyState) route(key string, value *string) []rv {
	vals := []struct {
		k string
		v *string
	}{
		{"RuleId", nil}, {"Outcome", nil}, {"From", nil}, {"To", nil}, {"Range", st.rng}, {"AppliedOnly", nil}, {"FailuresOnly", nil},
	}
	if st.ruleID != nil {
		vals[0].v = sp(itoa(*st.ruleID))
	}
	if st.outcome != nil {
		vals[1].v = sp(st.outcome.String())
	}
	if st.from != nil {
		vals[2].v = sp(formatDateTicks(*st.from))
	}
	if st.to != nil {
		vals[3].v = sp(formatDateTicks(*st.to))
	}
	if st.appliedOnly {
		vals[5].v = sp("true")
	}
	if st.failuresOnly {
		vals[6].v = sp("true")
	}
	if key != "" {
		found := false
		for i := range vals {
			if vals[i].k == key {
				vals[i].v = value
				found = true
			}
		}
		if !found {
			vals = append(vals, struct {
				k string
				v *string
			}{key, value})
		}
	}
	var out []rv
	for _, kv := range vals {
		if kv.v != nil {
			out = append(out, rv{kv.k, *kv.v})
		}
	}
	return out
}

// formatDateTicks is DateTime.ToString("yyyy-MM-dd").
func formatDateTicks(t int64) string {
	d := time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(t/tzinfo.TicksPerDay))
	return pad4(d.Year()) + "-" + pad2(int(d.Month())) + "-" + pad2(d.Day())
}

func pad2(v int) string {
	if v < 10 {
		return "0" + strconv.Itoa(v)
	}
	return strconv.Itoa(v)
}

func pad4(v int) string {
	s := strconv.Itoa(v)
	for len(s) < 4 {
		s = "0" + s
	}
	return s
}

func (st *historyState) ruleName(id int) string {
	if n, ok := st.ruleNames[id]; ok {
		return n
	}
	return "(deleted rule)"
}

func historyDuration(r *domain.RunRecord) string {
	if r.FinishedAt == nil {
		return "—"
	}
	ms := durationMs(r)
	if ms < 1000 {
		return dotnet.FormatFixed(ms, 0, 0) + " ms"
	}
	return dotnet.FormatFixed(ms/1000, 1, 1) + " s"
}

func (st *historyState) barPercent(r *domain.RunRecord) float64 {
	if st.maxDurationMs <= 0 {
		return 0
	}
	return math.Max(2, 100*durationMs(r)/st.maxDurationMs)
}

// ---- _RunDetails ----

// parseRunDetails is IndexModel.ParseDetails.
func parseRunDetails(details *string) []*actionResult {
	if details == nil || domain.IsNullOrWhiteSpace(*details) {
		return nil
	}
	list, _, err := readActionResults(*details)
	if err != nil {
		return nil
	}
	return list
}

// prettyRunDetails is IndexModel.PrettyDetails. err is the InvalidOperationException
// JsonSerializer throws for a string it can't write back out (not caught there).
func prettyRunDetails(details *string) (string, error) {
	if details == nil || domain.IsNullOrWhiteSpace(*details) {
		return "(no details recorded)", nil
	}
	e, err := jsonx.ParseElement([]byte(*details))
	if err != nil {
		return *details, nil
	}
	if !e.Serializable() {
		return "", dotnet.NewException("InvalidOperationException", jsonx.SerializeFailedMessage("$"))
	}
	w := jsonx.NewWriter(true)
	w.Element(e)
	return w.String(), nil
}

func actionOutcomeText(o engine.ActionOutcome) string {
	switch o {
	case engine.OutcomeApplied:
		return "applied"
	case engine.OutcomeDryRun:
		return "dry run"
	case engine.OutcomeSkippedAlreadyMatching:
		return "already matching"
	case engine.OutcomeFailed:
		return "failed"
	}
	return strconv.Itoa(int(o))
}

// left16 is s[..n] on the UTF-16 string (a split surrogate pair becomes U+FFFD, as the
// HTML encoder writes it).
func left16(s string, n int) string {
	u := toU16(s)
	return u.str(0, min(n, len(u)))
}

// runDetails is Pages/History/_RunDetails.cshtml. A null entry or a null hash/action type in
// the details fails the render with a NullReferenceException, as the view's lambdas do.
func (w *hw) runDetails(run *domain.RunRecord) error {
	details := parseRunDetails(run.DetailsJSON)
	type tkey struct {
		id     int
		hash   string
		isNull bool
	}
	var torrents []tkey
	seen := map[tkey]bool{}
	for _, d := range details {
		if d == nil {
			return dotnet.NullReference()
		}
		k := tkey{id: d.InstanceID}
		if d.TorrentHash == nil {
			k.isNull = true
		} else {
			k.hash = *d.TorrentHash
		}
		if !seen[k] {
			seen[k] = true
			torrents = append(torrents, k)
		}
	}
	type agroup struct {
		key     *string
		results []*actionResult
	}
	var byAction []*agroup
	for _, d := range details {
		var g *agroup
		for _, x := range byAction {
			if (x.key == nil) == (d.ActionType == nil) && (x.key == nil || *x.key == *d.ActionType) {
				g = x
				break
			}
		}
		if g == nil {
			g = &agroup{key: d.ActionType}
			byAction = append(byAction, g)
		}
		g.results = append(g.results, d)
	}
	var errs []*actionResult
	for _, d := range details {
		if d.Error != nil && *d.Error != "" {
			errs = append(errs, d)
		}
	}
	raw, err := prettyRunDetails(run.DetailsJSON)
	if err != nil {
		return err
	}

	w.raw("<div class=\"qf-run-details\">\n")
	if run.ErrorMessage != nil {
		w.raw("        <div class=\"alert alert-danger py-2 mb-3 qf-cell-wrap\">\n            <strong>Run failed:</strong> ")
		w.enc(*run.ErrorMessage)
		w.raw("\n            <button type=\"button\" class=\"btn btn-sm btn-ghost-danger ms-1 qf-copy\" data-copy-text=\"")
		w.enc(*run.ErrorMessage)
		w.raw("\" aria-label=\"Copy error message\"><i class=\"ti ti-copy\" aria-hidden=\"true\"></i></button>\n        </div>\n")
	}
	w.raw("\n    <div class=\"row g-3\">\n        <section class=\"col-lg-4\">\n            <h3 class=\"h6 d-flex align-items-center gap-2\">Torrents (" + itoa(len(torrents)) + ")\n")
	if len(torrents) > 0 {
		hashes := ""
		for i, t := range torrents {
			if i > 0 {
				hashes += "\n"
			}
			hashes += t.hash
		}
		w.raw("                    <button type=\"button\" class=\"btn btn-sm btn-ghost-secondary qf-copy\" data-copy-text=\"")
		w.enc(hashes)
		w.raw("\" aria-label=\"Copy all torrent hashes\"><i class=\"ti ti-copy\" aria-hidden=\"true\"></i></button>\n")
	}
	w.raw("            </h3>\n")
	if len(torrents) == 0 {
		w.raw("                <p class=\"small text-secondary mb-0\">No per-torrent actions recorded.</p>\n")
	} else {
		w.raw("                <ul class=\"list-unstyled small mb-0 qf-hash-list\">\n")
		for i, t := range torrents {
			if i >= 100 {
				break
			}
			if t.isNull {
				return dotnet.NullReference()
			}
			w.raw("                        <li>\n                            <code title=\"")
			w.enc(t.hash)
			w.raw("\">")
			w.enc(left16(t.hash, 12))
			w.raw("</code>\n                            <span class=\"text-secondary\">· instance " + itoa(t.id) + "</span>\n                            <button type=\"button\" class=\"btn btn-sm btn-ghost-secondary py-0 qf-copy\" data-copy-text=\"")
			w.enc(t.hash)
			w.raw("\" aria-label=\"Copy hash ")
			w.enc(t.hash)
			w.raw("\"><i class=\"ti ti-copy\" aria-hidden=\"true\"></i></button>\n                        </li>\n")
		}
		if len(torrents) > 100 {
			w.raw(" <li class=\"text-secondary\">…and " + itoa(len(torrents)-100) + " more</li> ")
		}
		w.raw("                </ul>\n")
	}
	w.raw("        </section>\n\n        <section class=\"col-lg-4\">\n            <h3 class=\"h6\">Actions</h3>\n")
	if len(byAction) == 0 {
		w.raw("                <p class=\"small text-secondary mb-0\">None ran.</p>\n")
	} else {
		w.raw("                <ul class=\"list-unstyled small mb-0\">\n")
		for _, g := range byAction {
			if g.key == nil {
				return dotnet.NullReference()
			}
			w.raw("                        <li class=\"mb-1\">\n                            <span class=\"fw-medium\">")
			w.enc(strings.ReplaceAll(*g.key, "Action", ""))
			w.raw("</span>:\n                            ")
			var order []engine.ActionOutcome
			counts := map[engine.ActionOutcome]int{}
			for _, r := range g.results {
				if _, ok := counts[r.Outcome]; !ok {
					order = append(order, r.Outcome)
				}
				counts[r.Outcome]++
			}
			text := ""
			for i, o := range order {
				if i > 0 {
					text += ", "
				}
				text += itoa(counts[o]) + " " + actionOutcomeText(o)
			}
			w.enc(text)
			w.raw("\n                        </li>\n")
		}
		w.raw("                </ul>\n")
	}
	w.raw("        </section>\n\n        <section class=\"col-lg-4\">\n            <h3 class=\"h6\">Errors (" + itoa(len(errs)) + ")</h3>\n")
	if len(errs) == 0 {
		w.raw("                <p class=\"small text-secondary mb-0\">None.</p>\n")
	} else {
		w.raw("                <ul class=\"list-unstyled small mb-0\">\n")
		for i, e := range errs {
			if i >= 50 {
				break
			}
			if e.TorrentHash == nil || e.ActionType == nil {
				return dotnet.NullReference()
			}
			w.raw("                        <li class=\"text-danger qf-cell-wrap mb-1\"><code>")
			w.enc(left16(*e.TorrentHash, 8))
			w.raw("</code> ")
			w.enc(strings.ReplaceAll(*e.ActionType, "Action", ""))
			w.raw(": ")
			w.enc(*e.Error)
			w.raw("</li>\n")
		}
		w.raw("                </ul>\n")
	}
	w.raw("        </section>\n    </div>\n\n    <details class=\"mt-3\">\n        <summary class=\"small\">Raw run details (JSON)</summary>\n        <div class=\"position-relative\">\n            <button type=\"button\" class=\"btn btn-sm btn-outline-secondary qf-copy position-absolute top-0 end-0 m-2\" data-copy-text=\"")
	w.enc(raw)
	w.raw("\" aria-label=\"Copy raw run details\"><i class=\"ti ti-copy\" aria-hidden=\"true\"></i></button>\n            <pre class=\"qf-sql-preview mt-2 mb-0 qf-raw-details\">")
	w.enc(raw)
	w.raw("</pre>\n        </div>\n    </details>\n</div>\n")
	return nil
}
