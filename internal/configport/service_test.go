package configport

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/store"
)

// Ported from ImportPreviewTests and RuleConfigCompatTests.

var bg = context.Background()

func newService(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "torrentruler.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(bg); err != nil {
		t.Fatal(err)
	}
	return &Service{Store: st}
}

func newRule(name, cron string) *domain.Rule {
	return &domain.Rule{Name: name, Enabled: true, TimeZoneID: "UTC", CronExpression: cron, ConditionTreeJSON: "{}", ActionsJSON: "[]", TargetInstanceIDsJSON: "[]"}
}

func save(t *testing.T, s *Service, f func(u *store.UnitOfWork)) {
	t.Helper()
	u := s.Store.Begin()
	f(u)
	if err := u.Save(bg); err != nil {
		t.Fatal(err)
	}
}

// seeded is ImportPreviewTests' fixture: one rule, one instance, one storage path.
func seeded(t *testing.T) *Service {
	s := newService(t)
	save(t, s, func(u *store.UnitOfWork) {
		u.InsertRule(newRule("Tag old", "0 4 * * *"))
		u.InsertInstance(&domain.Instance{Name: "qbt1", SourceType: domain.Qbittorrent, BaseURL: "http://qbt:8080", Enabled: true, TimeoutSeconds: 30, VerifySsl: true})
		u.InsertStoragePath(&domain.StoragePathConfig{Name: "downloads", Path: "/downloads", Enabled: true, FolderSizeScanIntervalMinutes: 60})
	})
	return s
}

func export(t *testing.T, s *Service, f Format, rules bool) string {
	t.Helper()
	var out string
	var err error
	if rules {
		out, err = s.ExportRules(bg, f)
	} else {
		out, err = s.ExportConfig(bg, f)
	}
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func preview(t *testing.T, s *Service, content string, f Format, kind string) *ImportPreview {
	t.Helper()
	p, err := s.PreviewImport(bg, content, f, kind)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPreview_ReimportingAnExport_ChangesNothing(t *testing.T) {
	for _, f := range []Format{JSON, YAML} {
		s := seeded(t)
		rules := preview(t, s, export(t, s, f, true), f, "rules")
		config := preview(t, s, export(t, s, f, false), f, "config")
		if rules.Error != nil || config.Error != nil {
			t.Fatalf("%s: %v %v", f, rules.Error, config.Error)
		}
		has := map[string]bool{}
		for _, c := range append(rules.Changes, config.Changes...) {
			if c.Kind != ChangeUnchanged {
				t.Errorf("%s: %+v", f, c)
			}
			has[c.Section+"/"+c.Name] = true
			has[c.Section] = true
		}
		if !has["Instance/qbt1"] || !has["StoragePath/downloads"] || !has["Settings"] {
			t.Errorf("%s: %v", f, has)
		}
	}
}

func TestPreview_NewRuleIsAnAdd_ChangedCronIsAnUpdateNamingTheField(t *testing.T) {
	s := seeded(t)
	js := export(t, s, JSON, true)
	js = strings.ReplaceAll(js, `"0 4 * * *"`, `"0 5 * * *"`)
	js = strings.ReplaceAll(js, `"Rules": [`, `"Rules": [{"Name":"Brand new","CronExpression":"*/15 * * * *","ConditionTreeJson":"{}","ActionsJson":"[]","TargetInstanceIdsJson":"[]"},
`)
	p := preview(t, s, js, JSON, "rules")
	if p.Error != nil {
		t.Fatal(*p.Error)
	}
	byName := map[string]ImportChange{}
	for _, c := range p.Changes {
		byName[c.Name] = c
	}
	if byName["Brand new"].Kind != ChangeAdd {
		t.Error("Brand new:", byName["Brand new"])
	}
	if u := byName["Tag old"]; u.Kind != ChangeUpdate || strings.Join(u.ChangedFields, ",") != "CronExpression" {
		t.Error("Tag old:", u)
	}
}

func TestPreview_MalformedContent_ReportsAnError_WithoutThrowing(t *testing.T) {
	p := preview(t, seeded(t), "Rules: [ {{ not yaml", YAML, "rules")
	if p.Error == nil || len(p.Changes) != 0 {
		t.Fatalf("%+v", p)
	}
}

func TestPreview_NeverWrites(t *testing.T) {
	s := seeded(t)
	before, err := s.Store.AllRules(bg)
	if err != nil {
		t.Fatal(err)
	}
	preview(t, s, strings.ReplaceAll(export(t, s, JSON, true), `"0 4 * * *"`, `"0 5 * * *"`), JSON, "rules")
	after, err := s.Store.AllRules(bg)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 1 || after[0].CronExpression != before[0].CronExpression || !after[0].UpdatedAt.Equal(before[0].UpdatedAt) {
		t.Fatalf("%+v -> %+v", before[0], after[0])
	}
}

func ruleFile(f Format, sqlFields string) string {
	if f == JSON {
		return `{"Rules":[{"Name":"R","CronExpression":"* * * * *","ConditionTreeJson":"{}","ActionsJson":"[]",
           "TargetInstanceIdsJson":"[]","UseAdvancedSql":true,` + sqlFields + `}]}`
	}
	return "Rules:\n- Name: R\n  CronExpression: '* * * * *'\n  ConditionTreeJson: '{}'\n  ActionsJson: '[]'\n  TargetInstanceIdsJson: '[]'\n  UseAdvancedSql: true\n" + sqlFields
}

func ruleField(f Format, key, value string) string {
	if f == JSON {
		return `"` + key + `":"` + value + `"`
	}
	return "  " + key + ": '" + value + "'"
}

func storedSQL(t *testing.T, s *Service) *string {
	t.Helper()
	r, err := s.Store.RuleByName(bg, "R")
	if err != nil || r == nil {
		t.Fatal(err)
	}
	return r.AdvancedSQL
}

func importRules(t *testing.T, s *Service, content string, f Format) {
	t.Helper()
	if err := s.ImportRules(bg, content, f); err != nil {
		t.Fatal(err)
	}
}

func TestImport_LegacyWhere_IsConvertedToFullQuery(t *testing.T) {
	for _, f := range []Format{JSON, YAML} {
		s := newService(t)
		importRules(t, s, ruleFile(f, ruleField(f, "AdvancedSqlWhere", "t.ratio > 2")), f)
		if got, want := domain.Str(storedSQL(t, s)), *domain.FromLegacyWhere(domain.Ptr("t.ratio > 2")); got != want {
			t.Errorf("%s: %q", f, got)
		}
	}
}

func TestImport_NewFieldWins_WhenBothPresent(t *testing.T) {
	for _, f := range []Format{JSON, YAML} {
		s := newService(t)
		both := ruleField(f, "AdvancedSql", "SELECT 1 AS instance_id, 'h' AS torrent_hash") + "," + ruleField(f, "AdvancedSqlWhere", "t.ratio > 2")
		if f == YAML {
			both = ruleField(f, "AdvancedSql", "SELECT 1 AS instance_id, ''h'' AS torrent_hash") + "\n" + ruleField(f, "AdvancedSqlWhere", "t.ratio > 2")
		}
		importRules(t, s, ruleFile(f, both), f)
		if got := domain.Str(storedSQL(t, s)); got != "SELECT 1 AS instance_id, 'h' AS torrent_hash" {
			t.Errorf("%s: %q", f, got)
		}
	}
}

func advancedRule() *domain.Rule {
	r := newRule("R", "* * * * *")
	r.UseAdvancedSQL, r.AdvancedSQL = true, domain.Ptr(domain.AdvancedSQLNewRule)
	return r
}

func TestExport_WritesAdvancedSql_AndNeverTheLegacyKey(t *testing.T) {
	for _, f := range []Format{JSON, YAML} {
		s := newService(t)
		save(t, s, func(u *store.UnitOfWork) { u.InsertRule(advancedRule()) })
		out := export(t, s, f, true)
		if !strings.Contains(out, "AdvancedSql") || strings.Contains(strings.ToLower(out), "advancedsqlwhere") {
			t.Errorf("%s: %s", f, out)
		}
	}
}

func TestExportThenImport_RoundTripsTheQueryUnchanged(t *testing.T) {
	for _, f := range []Format{JSON, YAML} {
		s := newService(t)
		save(t, s, func(u *store.UnitOfWork) { u.InsertRule(advancedRule()) })
		importRules(t, s, export(t, s, f, true), f)
		if got := domain.Str(storedSQL(t, s)); got != domain.AdvancedSQLNewRule {
			t.Errorf("%s: %q", f, got)
		}
	}
}
