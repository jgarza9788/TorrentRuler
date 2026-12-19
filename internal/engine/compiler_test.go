package engine

import (
	"errors"
	"strings"
	"testing"

	"github.com/jgarza9788/torrentruler/internal/domain"
)

// Ported from ConditionSqlCompilerTests.

const selectPrefix = "SELECT DISTINCT t.instance_id AS instance_id, t.hash AS torrent_hash FROM qbittorrent t WHERE "

// configured: two qBittorrent instances, two history sources of different types, one storage path.
var configured = ResolutionFor([]InstanceRef{
	{1, "qbt1", domain.Qbittorrent},
	{2, "qbt2", domain.Qbittorrent},
	{3, "taut1", domain.Tautulli},
	{4, "jf1", domain.Jellyfin},
}, []string{"downloads"})

func compileWith(t *testing.T, n domain.ConditionNode, res *FieldResolutionContext, targets []int) *CompiledQuery {
	t.Helper()
	q, err := Compile(n, res, targets)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func compileFails(t *testing.T, n domain.ConditionNode, res *FieldResolutionContext) string {
	t.Helper()
	_, err := Compile(n, res, nil)
	var ce *CompileError
	if !errors.As(err, &ce) {
		t.Fatalf("expected ConditionCompileException, got %v", err)
	}
	return ce.Msg
}

// param checks a parameter by name, with C#'s Assert.Equal(object) type sensitivity.
func param(t *testing.T, q *CompiledQuery, name string, want any) {
	t.Helper()
	for _, x := range q.Params {
		if x.Name == name {
			if x.Value != want {
				t.Errorf("%s = %#v (%T), want %#v (%T)", name, x.Value, x.Value, want, want)
			}
			return
		}
	}
	t.Errorf("no parameter %s", name)
}

func sqlIs(t *testing.T, q *CompiledQuery, want string) {
	t.Helper()
	if q.SQL != want {
		t.Errorf("sql:\n got %s\nwant %s", q.SQL, want)
	}
}

func TestCompile_SimpleEquality_ProducesParameterizedSql(t *testing.T) {
	q := mustCompile(t, cmp("qbittorrent.*.category", domain.OpEq, el(t, `"linux"`)))
	sqlIs(t, q, selectPrefix+"(t.category = $p0)")
	param(t, q, "$p0", "linux")
}

func TestCompile_NamedTorrentInstance_RestrictsToThatInstance(t *testing.T) {
	q := compileWith(t, cmp("qbittorrent.qbt2.category", domain.OpEq, el(t, `"linux"`)), configured, nil)
	sqlIs(t, q, selectPrefix+"(t.instance = $p0 AND (t.category = $p1))")
	param(t, q, "$p0", "qbt2")
	param(t, q, "$p1", "linux")
}

func TestCompile_Groups(t *testing.T) {
	q := mustCompile(t, &domain.GroupNode{Operator: domain.And, Children: []domain.ConditionNode{
		cmp("qbittorrent.*.category", domain.OpEq, el(t, `"linux"`)),
		cmp("qbittorrent.*.state", domain.OpEq, el(t, `"uploading"`))}})
	sqlIs(t, q, selectPrefix+"((t.category = $p0) AND (t.state = $p1))")
	param(t, q, "$p0", "linux")
	param(t, q, "$p1", "uploading")

	q = mustCompile(t, &domain.GroupNode{Operator: domain.Or, Children: []domain.ConditionNode{
		cmp("qbittorrent.*.category", domain.OpEq, el(t, `"linux"`)),
		cmp("qbittorrent.*.category", domain.OpEq, el(t, `"tv"`))}})
	sqlIs(t, q, selectPrefix+"((t.category = $p0) OR (t.category = $p1))")

	q = mustCompile(t, &domain.GroupNode{Operator: domain.And, Children: []domain.ConditionNode{
		cmp("qbittorrent.*.state", domain.OpEq, el(t, `"uploading"`)),
		&domain.GroupNode{Operator: domain.Or, Children: []domain.ConditionNode{
			cmp("qbittorrent.*.category", domain.OpEq, el(t, `"linux"`)),
			cmp("qbittorrent.*.category", domain.OpEq, el(t, `"tv"`))}}}})
	sqlIs(t, q, selectPrefix+"((t.state = $p0) AND ((t.category = $p1) OR (t.category = $p2)))")

	sqlIs(t, mustCompile(t, &domain.GroupNode{Operator: domain.And, Children: []domain.ConditionNode{}}), selectPrefix+"(1=1)")
	sqlIs(t, mustCompile(t, &domain.GroupNode{Operator: domain.Or, Children: []domain.ConditionNode{}}), selectPrefix+"(0=1)")
}

func TestCompile_Not_WrapsChildInNegation(t *testing.T) {
	q := mustCompile(t, &domain.NotNode{Child: cmp("qbittorrent.*.state", domain.OpEq, el(t, `"error"`))})
	sqlIs(t, q, selectPrefix+"(NOT (t.state = $p0))")
}

func TestCompile_Operators(t *testing.T) {
	q := mustCompile(t, cmp("qbittorrent.*.category", domain.OpIn, el(t, `["linux","tv","movies"]`)))
	sqlIs(t, q, selectPrefix+"(t.category IN ($p0,$p1,$p2))")
	param(t, q, "$p0", "linux")
	param(t, q, "$p1", "tv")
	param(t, q, "$p2", "movies")

	sqlIs(t, mustCompile(t, cmp("qbittorrent.*.category", domain.OpIn, el(t, `[]`))), selectPrefix+"(0=1)")

	q = mustCompile(t, cmp("qbittorrent.*.tags", domain.OpContains, el(t, `"verified"`)))
	sqlIs(t, q, selectPrefix+"(t.tags LIKE $p0)")
	param(t, q, "$p0", "%verified%")

	q = mustCompile(t, cmp("qbittorrent.*.name", domain.OpMatches, el(t, `"(?i)s\\d{2}e\\d{2}"`)))
	sqlIs(t, q, selectPrefix+"(t.name REGEXP $p0)")
	param(t, q, "$p0", `(?i)s\d{2}e\d{2}`)

	q = mustCompile(t, cmp("qbittorrent.*.name", domain.OpNotMatches, el(t, `"sample"`)))
	sqlIs(t, q, selectPrefix+"(t.name NOT REGEXP $p0)")
	param(t, q, "$p0", "sample")

	compileFails(t, cmp("qbittorrent.*.size_bytes", domain.OpMatches, el(t, `"42"`)), Lenient)

	q = mustCompile(t, cmp("qbittorrent.*.category", domain.OpIsNull, nil))
	sqlIs(t, q, selectPrefix+"(t.category IS NULL)")
	if len(q.Params) != 0 {
		t.Errorf("params: %v", q.Params)
	}

	q = mustCompile(t, cmp("qbittorrent.*.size_gb", domain.OpGt, el(t, `5.0`)))
	sqlIs(t, q, selectPrefix+"(size_gb(t.size_bytes) > $p0)")
	param(t, q, "$p0", 5.0)
}

func TestCompile_RelatedSources(t *testing.T) {
	q := compileWith(t, cmp("storage.downloads.used_percent", domain.OpGt, el(t, `85`)), configured, nil)
	sqlIs(t, q, selectPrefix+"(EXISTS (SELECT 1 FROM storage storage0 WHERE storage0.instance = $p0 AND (storage0.used_percent > $p1)))")
	param(t, q, "$p0", "downloads")
	param(t, q, "$p1", 85.0)

	q = compileWith(t, cmp("jellyfin.jf1.title", domain.OpContains, el(t, `"Foo"`)), configured, nil)
	sqlIs(t, q, selectPrefix+"(EXISTS (SELECT 1 FROM jellyfin jellyfin0 WHERE jellyfin0.path_key = t.path_key AND jellyfin0.instance = $p0 AND (jellyfin0.title LIKE $p1)))")
	param(t, q, "$p0", "jf1")
	param(t, q, "$p1", "%Foo%")

	q = compileWith(t, cmp("tautulli.*.days_since_watched", domain.OpLte, el(t, `90.0`)), configured, nil)
	sqlIs(t, q, selectPrefix+"(EXISTS (SELECT 1 FROM tautulli tautulli0 WHERE tautulli0.path_key = t.path_key AND tautulli0.kind = $p0 AND (days_since(tautulli0.watched_at) <= $p1)))")
	param(t, q, "$p0", "history")
	param(t, q, "$p1", 90.0)

	q = compileWith(t, cmp("tautulli.taut1.play_count", domain.OpEq, el(t, `0`)), configured, nil)
	sqlIs(t, q, selectPrefix+"((SELECT COUNT(*) FROM tautulli tautulli0 WHERE tautulli0.path_key = t.path_key AND tautulli0.instance = $p0 AND tautulli0.kind = $p1) = $p2)")
	param(t, q, "$p0", "taut1")
	param(t, q, "$p1", "history")
	param(t, q, "$p2", int64(0))

	q = compileWith(t, cmp("tautulli.*.days_since_last_watched", domain.OpGt, el(t, `180.0`)), configured, nil)
	if !strings.Contains(q.SQL, "days_since((SELECT MAX(tautulli0.watched_at) FROM tautulli tautulli0") {
		t.Error(q.SQL)
	}
}

func TestCompile_Exists(t *testing.T) {
	q := compileWith(t, &domain.ExistsNode{Source: p("tautulli.taut1"), Negate: true,
		Condition: cmp("tautulli.taut1.days_since_watched", domain.OpLte, el(t, `90.0`))}, configured, nil)
	sqlIs(t, q, selectPrefix+"(NOT EXISTS (SELECT 1 FROM tautulli tautulli0 WHERE tautulli0.path_key = t.path_key AND tautulli0.instance = $p0 "+
		"AND (tautulli0.kind = $p1 AND (days_since(tautulli0.watched_at) <= $p2))))")
	param(t, q, "$p0", "taut1")
	param(t, q, "$p2", 90.0)

	q = compileWith(t, &domain.ExistsNode{Source: p("tautulli.*"),
		Condition: cmp("tautulli.*.user_name", domain.OpEq, el(t, `"alice"`))}, configured, nil)
	if !strings.Contains(q.SQL, "EXISTS (SELECT 1 FROM tautulli tautulli0") || strings.Contains(q.SQL, "NOT EXISTS") {
		t.Error(q.SQL)
	}

	msg := compileFails(t, &domain.ExistsNode{Source: p("tautulli.taut1"),
		Condition: cmp("jellyfin.jf1.title", domain.OpEq, el(t, `"Foo"`))}, configured)
	if !strings.Contains(msg, "tautulli.taut1") {
		t.Error(msg)
	}
	msg = compileFails(t, &domain.ExistsNode{Source: p("tautulli.taut1"),
		Condition: cmp("tautulli.taut1.play_count", domain.OpGt, el(t, `0`))}, configured)
	if !strings.Contains(msg, "aggregate") {
		t.Error(msg)
	}
	compileFails(t, &domain.ExistsNode{Source: p("qbittorrent.*"),
		Condition: cmp("qbittorrent.*.category", domain.OpEq, el(t, `"linux"`))}, configured)
}

func TestCompile_TargetInstanceIds_AddsInstanceFilter(t *testing.T) {
	q := compileWith(t, cmp("qbittorrent.*.category", domain.OpEq, el(t, `"linux"`)), Lenient, []int{1, 2})
	sqlIs(t, q, selectPrefix+"(t.category = $p0) AND t.instance_id IN ($p1,$p2)")
	param(t, q, "$p1", 1)
	param(t, q, "$p2", 2)
}

func TestCompile_Errors(t *testing.T) {
	for _, f := range []string{"category", "qbittorrent.category", "qbittorrent.*.category.extra"} {
		if msg := compileFails(t, cmp(f, domain.OpEq, el(t, `"x"`)), Lenient); !strings.Contains(msg, FieldKeyShape) {
			t.Errorf("%s: %s", f, msg)
		}
	}
	msg := compileFails(t, cmp("plexx.*.title", domain.OpEq, el(t, `"x"`)), Lenient)
	if !strings.Contains(msg, "plexx") || !strings.Contains(msg, "jellyfin") {
		t.Error(msg)
	}
	if msg := compileFails(t, cmp("qbittorrent.*.not_a_real_field", domain.OpEq, el(t, `"x"`)), Lenient); !strings.Contains(msg, "not_a_real_field") {
		t.Error(msg)
	}
	msg = compileFails(t, cmp("tautulli.nope.user_name", domain.OpEq, el(t, `"x"`)), configured)
	if !strings.Contains(msg, "nope") || !strings.Contains(msg, "taut1") {
		t.Error(msg)
	}
	if msg := compileFails(t, cmp("tautulli.jf1.user_name", domain.OpEq, el(t, `"x"`)), configured); !strings.Contains(msg, "jellyfin instance") {
		t.Error(msg)
	}
}

func TestCompile_WithoutConfiguredInstances_SkipsOnlyTheInstanceCheck(t *testing.T) {
	mustCompile(t, cmp("tautulli.whatever.user_name", domain.OpEq, el(t, `"x"`)))
	compileFails(t, cmp("tautulli.whatever.nope", domain.OpEq, el(t, `"x"`)), Lenient)
}
