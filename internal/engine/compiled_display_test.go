package engine

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/snapshot"
)

// Ported from CompiledQueryDisplayTests, ConditionNodeJsonRoundTripTests, PreviewTorrentLookupTests.

func TestToDisplaySQL_ReplacesLongerParameterNamesFirst(t *testing.T) {
	var ps []Param
	for i := 0; i < 11; i++ {
		ps = append(ps, Param{"$p" + strconv.Itoa(i), "v" + strconv.Itoa(i)})
	}
	q := &CompiledQuery{SQL: "x = $p1 OR x = $p10", Params: ps}
	if got := q.ToDisplaySQL(); got != "x = 'v1' OR x = 'v10'" {
		t.Fatal(got)
	}
}

func TestToDisplaySQL_WritesLiteralsForEachValueType(t *testing.T) {
	q := &CompiledQuery{SQL: "$p0 $p1 $p2 $p3 $p4", Params: []Param{
		{"$p0", "O'Brien"}, {"$p1", int64(42)}, {"$p2", 1.5}, {"$p3", true}, {"$p4", nil}}}
	if got := q.ToDisplaySQL(); got != "'O''Brien' 42 1.5 1 NULL" {
		t.Fatal(got)
	}
}

func TestToDisplaySQL_RunsAsAdvancedSql_AndMatchesTheSameTorrents(t *testing.T) {
	var ts []domain.TorrentRecord
	for i, c := range []string{"linux", "O'Brien", "tv", "c3"} {
		r := torrent(1, "qbt", "h"+strconv.Itoa(i), "T"+strconv.Itoa(i))
		r.Category, r.SizeBytes, r.Progress = p(c), 1, 1
		ts = append(ts, r)
	}
	db := newSnapshot(t, snapshot.Input{Torrents: ts})

	// Twelve alternatives so the parameter list reaches $p10 and $p11.
	tree := &domain.GroupNode{Operator: domain.Or}
	for _, c := range []string{"linux", "O'Brien", "a", "b", "c", "d", "e", "f", "g", "h", "i", "c3"} {
		tree.Children = append(tree.Children, cmp("qbittorrent.*.category", domain.OpEq, el(t, strconv.Quote(c))))
	}
	compiled := mustCompile(t, tree)
	expected := hashes(runCompiled(t, db, compiled))

	v, err := ValidateAdvancedSQL(db, compiled.ToDisplaySQL(), Lenient)
	if err != nil {
		t.Fatal(err)
	}
	if !v.IsValid {
		t.Fatal(v.ErrorMessage)
	}
	m, err := ExecuteAdvancedSQL(context.Background(), db, v.CompiledSQL, DefaultSQLTimeout)
	if err != nil {
		t.Fatal(err)
	}
	if !eqStrings(expected, []string{"h0", "h1", "h3"}) || !eqStrings(expected, hashes(m)) {
		t.Fatalf("expected %v, actual %v", expected, hashes(m))
	}
}

func TestConditionNode_RoundTripsThroughJson_WithStringOperators(t *testing.T) {
	tree := &domain.GroupNode{Operator: domain.And, Children: []domain.ConditionNode{
		cmp("qbittorrent.*.category", domain.OpEq, el(t, `"linux"`))}}
	js, err := domain.SerializeConditionNode(tree)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(js, `"Operator":"And"`) || !strings.Contains(js, `"Operator":"Eq"`) {
		t.Fatal(js)
	}
	rt, err := domain.ParseConditionNode(js)
	if err != nil {
		t.Fatal(err)
	}
	g, ok := rt.(*domain.GroupNode)
	if !ok || g.Operator != domain.And || len(g.Children) != 1 {
		t.Fatalf("%#v", rt)
	}
	if c, ok := g.Children[0].(*domain.ComparisonNode); !ok || c.Operator != domain.OpEq {
		t.Fatalf("%#v", g.Children[0])
	}
}

func TestConditionNode_FullTreeRoundTripsThroughJson_AndStillCompiles(t *testing.T) {
	tree := &domain.GroupNode{Operator: domain.And, Children: []domain.ConditionNode{
		cmp("qbittorrent.*.category", domain.OpEq, el(t, `"linux"`)),
		&domain.NotNode{Child: cmp("qbittorrent.*.state", domain.OpEq, el(t, `"error"`))},
		&domain.ExistsNode{Source: p("tautulli.*"), Negate: true,
			Condition: cmp("tautulli.*.days_since_watched", domain.OpLte, el(t, `90`))},
	}}
	js, err := domain.SerializeConditionNode(tree)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := domain.ParseConditionNode(js)
	if err != nil || rt == nil {
		t.Fatal(err)
	}
	if a, b := mustCompile(t, tree).SQL, mustCompile(t, rt).SQL; a != b {
		t.Fatalf("%s\n!=\n%s", a, b)
	}
}

func TestConditionNode_RuleEditorStyleJson_FromRawStrings_Deserializes(t *testing.T) {
	const js = `
            {"kind":"group","Operator":"And","Children":[
                {"kind":"comparison","Field":"qbittorrent.*.category","Operator":"Eq","Value":"linux"},
                {"kind":"exists","Source":"tautulli.*","Negate":true,"Condition":{"kind":"comparison","Field":"tautulli.*.days_since_watched","Operator":"Lte","Value":90}}
            ]}`
	tree, err := domain.ParseConditionNode(js)
	if err != nil || tree == nil {
		t.Fatal(err)
	}
	q := mustCompile(t, tree)
	if !strings.Contains(q.SQL, "NOT EXISTS") {
		t.Fatal(q.SQL)
	}
	if q.Params[0].Name != "$p0" || q.Params[0].Value != "linux" {
		t.Fatalf("%#v", q.Params[0])
	}
}

func TestDescribeMatches_ReadsNameSizeTagsAndInstance_InMatchOrder(t *testing.T) {
	a := torrent(1, "qbt1", "aaa", "Ubuntu")
	a.SizeBytes, a.Progress, a.Tags = 5000, 1, []string{"iso", "linux"}
	b := torrent(2, "qbt2", "bbb", "Debian")
	b.SizeBytes, b.Progress = 7000, 1
	db := newSnapshot(t, snapshot.Input{Torrents: []domain.TorrentRecord{a, b}})

	got, err := DescribeMatches(db, []MatchedTorrent{{2, "bbb"}, {1, "aaa"}}, 50)
	if err != nil {
		t.Fatal(err)
	}
	want := []PreviewTorrent{{"qbt2", "bbb", "Debian", 7000, []string{}}, {"qbt1", "aaa", "Ubuntu", 5000, []string{"iso", "linux"}}}
	if len(got) != len(want) {
		t.Fatalf("%#v", got)
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.InstanceName != w.InstanceName || g.Hash != w.Hash || g.Name != w.Name || g.SizeBytes != w.SizeBytes || !eqStrings(g.Tags, w.Tags) {
			t.Errorf("%d: %#v != %#v", i, g, w)
		}
	}
}

func TestDescribeMatches_StopsAtMax_AndSkipsPairsMissingFromTheSnapshot(t *testing.T) {
	var ts []domain.TorrentRecord
	matches := []MatchedTorrent{{1, "gone"}}
	for i := 0; i < 5; i++ {
		r := torrent(1, "qbt1", "h"+strconv.Itoa(i), "T"+strconv.Itoa(i))
		r.SizeBytes, r.Progress = int64(i), 1
		ts = append(ts, r)
		matches = append(matches, MatchedTorrent{1, "h" + strconv.Itoa(i)})
	}
	db := newSnapshot(t, snapshot.Input{Torrents: ts})
	got, err := DescribeMatches(db, matches, 3)
	if err != nil {
		t.Fatal(err)
	}
	var hs []string
	for _, d := range got {
		hs = append(hs, d.Hash)
	}
	if !eqStrings(hs, []string{"h0", "h1", "h2"}) {
		t.Fatal(hs)
	}
}
