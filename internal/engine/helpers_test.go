package engine

import (
	"context"
	"sort"
	"testing"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
	"github.com/jgarza9788/torrentruler/internal/snapshot"
)

var p = domain.Ptr[string]

// torrent is a TorrentRecord with the C# required members set.
func torrent(instanceID int, instance, hash, name string) domain.TorrentRecord {
	return domain.TorrentRecord{InstanceID: instanceID, InstanceName: instance, Hash: p(hash), Name: p(name), Tags: []string{}}
}

func newSnapshot(t *testing.T, in snapshot.Input) *snapshot.Database {
	t.Helper()
	db, err := snapshot.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Rebuild(in); err != nil {
		t.Fatal(err)
	}
	return db
}

// el is JsonSerializer.SerializeToElement(json-literal).
func el(t *testing.T, json string) *jsonx.Element {
	t.Helper()
	e, err := jsonx.ParseElement([]byte(json))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func cmp(field string, op domain.ComparisonOperator, value *jsonx.Element) *domain.ComparisonNode {
	return &domain.ComparisonNode{Field: p(field), Operator: op, Value: value}
}

func mustCompile(t *testing.T, n domain.ConditionNode) *CompiledQuery {
	t.Helper()
	q, err := Compile(n, Lenient, nil)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func hashes(m []MatchedTorrent) []string {
	out := []string{}
	for _, x := range m {
		out = append(out, x.TorrentHash)
	}
	sort.Strings(out)
	return out
}

func runCompiled(t *testing.T, db *snapshot.Database, q *CompiledQuery) []MatchedTorrent {
	t.Helper()
	m, err := ExecuteCompiled(context.Background(), db, q)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func eqStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
