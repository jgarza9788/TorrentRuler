package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

// Ported from SourceFieldCatalogTests and RuleSchedulerServiceTests.

// Every documented field is compiled and executed against a real (empty) snapshot, so the
// catalog and the snapshot DDL cannot drift apart.
func TestCatalog_EveryDocumentedField_CompilesAndRunsAgainstTheSnapshot(t *testing.T) {
	db := emptySnapshot(t)
	for _, tk := range CatalogTypeKeys {
		typ, _ := CatalogType(tk)
		for _, f := range typ.Fields.Values() {
			key := tk + ".*." + f.Key
			q, err := Compile(cmp(key, domain.OpIsNotNull, nil), Lenient, nil)
			if err != nil {
				t.Errorf("%s: %v", key, err)
				continue
			}
			if m := runCompiled(t, db, q); len(m) != 0 {
				t.Errorf("%s: %v", key, m)
			}
			if f.Description == "" {
				t.Errorf("%s has no description", key)
			}
		}
	}
}

func TestCatalog_EveryEnumSourceType_HasACatalogEntry(t *testing.T) {
	for _, st := range domain.AllSourceTypes {
		if _, ok := CatalogType(domain.TypeKey(st)); !ok {
			t.Errorf("%s has no catalog entry -- a rule could never address it.", st)
		}
	}
	if _, ok := CatalogType(domain.StorageTypeKey); !ok {
		t.Error("no storage entry")
	}
}

func TestCatalog_FieldShapes(t *testing.T) {
	prefixes := map[string]bool{}
	for _, tk := range CatalogTypeKeys {
		typ, _ := CatalogType(tk)
		if prefixes[typ.AliasPrefix] {
			t.Errorf("alias prefix %q is shared", typ.AliasPrefix)
		}
		prefixes[typ.AliasPrefix] = true
		for _, f := range typ.Fields.Values() {
			if (f.RowExpression == "") == (f.AggregateExpression == "") {
				t.Errorf("%s.%s must define exactly one of RowExpression / AggregateExpression.", tk, f.Key)
			}
			if typ.Correlation != CorrelationPathKey && f.IsAggregate() {
				t.Errorf("%s.%s: only correlated sources expose aggregates", tk, f.Key)
			}
		}
	}
}

func TestCatalog_MediaHistoryTypes_OnlyExposeFieldsTheirAdapterCanPopulate(t *testing.T) {
	for _, st := range domain.MediaHistoryTypes() {
		typ, _ := CatalogType(domain.TypeKey(st))
		media, history := false, false
		for _, f := range typ.Fields.Values() {
			media = media || f.KindFilter == KindMedia
			history = history || f.KindFilter == KindHistory
		}
		if media != domain.ProvidesMedia(st) || history != domain.ProvidesWatchHistory(st) {
			t.Errorf("%s: media %v history %v", st, media, history)
		}
	}
	has := func(tk, f string) bool {
		typ, _ := CatalogType(tk)
		_, ok := typ.Fields.Get(f)
		return ok
	}
	if has("plex", "days_since_last_watched") || !has("jellyfin", "days_since_last_watched") ||
		!has("tautulli", "days_since_last_watched") || has("tautulli", "added_at") {
		t.Error("unexpected field availability")
	}
}

func exampleRules(t *testing.T) []*jsonx.Element {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "examples", "example-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	doc := el(t, string(data))
	rules, ok := doc.GetFirst("Rules")
	if !ok || len(rules.Items) == 0 {
		t.Fatal("no Rules")
	}
	return rules.Items
}

func prop(t *testing.T, e *jsonx.Element, name string) string {
	t.Helper()
	v, ok := e.GetFirst(name)
	if !ok {
		t.Fatalf("no %s", name)
	}
	return v.Str
}

func fieldsIn(n *jsonx.Element) []string {
	var out []string
	if f, ok := n.GetFirst("Field"); ok {
		out = append(out, f.Str)
	}
	for _, name := range []string{"Condition", "Child"} {
		if c, ok := n.GetFirst(name); ok {
			out = append(out, fieldsIn(c)...)
		}
	}
	if cs, ok := n.GetFirst("Children"); ok {
		for _, c := range cs.Items {
			out = append(out, fieldsIn(c)...)
		}
	}
	return out
}

func TestExampleRules_UseOnlyThreeSegmentKeys(t *testing.T) {
	for _, r := range exampleRules(t) {
		for _, f := range fieldsIn(el(t, prop(t, r, "ConditionTreeJson"))) {
			key, msg := ParseFieldKey(&f)
			if msg != "" {
				t.Error(msg)
				continue
			}
			// Examples ship to installs whose instance names can't be known, so they address any
			// instance -- except storage, whose path name is part of the question.
			if !key.IsWildcardInstance() && key.Type != domain.StorageTypeKey {
				t.Errorf("Example rule '%s' names instance '%s'; use '*'.", prop(t, r, "Name"), key.Instance)
			}
		}
	}
}

func TestExampleRules_UseOnlyShapesTheVisualBuilderCanRender(t *testing.T) {
	var renderable func(n *jsonx.Element, rule string)
	renderable = func(n *jsonx.Element, rule string) {
		kind := prop(t, n, "kind")
		if kind != "group" && kind != "comparison" && kind != "exists" {
			t.Errorf("Example rule '%s' uses a '%s' node, which the visual builder cannot render.", rule, kind)
		}
		if cs, ok := n.GetFirst("Children"); ok {
			for _, c := range cs.Items {
				renderable(c, rule)
			}
		}
		if c, ok := n.GetFirst("Condition"); ok {
			renderable(c, rule)
		}
	}
	for _, r := range exampleRules(t) {
		tree := el(t, prop(t, r, "ConditionTreeJson"))
		if prop(t, tree, "kind") != "group" {
			t.Errorf("%s: root is not a group", prop(t, r, "Name"))
		}
		renderable(tree, prop(t, r, "Name"))
	}
}

func mkRule(cron string, lastRun *time.Time) *domain.Rule {
	return &domain.Rule{Name: "test-rule", Enabled: true, CronExpression: cron, TimeZoneID: "UTC", ConditionTreeJSON: "{}",
		ActionsJSON: "[]", TargetInstanceIDsJSON: "[]", LastRunAt: lastRun}
}

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func atP(s string) *time.Time { t := at(s); return &t }

func TestNextRunAt(t *testing.T) {
	next, err := NextRunAt(mkRule("*/5 * * * *", atP("2026-01-01T00:00:00Z")), at("2026-01-01T00:03:00Z"))
	if err != nil || next == nil || !next.Equal(at("2026-01-01T00:05:00Z")) {
		t.Errorf("next occurrence: %v %v", next, err)
	}
	// An overdue rule is picked up on the next tick, so "now" is the honest answer.
	now := at("2026-01-01T00:12:00Z")
	next, err = NextRunAt(mkRule("*/5 * * * *", atP("2026-01-01T00:00:00Z")), now)
	if err != nil || next == nil || !next.Equal(now) {
		t.Errorf("overdue: %v %v", next, err)
	}
	next, err = NextRunAt(mkRule("not a cron", nil), time.Now().UTC())
	if err != nil || next != nil {
		t.Errorf("invalid: %v %v", next, err)
	}
}

func TestIsRuleDue(t *testing.T) {
	for _, c := range []struct {
		cron    string
		lastRun *time.Time
		now     string
		want    bool
	}{
		{"*/5 * * * *", atP("2026-01-01T00:00:00Z"), "2026-01-01T00:05:00Z", true},
		{"*/5 * * * *", atP("2026-01-01T00:00:00Z"), "2026-01-01T00:03:00Z", false},
		{"*/5 * * * *", nil, "2026-01-01T00:05:00Z", true},                          // never run: one-minute lookback
		{"*/1 * * * *", atP("2026-01-01T00:00:00Z"), "2026-01-01T01:00:00Z", false}, // fails validation
		{"0 3 * * *", atP("2026-01-01T03:00:00Z"), "2026-01-01T03:01:00Z", false},
	} {
		got, err := IsRuleDue(mkRule(c.cron, c.lastRun), at(c.now))
		if err != nil || got != c.want {
			t.Errorf("%s last=%v now=%s: got %v (%v)", c.cron, c.lastRun, c.now, got, err)
		}
	}
}
