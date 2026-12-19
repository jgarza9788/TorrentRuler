package engine

import (
	"testing"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/snapshot"
)

// Ported from ConditionEvaluationIntegrationTests: compiled trees executed against a real snapshot.

func tr(hash, name string, set func(*domain.TorrentRecord)) domain.TorrentRecord {
	r := torrent(1, "qbt", hash, name)
	r.SizeBytes, r.Progress = 1, 1
	if set != nil {
		set(&r)
	}
	return r
}

func withCategory(c string) func(*domain.TorrentRecord) {
	return func(r *domain.TorrentRecord) { r.Category = p(c) }
}

func withContent(path string) func(*domain.TorrentRecord) {
	return func(r *domain.TorrentRecord) { r.ContentPath = p(path) }
}

var downloadsToMedia = []domain.PathMappingRule{{SourcePrefix: "/downloads", CanonicalPrefix: "/media", Enabled: true}}

func daysAgo(d int) *time.Time {
	t := time.Now().UTC().AddDate(0, 0, -d)
	return &t
}

func set(xs []string) map[string]bool {
	m := map[string]bool{}
	for _, x := range xs {
		m[x] = true
	}
	return m
}

func sameSet(t *testing.T, got []string, want ...string) {
	t.Helper()
	g, w := set(got), set(want)
	if len(g) != len(w) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k := range w {
		if !g[k] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func eval(t *testing.T, db *snapshot.Database, n domain.ConditionNode) []string {
	t.Helper()
	return hashes(runCompiled(t, db, mustCompile(t, n)))
}

func TestEval_CategoryFilter_MatchesOnlyTorrentsInThatCategory(t *testing.T) {
	db := newSnapshot(t, snapshot.Input{Torrents: []domain.TorrentRecord{
		tr("h-linux", "Ubuntu", withCategory("linux")), tr("h-tv", "Show S01E01", withCategory("tv"))}})
	sameSet(t, eval(t, db, cmp("qbittorrent.*.category", domain.OpEq, el(t, `"linux"`))), "h-linux")
}

func TestEval_SizeGb_UdfComparison_MatchesLargeTorrentsOnly(t *testing.T) {
	db := newSnapshot(t, snapshot.Input{Torrents: []domain.TorrentRecord{
		tr("big", "Big", func(r *domain.TorrentRecord) { r.SizeBytes = 10_000_000_000 }),
		tr("small", "Small", func(r *domain.TorrentRecord) { r.SizeBytes = 100_000_000 })}})
	sameSet(t, eval(t, db, cmp("qbittorrent.*.size_gb", domain.OpGt, el(t, `5.0`))), "big")
}

func TestEval_StorageCondition_AppliesUniformlyAcrossAllTorrents(t *testing.T) {
	db := newSnapshot(t, snapshot.Input{
		Torrents: []domain.TorrentRecord{tr("a", "A", nil), tr("b", "B", nil)},
		StoragePaths: []domain.StorageUsageRecord{{StoragePathID: 1, Name: "downloads", Path: "/downloads", Available: true,
			UsedPercent: 92.0, TotalBytes: 100, UsedBytes: 92, FreeBytes: 8}}})
	if got := eval(t, db, cmp("storage.downloads.used_percent", domain.OpGt, el(t, `85`))); len(got) != 2 {
		t.Fatal(got)
	}
}

func watchFixture(t *testing.T) *snapshot.Database {
	return newSnapshot(t, snapshot.Input{
		PathMappingRules: downloadsToMedia,
		Torrents: []domain.TorrentRecord{
			tr("recently-watched", "Recent", withContent("/downloads/recent.mkv")),
			tr("watched-long-ago", "OldWatch", withContent("/downloads/old.mkv")),
			tr("never-watched", "Never", withContent("/downloads/never.mkv"))},
		WatchHistory: []domain.WatchHistoryRecord{
			{InstanceID: 2, InstanceName: "tautulli", SourceType: domain.Tautulli, FilePath: p("/media/recent.mkv"), WatchedAt: daysAgo(5)},
			{InstanceID: 2, InstanceName: "tautulli", SourceType: domain.Tautulli, FilePath: p("/media/old.mkv"), WatchedAt: daysAgo(200)}},
	})
}

func TestEval_NotExistsWatchHistory_MatchesTorrentsNeverWatchedOrWatchedLongAgo(t *testing.T) {
	db := watchFixture(t)
	got := eval(t, db, &domain.ExistsNode{Source: p("tautulli.*"), Negate: true,
		Condition: cmp("tautulli.*.days_since_watched", domain.OpLte, el(t, `90.0`))})
	sameSet(t, got, "watched-long-ago", "never-watched")
}

func TestEval_TargetInstanceIds_ScopesMatchesToThoseInstancesOnly(t *testing.T) {
	a := tr("same-hash", "A", withCategory("linux"))
	a.InstanceName = "qbt-1"
	b := tr("same-hash", "A", withCategory("linux"))
	b.InstanceID, b.InstanceName = 2, "qbt-2"
	db := newSnapshot(t, snapshot.Input{Torrents: []domain.TorrentRecord{a, b}})
	m := runCompiled(t, db, compileWith(t, cmp("qbittorrent.*.category", domain.OpEq, el(t, `"linux"`)), Lenient, []int{1}))
	if len(m) != 1 || m[0].InstanceID != 1 {
		t.Fatal(m)
	}
}

func TestEval_AndOrNestedGroups_EvaluateWithCorrectPrecedence(t *testing.T) {
	st := func(c, s string) func(*domain.TorrentRecord) {
		return func(r *domain.TorrentRecord) { r.Category, r.State = p(c), p(s) }
	}
	db := newSnapshot(t, snapshot.Input{Torrents: []domain.TorrentRecord{
		tr("match-1", "A", st("linux", "uploading")),
		tr("match-2", "B", st("tv", "uploading")),
		tr("no-match-state", "C", st("linux", "downloading")),
		tr("no-match-category", "D", st("movies", "uploading"))}})
	got := eval(t, db, &domain.GroupNode{Operator: domain.And, Children: []domain.ConditionNode{
		cmp("qbittorrent.*.state", domain.OpEq, el(t, `"uploading"`)),
		&domain.GroupNode{Operator: domain.Or, Children: []domain.ConditionNode{
			cmp("qbittorrent.*.category", domain.OpEq, el(t, `"linux"`)),
			cmp("qbittorrent.*.category", domain.OpEq, el(t, `"tv"`))}}}})
	sameSet(t, got, "match-1", "match-2")
}

func TestEval_TopLevelRelatedSourceField_CorrelatesWithoutAnExplicitCheck(t *testing.T) {
	db := watchFixture(t)
	got := eval(t, db, &domain.NotNode{Child: cmp("tautulli.*.days_since_watched", domain.OpLte, el(t, `90.0`))})
	sameSet(t, got, "watched-long-ago", "never-watched")
}

func TestEval_NamedInstanceAndOtherType_MatchNothing(t *testing.T) {
	db := watchFixture(t)
	if got := eval(t, db, cmp("tautulli.other.days_since_watched", domain.OpLte, el(t, `90.0`))); len(got) != 0 {
		t.Error("named instance:", got)
	}
	// The fixture's history came from Tautulli, so asking Jellystat finds nothing.
	if got := eval(t, db, cmp("jellystat.*.days_since_watched", domain.OpLte, el(t, `90.0`))); len(got) != 0 {
		t.Error("other type:", got)
	}
}

func TestEval_PlayCountAggregate_IsZeroForANeverWatchedTorrent(t *testing.T) {
	db := watchFixture(t)
	sameSet(t, eval(t, db, cmp("tautulli.*.play_count", domain.OpEq, el(t, `0`))), "never-watched")
}

func TestEval_MediaAndHistoryRowsOfOneSource_DoNotLeakIntoEachOthersFields(t *testing.T) {
	now := time.Now().UTC()
	db := newSnapshot(t, snapshot.Input{
		PathMappingRules: downloadsToMedia,
		Torrents: []domain.TorrentRecord{
			tr("in-library", "A", withContent("/downloads/a.mkv")),
			tr("not-in-library", "B", withContent("/downloads/b.mkv"))},
		MediaItems: []domain.MediaItemRecord{
			{InstanceID: 5, InstanceName: "jf1", SourceType: domain.Jellyfin, ExternalKey: p("1"), Title: p("A"), MediaType: p("movie"), FilePaths: []string{"/media/a.mkv"}},
			{InstanceID: 6, InstanceName: "plex1", SourceType: domain.Plex, ExternalKey: p("p1"), Title: p("B"), MediaType: p("movie"), FilePaths: []string{"/media/b.mkv"}}},
		WatchHistory: []domain.WatchHistoryRecord{
			{InstanceID: 5, InstanceName: "jf1", SourceType: domain.Jellyfin, ExternalKey: p("2"), FilePath: p("/media/b.mkv"), UserName: p("alice"), WatchedAt: &now}},
	})
	sameSet(t, eval(t, db, cmp("jellyfin.*.media_count", domain.OpGt, el(t, `0`))), "in-library")
	sameSet(t, eval(t, db, cmp("jellyfin.*.play_count", domain.OpGt, el(t, `0`))), "not-in-library")
	compileFails(t, cmp("plex.*.play_count", domain.OpGt, el(t, `0`)), Lenient)
}
