package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/engine"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
	"github.com/jgarza9788/torrentruler/internal/store"
)

// Ported from TorrentRuler.Tests/Web.

var bg = context.Background()

func ticksOf(t time.Time) int64 { return dotnet.Ticks(t) }

var t0 = time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)

// ---- FormatTests ----

func TestFormatBytes_UsesDecimalUnits(t *testing.T) {
	for _, c := range []struct {
		in   int64
		want string
	}{{0, "0 B"}, {999, "999 B"}, {1_500, "1.5 KB"}, {5_368_709_120, "5.37 GB"}, {2_000_398_934_016, "2 TB"}, {-1, "—"}} {
		if got := formatBytes(c.in); got != c.want {
			t.Errorf("%d: %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFormatUntil_DescribesAFutureTime(t *testing.T) {
	for _, c := range []struct {
		seconds int
		want    string
	}{{-5, "now"}, {20, "now"}, {3*60 + 10, "in 3 min"}, {2*3600 + 60, "in 2 hr"}, {3 * 86400, "in 3 days"}} {
		if got := formatUntil(ticksOf(t0.Add(time.Duration(c.seconds)*time.Second)), ticksOf(t0)); got != c.want {
			t.Errorf("%d: %q, want %q", c.seconds, got, c.want)
		}
	}
}

// ---- RuleListQueryTests ----

func listRow(id int, name string, priority int, next, lastRun *time.Time, enabled, dryRun bool, outcome *domain.RunOutcome) ruleRow {
	r := ruleRow{rule: &domain.Rule{ID: id, Name: name, Priority: priority, Enabled: enabled, DryRun: dryRun, LastRunAt: lastRun,
		CronExpression: "*/5 * * * *", TimeZoneID: "UTC", ConditionTreeJSON: "{}", ActionsJSON: "[]", TargetInstanceIDsJSON: "[]"},
		scheduleText: "every 5 minutes"}
	if next != nil {
		n := ticksOf(*next)
		r.nextRun = &n
	}
	if outcome != nil {
		started := t0
		if lastRun != nil {
			started = *lastRun
		}
		r.lastRun = &domain.RunRecord{RuleID: id, Outcome: *outcome, StartedAt: started}
	}
	return r
}

func at(d time.Duration) *time.Time { t := t0.Add(d); return &t }

func outcome(o domain.RunOutcome) *domain.RunOutcome { return &o }

func listRows() []ruleRow {
	return []ruleRow{
		listRow(1, "Bravo", 2, at(5*time.Minute), at(-time.Hour), true, false, outcome(domain.RunSuccess)),
		listRow(2, "alpha", 1, nil, nil, false, false, nil),
		listRow(3, "Charlie", 1, at(time.Minute), at(-2*time.Hour), true, true, outcome(domain.RunFailed)),
		listRow(4, "Delta", 3, at(9*time.Minute), at(-5*time.Minute), true, false, outcome(domain.RunPartialFailure)),
	}
}

func ruleIDs(rows []ruleRow) string {
	var s []string
	for _, r := range rows {
		s = append(s, strconv.Itoa(r.rule.ID))
	}
	return strings.Join(s, ",")
}

func TestRuleListQuery(t *testing.T) {
	sp := func(s string) *string { return &s }
	for _, c := range []struct {
		sort   *string
		desc   bool
		filter *string
		want   string
	}{
		{nil, false, nil, "2,3,1,4"},           // default: priority then id
		{sp("name"), false, nil, "2,1,3,4"},    // case-insensitive
		{sp("nextRun"), false, nil, "3,1,4,2"}, // nulls last in both directions
		{sp("nextRun"), true, nil, "4,1,3,2"},
		{sp("lastRun"), true, nil, "4,1,3,2"}, // most recent first, never run last
		{nil, false, sp("enabled"), "3,1,4"},
		{nil, false, sp("disabled"), "2"},
		{nil, false, sp("dryrun"), "3"},
		{nil, false, sp("failed"), "3,4"},
		{sp("bogus"), false, sp("bogus"), "2,3,1,4"}, // unknown sort or filter falls back to defaults
	} {
		if got := ruleIDs(applyRuleListQuery(listRows(), c.sort, c.desc, c.filter)); got != c.want {
			t.Errorf("sort=%v desc=%v filter=%v: %s, want %s", domain.Str(c.sort), c.desc, domain.Str(c.filter), got, c.want)
		}
	}
}

// ---- DashboardStatsTests ----

var dashNow = time.Date(2026, 10, 8, 12, 30, 0, 0, time.UTC)

func dashRun(at time.Time, matched, applied int, touched ...[2]any) *domain.RunRecord {
	var results []engine.ActionResult
	for _, x := range touched {
		results = append(results, engine.ActionResult{InstanceID: x[0].(int), TorrentHash: x[1].(string), ActionType: "AddTagsAction", Outcome: engine.OutcomeApplied})
	}
	details := engine.SerializeResults(results)
	if results == nil {
		details = "[]"
	}
	return &domain.RunRecord{StartedAt: at, MatchedCount: matched, ActionsExecutedCount: applied, DetailsJSON: &details}
}

func stats(t *testing.T, runs ...*domain.RunRecord) dashboardStats {
	t.Helper()
	s, err := computeDashboardStats(runs, ticksOf(dashNow))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDashboardStats_CountsUniqueTorrentsAcrossRuns(t *testing.T) {
	s := stats(t,
		dashRun(dashNow.Add(-time.Hour), 2, 1, [2]any{1, "aaa"}, [2]any{1, "bbb"}),
		dashRun(dashNow.Add(-2*time.Hour), 2, 0, [2]any{1, "aaa"}, [2]any{2, "aaa"}))
	if s.matchesTotal != 4 || s.uniqueTorrents != 3 || s.appliedTotal != 1 {
		t.Fatalf("%+v", s)
	}
}

func TestDashboardStats_SkipsMissingOrMalformedDetails(t *testing.T) {
	bad := "not json"
	s := stats(t, &domain.RunRecord{StartedAt: dashNow, MatchedCount: 3}, &domain.RunRecord{StartedAt: dashNow, MatchedCount: 1, DetailsJSON: &bad})
	if s.matchesTotal != 4 || s.uniqueTorrents != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestDashboardStats_BucketsTheLast24HoursOldestFirst(t *testing.T) {
	s := stats(t,
		dashRun(dashNow.Add(-30*time.Minute), 5, 2),
		dashRun(dashNow.Add(-20*time.Minute), 1, 1),
		dashRun(dashNow.Add(-23*time.Hour-10*time.Minute), 7, 0),
		dashRun(dashNow.Add(-30*time.Hour), 100, 100)) // outside the window
	h := s.hourly
	if len(h) != 24 {
		t.Fatal(len(h))
	}
	sum := 0
	for i := range h {
		if i > 0 && h[i-1].hour >= h[i].hour {
			t.Error("not oldest first")
		}
		sum += h[i].matched
	}
	if h[23].matched != 6 || h[23].applied != 3 || h[0].matched != 7 || h[0].applied != 0 || sum != 13 {
		t.Errorf("first %+v last %+v sum %d", h[0], h[23], sum)
	}
}

// ---- ToastsTests ----

// testCtx is a request context as ServeHTTP builds it, without running the pipeline.
func testCtx(s *Server, method, target string) *Ctx {
	r := httptest.NewRequest(method, target, nil)
	x := &Ctx{S: s, W: httptest.NewRecorder(), R: r, Ctx: r.Context(), status: 200}
	x.path = kestrelPath(r.URL.EscapedPath())
	x.originalPath = x.path
	x.query = parseQuery(r.URL.RawQuery)
	x.cookies = parseCookies(r.Header.Values("Cookie"))
	return x
}

func TestToasts_AddTwice_KeepsBothInOrder(t *testing.T) {
	x := testCtx(&Server{}, "GET", "/")
	x.addToast("success", "Saved.", nil)
	undo := "/Rules?handler=RestoreDeleted"
	x.addToast("error", "Then failed.", &undo)
	ts := peekToasts(x.tempData())
	if len(ts) != 2 || ts[0].kind != "success" || ts[0].message != "Saved." || ts[0].undoURL != nil ||
		ts[1].kind != "error" || ts[1].message != "Then failed." || domain.Str(ts[1].undoURL) != undo {
		t.Fatalf("%+v", ts)
	}
}

func hxTrigger(t *testing.T, x *Ctx) *jsonx.Element {
	t.Helper()
	h := strings.Join(x.W.Header()["HX-Trigger"], ",")
	for _, c := range h {
		if c >= 128 {
			t.Fatalf("non-ASCII header %q", h)
		}
	}
	e, err := jsonx.ParseElement([]byte(h))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func toastMessages(t *testing.T, e *jsonx.Element) []string {
	t.Helper()
	list, ok := e.GetFirst("qf-toast")
	if !ok {
		t.Fatal("no qf-toast")
	}
	var out []string
	for _, it := range list.Items {
		m, _ := it.GetFirst("message")
		out = append(out, m.Str)
	}
	return out
}

func TestToasts_Trigger(t *testing.T) {
	// Merges with an existing HX-Trigger header.
	x := testCtx(&Server{}, "GET", "/")
	x.W.Header()["HX-Trigger"] = []string{`{"other":1}`}
	x.triggerToast("info", "Hello")
	e := hxTrigger(t, x)
	if o, ok := e.GetFirst("other"); !ok || o.Raw != "1" {
		t.Error("other lost")
	}
	list, _ := e.GetFirst("qf-toast")
	if len(list.Items) != 1 {
		t.Fatal(list.Items)
	}
	if k, _ := list.Items[0].GetFirst("kind"); k.Str != "info" {
		t.Error(k.Str)
	}
	if m := toastMessages(t, e); m[0] != "Hello" {
		t.Error(m)
	}

	// Twice appends to the toast array.
	x = testCtx(&Server{}, "GET", "/")
	x.triggerToast("success", "One")
	x.triggerToast("error", "Two")
	if m := toastMessages(t, hxTrigger(t, x)); strings.Join(m, "|") != "One|Two" {
		t.Error(m)
	}

	// Response headers must be ASCII; a message with an em dash or quote must still round-trip.
	x = testCtx(&Server{}, "GET", "/")
	x.triggerToast("success", "Rule \"A\" saved — ok")
	if m := toastMessages(t, hxTrigger(t, x)); m[0] != "Rule \"A\" saved — ok" {
		t.Error(m)
	}
}

// ---- SourceTypeGuideTests ----

func TestSourceTypeGuide(t *testing.T) {
	for _, st := range domain.AllSourceTypes {
		if guideFor(st) == nil {
			t.Errorf("%s has no entry in SourceTypeGuide, so its instance form would have no hints.", st)
		}
	}
	for _, e := range sourceTypeGuide {
		g := e.g
		for name, v := range map[string]string{"Label": g.label, "BaseUrl": g.baseURL, "BaseUrlPlaceholder": g.baseURLPlaceholder,
			"Username": g.username, "Password": g.password, "ApiKey": g.apiKey, "ExtraConfig": g.extraConfig} {
			if domain.IsNullOrWhiteSpace(v) {
				t.Errorf("%s: %s is blank", e.t, name)
			}
		}
		copy := strings.ToLower(strings.Join([]string{g.label, g.baseURL, g.username, g.password, g.apiKey, g.extraConfig}, " "))
		if strings.Contains(copy, "streamystats") {
			t.Errorf("%s names a source type that no longer exists", e.t)
		}
		named := e.t == domain.Qbittorrent
		for _, k := range domain.SourceTypeNames {
			named = named || strings.Contains(copy, strings.ToLower(k))
		}
		if !named {
			t.Errorf("%s: help text names no source type", e.t)
		}
	}
	// The page binds guide.baseUrl / guide.apiKey and keys the map by the enum name.
	doc, err := jsonx.ParseElement([]byte(sourceGuideJSON()))
	if err != nil {
		t.Fatal(err)
	}
	jf, ok := doc.GetFirst("Jellyfin")
	if !ok {
		t.Fatal("no Jellyfin key")
	}
	for _, k := range []string{"baseUrl", "baseUrlPlaceholder", "apiKey", "extraConfig", "extraConfigPlaceholder"} {
		if _, ok := jf.GetFirst(k); !ok {
			t.Errorf("no %s", k)
		}
	}
}

// ---- HistoryQueryTests ----

var historyID int64 = 1000

func hrun(ruleID int, ago time.Duration, o domain.RunOutcome, applied, failed int, errMsg *string) *domain.RunRecord {
	historyID--
	fin := t0.Add(-ago + time.Second)
	return &domain.RunRecord{ID: historyID, RuleID: ruleID, StartedAt: t0.Add(-ago), FinishedAt: &fin, Outcome: o,
		ActionsExecutedCount: applied, ActionsFailedCount: failed, ErrorMessage: errMsg}
}

func quiet(ruleID int, ago time.Duration) *domain.RunRecord {
	return hrun(ruleID, ago, domain.RunSuccess, 0, 0, nil)
}

func applyHistory(t *testing.T, st *historyState, runs ...*domain.RunRecord) []*domain.RunRecord {
	t.Helper()
	out, err := st.apply(runs, ticksOf(t0))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestHistoryQuery_Apply(t *testing.T) {
	sp := func(s string) *string { return &s }
	if got := applyHistory(t, &historyState{rng: sp("1h")}, quiet(1, 10*time.Minute), quiet(1, 2*time.Hour)); len(got) != 1 {
		t.Error("1h:", len(got))
	}
	// A range overrides From and To.
	from, to := ticksOf(t0.AddDate(0, 0, -10)), ticksOf(t0.AddDate(0, 0, -5))
	if got := applyHistory(t, &historyState{from: &from, to: &to, rng: sp("24h")}, quiet(1, 30*time.Hour), quiet(1, time.Hour)); len(got) != 1 {
		t.Error("range over from/to:", len(got))
	}
	if got := applyHistory(t, &historyState{appliedOnly: true}, hrun(1, time.Minute, domain.RunSuccess, 2, 0, nil), quiet(1, 2*time.Minute)); len(got) != 1 {
		t.Error("applied only:", len(got))
	}
	got := applyHistory(t, &historyState{failuresOnly: true},
		hrun(1, time.Minute, domain.RunFailed, 0, 0, nil),
		hrun(1, 2*time.Minute, domain.RunPartialFailure, 0, 0, nil),
		hrun(1, 3*time.Minute, domain.RunSuccess, 0, 1, nil),
		quiet(1, 4*time.Minute))
	if len(got) != 3 {
		t.Error("failures only:", len(got))
	}
}

func TestHistoryQuery_Page(t *testing.T) {
	var runs []*domain.RunRecord
	for i := 0; i < 120; i++ {
		runs = append(runs, quiet(1, time.Duration(i)*time.Minute))
	}
	items, total := pageRuns(runs, 2, 50)
	if total != 120 || len(items) != 50 || items[0] != runs[50] || items[49] != runs[99] {
		t.Fatal(total, len(items))
	}
	// Out-of-range pages are clamped.
	runs = runs[:10]
	for _, p := range []int{99, 0} {
		if items, _ := pageRuns(runs, p, 50); len(items) != 10 || items[0] != runs[0] {
			t.Errorf("page %d: %d", p, len(items))
		}
	}
}

func TestHistoryQuery_Group_CollapsesConsecutiveIdenticalQuietRuns(t *testing.T) {
	boom := "boom"
	runs := []*domain.RunRecord{
		quiet(1, time.Minute), quiet(1, 2*time.Minute), quiet(1, 3*time.Minute),
		quiet(2, 4*time.Minute),                              // different rule
		hrun(1, 5*time.Minute, domain.RunSuccess, 1, 0, nil), // did something
		quiet(1, 6*time.Minute),
		hrun(1, 7*time.Minute, domain.RunFailed, 0, 0, &boom),
	}
	groups := groupRuns(runs)
	var sizes []string
	for _, g := range groups {
		sizes = append(sizes, strconv.Itoa(len(g)))
	}
	if strings.Join(sizes, ",") != "3,1,1,1,1" || groups[0][0] != runs[0] {
		t.Fatal(sizes)
	}
}

// ---- SandboxModelTests ----

func sandboxRun(t *testing.T, a *app, sql *string) *sandboxState {
	t.Helper()
	x := testCtx(a.srv, "POST", "/Sandbox")
	st := &sandboxState{sql: sql}
	if err := st.run(x); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestSandbox_Tables_ListColumnsWithTheirTypes(t *testing.T) {
	st := sandboxRun(t, newApp(t), domain.Ptr("SELECT * FROM qbittorrent LIMIT 20"))
	for _, tb := range st.tables {
		if tb.name != "qbittorrent" {
			continue
		}
		has := map[sandboxColumn]bool{}
		for _, c := range tb.columns {
			has[c] = true
		}
		if !has[sandboxColumn{"size_bytes", "INTEGER"}] || !has[sandboxColumn{"name", "TEXT"}] {
			t.Fatal(tb.columns)
		}
		return
	}
	t.Fatal("no qbittorrent table")
}

func TestSandbox_Get_DefersTablesWithoutBuildingASnapshot(t *testing.T) {
	a := signedIn(t)
	res, body := a.get("/Sandbox")
	if res.StatusCode != 200 {
		t.Fatal(res.StatusCode)
	}
	x := testCtx(a.srv, "GET", "/Sandbox")
	st := &sandboxState{}
	x.W = httptest.NewRecorder()
	if err := sandboxGet(x, st); err != nil {
		t.Fatal(err)
	}
	if !st.tablesDeferred || len(st.tables) != 0 {
		t.Fatalf("deferred %v, %d tables", st.tablesDeferred, len(st.tables))
	}
	_ = body
}

func TestSandbox_Run_ExposesColumnsAndRowsForTheResultsGrid(t *testing.T) {
	st := sandboxRun(t, newApp(t), domain.Ptr("SELECT 1 AS a, 'x' AS b"))
	if st.err != nil {
		t.Fatal(*st.err)
	}
	if strings.Join(st.columns, ",") != "a,b" || len(st.rows) != 1 || st.rows[0][0] != int64(1) || st.rows[0][1] != "x" {
		t.Fatalf("%v %v", st.columns, st.rows)
	}
}

// ---- RuleEditSaveTests ----

func TestRuleEdit_Save_WithNoTargetInstances_MeansAllInstances(t *testing.T) {
	a := signedIn(t)
	res, _ := a.post("/Rules/Edit?handler=Save", url.Values{
		"Input.Name": {"All of them"}, "Input.CronExpression": {"*/15 * * * *"}, "Input.TimeZoneId": {"UTC"},
		"Input.UseAdvancedSql": {"true"}, "Input.AdvancedSql": {domain.AdvancedSQLNewRule},
		"Input.ActionsJson": {`[{"type":"add_tags","Tags":["x"]}]`},
	})
	if res.StatusCode != 302 {
		t.Fatal(res.StatusCode)
	}
	rules, err := a.st.AllRules(bg)
	if err != nil || len(rules) != 1 || rules[0].TargetInstanceIDsJSON != "[]" {
		t.Fatal(err, rules)
	}
}

// ---- InstanceConnectionTesterTests ----

func addInstance(t *testing.T, st *store.Store, name, baseURL string, enabled bool) *domain.Instance {
	t.Helper()
	i := &domain.Instance{Name: name, SourceType: domain.Jellyfin, BaseURL: baseURL, Enabled: enabled, TimeoutSeconds: 30, VerifySsl: true}
	u := st.Begin()
	u.InsertInstance(i)
	if err := u.Save(bg); err != nil {
		t.Fatal(err)
	}
	return i
}

func reload(t *testing.T, st *store.Store, id int) *domain.Instance {
	t.Helper()
	i, err := st.InstanceByID(bg, id)
	if err != nil || i == nil {
		t.Fatal(err)
	}
	return i
}

func TestRecordTest_StoresStatusLatencyTimeAndTruncatedMessage(t *testing.T) {
	var i domain.Instance
	recordTest(&i, domain.ConnectionTestResult{Success: true, Message: domain.Ptr("Connected to Jellyfin."), Duration: 42400 * time.Microsecond})
	if i.LastTestSucceeded == nil || !*i.LastTestSucceeded || i.LastTestLatencyMs == nil || *i.LastTestLatencyMs != 42 ||
		domain.Str(i.LastTestMessage) != "Connected to Jellyfin." || i.LastTestedAt == nil || time.Since(*i.LastTestedAt).Abs() > time.Minute {
		t.Fatalf("%+v", i)
	}
	recordTest(&i, domain.ConnectionTestResult{Success: false, Message: domain.Ptr(strings.Repeat("x", 800)), Duration: 5 * time.Millisecond})
	if *i.LastTestSucceeded || len(domain.Str(i.LastTestMessage)) != 500 {
		t.Fatalf("%v %d", *i.LastTestSucceeded, len(domain.Str(i.LastTestMessage)))
	}
}

func TestTestAndRecord(t *testing.T) {
	a := newApp(t)
	jf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ServerName":"jf","Version":"10.10.0","ProductName":"Jellyfin Server","Id":"x"}`))
	}))
	defer jf.Close()

	inst := addInstance(t, a.st, "jf1", jf.URL, true)
	x := testCtx(a.srv, "POST", "/Instances")
	r, err := x.testAndRecord(inst.ID)
	if err != nil || r == nil {
		t.Fatal(r, err)
	}
	stored := reload(t, a.st, inst.ID)
	if stored.LastTestSucceeded == nil || *stored.LastTestSucceeded != r.Success || stored.LastTestedAt == nil || stored.LastTestLatencyMs == nil {
		t.Fatalf("%+v", stored)
	}
	if !r.Success {
		t.Fatalf("connection test failed: %s", domain.Str(r.Message))
	}

	if r, err := x.testAndRecord(999); err != nil || r != nil {
		t.Fatal("unknown instance:", r, err)
	}
}

func TestTestAll_TestsOnlyEnabledInstances_AndCountsSuccesses(t *testing.T) {
	a := newApp(t)
	jf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ServerName":"jf","Version":"10.10.0","ProductName":"Jellyfin Server","Id":"x"}`))
	}))
	defer jf.Close()
	ia := addInstance(t, a.st, "a", jf.URL, true)
	ib := addInstance(t, a.st, "b", jf.URL, true)
	off := addInstance(t, a.st, "off", jf.URL, false)
	ok, total, err := testCtx(a.srv, "POST", "/Instances").testAll()
	if err != nil || ok != 2 || total != 2 {
		t.Fatal(ok, total, err)
	}
	if reload(t, a.st, ia.ID).LastTestedAt == nil || reload(t, a.st, ib.ID).LastTestedAt == nil || reload(t, a.st, off.ID).LastTestedAt != nil {
		t.Fatal("wrong instances tested")
	}
}

// ---- RulesIndexHandlerTests ----

func addRule(t *testing.T, st *store.Store, name string) *domain.Rule {
	t.Helper()
	r := &domain.Rule{Name: name, Enabled: true, Priority: 5, CronExpression: "*/5 * * * *", TimeZoneID: "UTC",
		ConditionTreeJSON: `{"kind":"group"}`, ActionsJSON: "[]", TargetInstanceIDsJSON: "[1]",
		UseAdvancedSQL: true, AdvancedSQL: domain.Ptr("SELECT 1 AS instance_id, 'h' AS torrent_hash")}
	u := st.Begin()
	u.InsertRule(r)
	if err := u.Save(bg); err != nil {
		t.Fatal(err)
	}
	return r
}

func findRule(t *testing.T, st *store.Store, id int) *domain.Rule {
	t.Helper()
	r, err := st.RuleByID(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func ids(rs ...*domain.Rule) []string {
	var out []string
	for _, r := range rs {
		out = append(out, strconv.Itoa(r.ID))
	}
	return out
}

func TestRules_Bulk(t *testing.T) {
	a := signedIn(t)
	ra, rb, rc := addRule(t, a.st, "a"), addRule(t, a.st, "b"), addRule(t, a.st, "c")
	a.post("/Rules?handler=Bulk", url.Values{"op": {"disable"}, "ids": ids(ra, rb)})
	if findRule(t, a.st, ra.ID).Enabled || findRule(t, a.st, rb.ID).Enabled || !findRule(t, a.st, rc.ID).Enabled {
		t.Error("disable touched the wrong rules")
	}
	if m := a.lastToast(); m != "Disabled 2 rule(s)." {
		t.Error(m)
	}

	a.post("/Rules?handler=Bulk", url.Values{"op": {"run"}, "ids": ids(ra, rb)})
	for _, r := range []*domain.Rule{ra, rb} {
		if run, err := a.st.LatestRunForRule(bg, r.ID); err != nil || run == nil {
			t.Errorf("rule %d was not run: %v", r.ID, err)
		}
	}
	if run, _ := a.st.LatestRunForRule(bg, rc.ID); run != nil {
		t.Error("an unselected rule ran")
	}

	a.post("/Rules?handler=Bulk", url.Values{"op": {"delete"}, "ids": ids(ra, rb)})
	if findRule(t, a.st, ra.ID) != nil || findRule(t, a.st, rb.ID) != nil {
		t.Error("bulk delete kept a rule")
	}
}

func TestRules_SetPriority_UpdatesIt(t *testing.T) {
	a := signedIn(t)
	r := addRule(t, a.st, "a")
	a.post("/Rules?handler=SetPriority&id="+strconv.Itoa(r.ID), url.Values{"priority": {"42"}})
	if p := findRule(t, a.st, r.ID).Priority; p != 42 {
		t.Fatal(p)
	}
}

func deleteRule(a *app, r *domain.Rule) {
	a.post("/Rules?handler=Delete&id="+strconv.Itoa(r.ID), nil)
}

func restore(a *app) { a.post("/Rules?handler=RestoreDeleted", nil) }

func TestRules_Delete_ThenRestore_BringsTheRuleBackUnderTheSameId(t *testing.T) {
	a := signedIn(t)
	r := addRule(t, a.st, "a")
	deleteRule(a, r)
	if findRule(t, a.st, r.ID) != nil {
		t.Fatal("not deleted")
	}
	if ts := a.toasts(); len(ts) == 0 || domain.Str(ts[len(ts)-1].undoURL) != "/Rules?handler=RestoreDeleted" {
		t.Fatal("no undo link")
	}
	restore(a)
	got := findRule(t, a.st, r.ID)
	if got == nil || got.Name != "a" || got.CronExpression != "*/5 * * * *" || got.TargetInstanceIDsJSON != "[1]" ||
		domain.Str(got.AdvancedSQL) != "SELECT 1 AS instance_id, 'h' AS torrent_hash" {
		t.Fatalf("%+v", got)
	}
	if m := a.lastToast(); m != `Restored rule "a".` {
		t.Error(m)
	}
	// A second restore has nothing to undo.
	restore(a)
	if m := a.lastToast(); m != "Nothing to undo." {
		t.Error(m)
	}
	if rules, _ := a.st.AllRules(bg); len(rules) != 1 {
		t.Error(len(rules))
	}
}

func TestRules_TwoDeletes_RestoreBringsBackTheLatest(t *testing.T) {
	a := signedIn(t)
	ra, rb := addRule(t, a.st, "a"), addRule(t, a.st, "b")
	deleteRule(a, ra)
	deleteRule(a, rb)
	restore(a)
	if findRule(t, a.st, ra.ID) != nil || findRule(t, a.st, rb.ID) == nil {
		t.Fatal("restored the wrong rule")
	}
}

func TestRules_Restore_WhenTheNameWasTakenSince_FailsPolitely(t *testing.T) {
	a := signedIn(t)
	r := addRule(t, a.st, "a")
	deleteRule(a, r)
	addRule(t, a.st, "a")
	restore(a)
	if m := a.lastToast(); m != `Can't restore "a": another rule now has that name.` {
		t.Fatal(m)
	}
}
