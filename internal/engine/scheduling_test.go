package engine

import (
	"strings"
	"testing"

	"github.com/jgarza9788/torrentruler/internal/cron"
	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/tzinfo"
)

// Ported from TorrentRuler.Tests: AdvancedSqlTemplateTests, SqlGuardTests,
// CronDescriptionServiceTests, RuleRunGateTests, CronValidatorTests.

func TestFromLegacyWhere_PrependsHeader(t *testing.T) {
	got := domain.FromLegacyWhere(domain.Ptr("  t.ratio > 2 "))
	want := "SELECT DISTINCT t.instance_id AS instance_id, t.hash AS torrent_hash\nFROM qbittorrent t\nWHERE t.ratio > 2"
	if got == nil || *got != want {
		t.Fatalf("got %v", got)
	}
}

func TestFromLegacyWhere_LeavesBlankAlone(t *testing.T) {
	if got := domain.FromLegacyWhere(nil); got != nil {
		t.Fatalf("nil: got %q", *got)
	}
	for _, w := range []string{"", "   "} {
		got := domain.FromLegacyWhere(domain.Ptr(w))
		if got == nil || *got != w {
			t.Fatalf("%q: got %v", w, got)
		}
	}
}

func TestNewRule_EndsWithAnAlwaysTrueWhere(t *testing.T) {
	if !strings.HasSuffix(domain.AdvancedSQLNewRule, "WHERE 1 = 1") {
		t.Fatal(domain.AdvancedSQLNewRule)
	}
}

func TestSqlGuard_Allows(t *testing.T) {
	for _, sql := range []string{
		"SELECT 1",
		"  with x AS (SELECT 1) SELECT * FROM x",
		"SELECT * FROM qbittorrent t WHERE t.name LIKE '%update%'",
		"SELECT * FROM qbittorrent t WHERE t.category = 'Delete Me'",
		"SELECT replace(t.name, '.', ' ') FROM qbittorrent t",
		"SELECT * FROM pragma_table_info('qbittorrent')",
		"SELECT 1 -- ; DROP TABLE x\n",
		"SELECT 1 /* DELETE */;",
	} {
		if msg := SqlGuardCheck(sql, false); msg != "" {
			t.Errorf("%q: %s", sql, msg)
		}
	}
}

func TestSqlGuard_Rejects(t *testing.T) {
	for _, c := range [][2]string{
		{"", "SQL cannot be empty."},
		{"SELECT 1; SELECT 2", "Only a single statement is allowed."},
		{"UPDATE qbittorrent SET name = 'x'", "Only SELECT or WITH … SELECT queries are allowed."},
		{"WITH x AS (SELECT 1) DELETE FROM qbittorrent", "'DELETE' is not allowed."},
		{"SELECT * FROM pragma_table_info('x') WHERE 1 AND (PRAGMA)", "'PRAGMA' is not allowed."},
		{"SELECT 1 WHERE 1 IN (REPLACE INTO x VALUES (1))", "'REPLACE' is not allowed."},
		{"EXPLAIN SELECT 1", "Only SELECT or WITH … SELECT queries are allowed."},
	} {
		if msg := SqlGuardCheck(c[0], false); msg != c[1] {
			t.Errorf("%q: got %q, want %q", c[0], msg, c[1])
		}
	}
}

func TestSqlGuard_AllowsExplain_WhenAsked(t *testing.T) {
	if msg := SqlGuardCheck("EXPLAIN QUERY PLAN SELECT 1", true); msg != "" {
		t.Fatal(msg)
	}
}

func TestDescribeCron_ContainsTheKeyDetail(t *testing.T) {
	for _, c := range [][2]string{{"*/15 * * * *", "15"}, {"0 3 * * *", "3:00 AM"}} {
		if d := DescribeCron(domain.Ptr(c[0])); !strings.Contains(d, c[1]) {
			t.Errorf("%s: %q lacks %q", c[0], d, c[1])
		}
	}
}

func TestDescribeCron_DoesNotThrow_OnInvalidExpression(t *testing.T) {
	if d := DescribeCron(domain.Ptr("garbage")); domain.IsNullOrWhiteSpace(d) {
		t.Fatal("empty description")
	}
}

func TestCommonSchedulePresets_AreAllValidCronExpressions(t *testing.T) {
	for _, p := range CommonSchedulePresets {
		r := mustValidate(t, p.CronExpression, "UTC")
		if !r.IsValid {
			t.Errorf("Preset '%s' failed validation: %s", p.CronExpression, domain.Str(r.ErrorMessage))
		}
	}
}

func TestRuleRunGate(t *testing.T) {
	g := NewRuleRunGate()
	if !g.TryEnter(1) || !g.IsInFlight(1) {
		t.Fatal("new rule should enter")
	}
	if g.TryEnter(1) {
		t.Fatal("re-entry while in flight")
	}
	if !g.TryEnter(2) {
		t.Fatal("different rules must not block each other")
	}
	g.Exit(1)
	if g.IsInFlight(1) || !g.TryEnter(1) {
		t.Fatal("exit should release the rule")
	}
}

func mustValidate(t *testing.T, expr, tz string) CronValidationResult {
	t.Helper()
	r, err := ValidateCron(domain.Ptr(expr), domain.Ptr(tz))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestValidateCron(t *testing.T) {
	if !mustValidate(t, "*/5 * * * *", "UTC").IsValid {
		t.Error("every five minutes should be allowed")
	}
	if !mustValidate(t, "0 3 * * *", "UTC").IsValid {
		t.Error("daily should be allowed")
	}
	r := mustValidate(t, "*/1 * * * *", "UTC")
	if r.IsValid || !strings.Contains(domain.Str(r.ErrorMessage), "5-minute minimum") {
		t.Errorf("every minute: %+v", domain.Str(r.ErrorMessage))
	}
	if mustValidate(t, "*/2 * * * *", "UTC").IsValid {
		t.Error("every two minutes should be rejected")
	}
	r = mustValidate(t, "not a cron expression", "UTC")
	if r.IsValid || !strings.Contains(domain.Str(r.ErrorMessage), "Invalid cron expression") {
		t.Errorf("bad syntax: %s", domain.Str(r.ErrorMessage))
	}
	r = mustValidate(t, "0 3 * * *", "Not/ARealZone")
	if r.IsValid || !strings.Contains(domain.Str(r.ErrorMessage), "timezone") {
		t.Errorf("bad zone: %s", domain.Str(r.ErrorMessage))
	}
}

func TestNextOccurrences_ReturnsRequestedCount_InAscendingOrder(t *testing.T) {
	c, err := cron.Parse("0 3 * * *")
	if err != nil {
		t.Fatal(err)
	}
	utc, err := tzinfo.FindSystemTimeZoneById("UTC", false)
	if err != nil {
		t.Fatal(err)
	}
	occ, err := NextOccurrences(c, utc, dotnet.Ticks(dotnet.UtcNow()), 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(occ) != 3 || !(occ[0] < occ[1] && occ[1] < occ[2]) {
		t.Fatalf("%v", occ)
	}
	for _, o := range occ {
		if h := (o / tzinfo.TicksPerHour) % 24; h != 3 {
			t.Errorf("hour %d", h)
		}
	}
}
