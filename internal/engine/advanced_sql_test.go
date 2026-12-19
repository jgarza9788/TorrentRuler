package engine

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/snapshot"
)

// Ported from AdvancedSqlExecutorTests.

var advConfigured = ResolutionFor([]InstanceRef{{1, "qbt1", domain.Qbittorrent}, {2, "taut1", domain.Tautulli}}, []string{"downloads"})

// q is a WHERE expression as the full query a rule stores (what the migration produces).
func q(where string) string { return *domain.FromLegacyWhere(&where) }

func emptySnapshot(t *testing.T) *snapshot.Database { return newSnapshot(t, snapshot.Input{}) }

func seedTwo(t *testing.T) *snapshot.Database {
	return newSnapshot(t, snapshot.Input{Torrents: []domain.TorrentRecord{tr("aaa", "A", nil), tr("bbb", "B", nil)}})
}

func validate(t *testing.T, db *snapshot.Database, sql string, res *FieldResolutionContext) *AdvancedSQLValidation {
	t.Helper()
	v, err := ValidateAdvancedSQL(db, sql, res)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func valid(t *testing.T, db *snapshot.Database, sql string, res *FieldResolutionContext) *AdvancedSQLValidation {
	t.Helper()
	v := validate(t, db, sql, res)
	if !v.IsValid {
		t.Fatalf("%q invalid: %s", sql, v.ErrorMessage)
	}
	return v
}

func invalid(t *testing.T, db *snapshot.Database, sql string, res *FieldResolutionContext, fragments ...string) {
	t.Helper()
	v := validate(t, db, sql, res)
	if v.IsValid {
		t.Fatalf("%q should be invalid", sql)
	}
	for _, f := range fragments {
		if !strings.Contains(v.ErrorMessage, f) {
			t.Errorf("%q: %q lacks %q", sql, v.ErrorMessage, f)
		}
	}
}

func contains(t *testing.T, s string, fragments ...string) {
	t.Helper()
	for _, f := range fragments {
		if !strings.Contains(s, f) {
			t.Errorf("%q lacks %q", s, f)
		}
	}
}

func run(t *testing.T, db *snapshot.Database, sql string, res *FieldResolutionContext) []MatchedTorrent {
	t.Helper()
	v := valid(t, db, sql, res)
	m, err := ExecuteAdvancedSQL(context.Background(), db, v.CompiledSQL, DefaultSQLTimeout)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func preview(t *testing.T, db *snapshot.Database, sql string) *AdvancedSQLPreview {
	t.Helper()
	pv, err := PreviewAdvancedSQL(context.Background(), db, sql, Lenient)
	if err != nil {
		t.Fatal(err)
	}
	return pv
}

func TestAdvanced_RunsVariousShapes(t *testing.T) {
	db := seedTwo(t)
	for _, sql := range []string{
		"SELECT t.instance_id, t.hash AS torrent_hash, t.name FROM qbittorrent t UNION ALL SELECT t.instance_id, t.hash, t.name FROM qbittorrent t",
		"SELECT t.instance_id, t.hash AS torrent_hash FROM qbittorrent t -- all of them",
		"SELECT t.instance_id, t.hash AS torrent_hash FROM qbittorrent t; -- done",
		"WITH big AS (SELECT * FROM qbittorrent) SELECT instance_id, hash AS TORRENT_HASH FROM big",
		"SELECT t.instance_id, t.hash AS torrent_hash FROM qbittorrent t WHERE qbittorrent.*.size_gb >= 0",
	} {
		if m := run(t, db, sql, Lenient); len(m) != 2 {
			t.Errorf("%q: %d matches", sql, len(m))
		}
	}
}

func TestAdvanced_MissingColumns_ListsWhatItGot(t *testing.T) {
	v := validate(t, emptySnapshot(t), "SELECT t.hash, t.name FROM qbittorrent t", Lenient)
	if v.IsValid || v.ErrorMessage != "Query must return columns instance_id and torrent_hash; got: hash, name" {
		t.Fatal(v.ErrorMessage)
	}
}

func TestAdvanced_FieldKeyWithoutAliasT_ExplainsAlias(t *testing.T) {
	invalid(t, emptySnapshot(t), "SELECT instance_id, hash AS torrent_hash FROM qbittorrent WHERE qbittorrent.*.size_gb > 0", Lenient, "FROM qbittorrent t")
}

func TestAdvanced_NewRuleTemplate_IsValid(t *testing.T) {
	valid(t, emptySnapshot(t), domain.AdvancedSQLNewRule, Lenient)
}

func TestAdvanced_SkipsRowsWithNullHashOrNonIntegerInstance(t *testing.T) {
	m := run(t, seedTwo(t), "SELECT t.instance_id, t.hash AS torrent_hash FROM qbittorrent t UNION ALL SELECT 1, NULL UNION ALL SELECT 'x', 'ccc'", Lenient)
	if h := hashes(m); !eqStrings(h, []string{"aaa", "bbb"}) {
		t.Fatal(h)
	}
}

func TestAdvanced_Preview_ReportsColumnsSampleCountsAndUnknownPairs(t *testing.T) {
	pv := preview(t, seedTwo(t), "SELECT t.instance_id, t.hash AS torrent_hash, t.name FROM qbittorrent t UNION ALL SELECT 9, 'zzz', 'ghost'")
	if !pv.IsValid {
		t.Fatal(domain.Str(pv.Error))
	}
	if !eqStrings(pv.Columns, []string{"instance_id", "torrent_hash", "name"}) || len(pv.SampleRows) != 3 || pv.PairCount != 3 || pv.UnknownPairCount != 1 {
		t.Fatalf("%+v", pv)
	}
}

func TestAdvanced_Preview_CapsSampleAtTwentyRows(t *testing.T) {
	var ts []domain.TorrentRecord
	for i := 0; i < 25; i++ {
		ts = append(ts, tr("h"+strconv.Itoa(i), "T"+strconv.Itoa(i), nil))
	}
	pv := preview(t, newSnapshot(t, snapshot.Input{Torrents: ts}), domain.AdvancedSQLNewRule)
	if len(pv.SampleRows) != PreviewSampleSize || pv.PairCount != 25 || pv.UnknownPairCount != 0 {
		t.Fatalf("%d %d %d", len(pv.SampleRows), pv.PairCount, pv.UnknownPairCount)
	}
}

func TestAdvanced_Preview_InvalidSql_ReportsError(t *testing.T) {
	pv := preview(t, emptySnapshot(t), "SELECT nope FROM nowhere")
	if pv.IsValid || pv.Error == nil {
		t.Fatalf("%+v", pv)
	}
}

func TestAdvanced_Rejections(t *testing.T) {
	db := emptySnapshot(t)
	invalid(t, db, q("   "), Lenient, "empty")
	invalid(t, db, q("1=1; DROP TABLE qbittorrent"), Lenient, "single statement")
	invalid(t, db, q("1=1 OR (SELECT 1 WHERE 1 IN (DROP))"), Lenient, "DROP")
	invalid(t, db, q("this_column_does_not_exist = 1"), Lenient, "Invalid SQL")
	invalid(t, db, q("storage.downloads.bogus > 1"), Lenient, "Unknown field 'bogus'")
	invalid(t, db, "SELECT hash FROM qbittorrent", Lenient, "instance_id", "torrent_hash")
	invalid(t, db, q("tautulli.*.watched_at > '2026-01-01'"), advConfigured, "per-row field", "play_count")
	invalid(t, db, q("tautulli.nope.play_count = 0"), advConfigured, "taut1")
	// schema.table.column is not a field key: SQLite, not the expander, rejects it.
	invalid(t, db, q("main.qbittorrent.ratio > 1"), advConfigured, "no such column: main.qbittorrent.ratio")
}

func TestAdvanced_Expansions(t *testing.T) {
	db := emptySnapshot(t)
	contains(t, valid(t, db, q("qbittorrent.*.category = 'linux'"), Lenient).CompiledSQL, "FROM qbittorrent t\nWHERE (t.category) = 'linux'")
	// UDFs and regexp are per-connection functions: they must exist on the read-only connection too.
	valid(t, db, q("size_gb(qbittorrent.*.size_bytes) > 5"), Lenient)
	valid(t, db, q(`t.name REGEXP '(?i)s\d{2}e\d{2}'`), Lenient)
	contains(t, valid(t, db, q("storage.downloads.used_percent > 85"), Lenient).CompiledSQL,
		"(SELECT storage.used_percent FROM storage WHERE instance = 'downloads') > 85")
	contains(t, valid(t, db, q("storage.downloads.free_gb < 100"), Lenient).CompiledSQL,
		"(SELECT size_gb(storage.free_bytes) FROM storage WHERE instance = 'downloads') < 100")
	contains(t, valid(t, db, q("qbittorrent.*.active_days >= 14"), Lenient).CompiledSQL, "(t.active_time_seconds / 86400.0) >= 14")
	contains(t, valid(t, db, q("storage.downloads.used_percent < 90 and qbittorrent.*.active_days >= 14"), Lenient).CompiledSQL,
		"(SELECT storage.used_percent FROM storage WHERE instance = 'downloads') < 90", "(t.active_time_seconds / 86400.0) >= 14")
	valid(t, db, "SELECT instance_id, hash AS torrent_hash FROM qbittorrent WHERE category = 'linux'", Lenient)
	contains(t, valid(t, db, q("tautulli.*.play_count = 0"), advConfigured).CompiledSQL,
		"(SELECT COUNT(*) FROM tautulli x0 WHERE x0.path_key = t.path_key AND x0.kind = 'history') = 0")
	contains(t, valid(t, db, q("qbittorrent.qbt1.ratio > 1"), advConfigured).CompiledSQL, "(CASE WHEN t.instance = 'qbt1' THEN t.ratio END) > 1")
	contains(t, valid(t, db, q("t.category = 'linux'"), advConfigured).CompiledSQL, "WHERE t.category = 'linux'")
	c := valid(t, db, q("/* qbittorrent.*.ratio */ qbittorrent.*.name = 'qbittorrent.*.ratio'"), advConfigured).CompiledSQL
	contains(t, c, "/* qbittorrent.*.ratio */ (t.name) = 'qbittorrent.*.ratio'")
	if strings.Contains(c, "(t.ratio)") {
		t.Error(c)
	}
}

func TestAdvanced_ExecuteMatches(t *testing.T) {
	db := newSnapshot(t, snapshot.Input{Torrents: []domain.TorrentRecord{
		tr("h1", "Show.S01E02.1080p.mkv", withCategory("tv")), tr("h2", "Movie.2026.1080p.mkv", withCategory("movies"))}})
	sameSet(t, hashes(run(t, db, q(`t.name REGEXP 's\d{2}e\d{2}'`), Lenient)), "h1")

	db = newSnapshot(t, snapshot.Input{Torrents: []domain.TorrentRecord{
		tr("old", "A", func(r *domain.TorrentRecord) { r.ActiveTimeSeconds = 30 * 86400 }),
		tr("new", "B", func(r *domain.TorrentRecord) { r.ActiveTimeSeconds = 3 * 86400 })}})
	sameSet(t, hashes(run(t, db, q("qbittorrent.*.active_days >= 14"), Lenient)), "old")

	db = newSnapshot(t, snapshot.Input{
		Torrents: []domain.TorrentRecord{tr("h1", "A", nil), tr("h2", "B", nil)},
		StoragePaths: []domain.StorageUsageRecord{{StoragePathID: 1, Name: "downloads", Path: "/downloads", Available: true,
			UsedPercent: 92.0, TotalBytes: 100, UsedBytes: 92, FreeBytes: 8}}})
	if m := run(t, db, q("storage.downloads.used_percent > 85"), Lenient); len(m) != 2 {
		t.Error(m)
	}

	db = newSnapshot(t, snapshot.Input{Torrents: []domain.TorrentRecord{
		tr("h1", "A", withCategory("linux")), tr("h2", "B", withCategory("tv"))}})
	sameSet(t, hashes(run(t, db, q("qbittorrent.*.category = 'linux'"), Lenient)), "h1")

	now := time.Now().UTC()
	w := torrent(1, "qbt1", "watched", "A")
	w.ContentPath, w.SizeBytes, w.Progress = p("/media/a.mkv"), 1, 1
	n := torrent(1, "qbt1", "never", "B")
	n.ContentPath, n.SizeBytes, n.Progress = p("/media/b.mkv"), 1, 1
	db = newSnapshot(t, snapshot.Input{Torrents: []domain.TorrentRecord{w, n},
		WatchHistory: []domain.WatchHistoryRecord{{InstanceID: 2, InstanceName: "taut1", SourceType: domain.Tautulli,
			FilePath: p("/media/a.mkv"), UserName: p("alice"), WatchedAt: &now}}})
	sameSet(t, hashes(run(t, db, q("tautulli.*.play_count = 0"), advConfigured)), "never")
}

func TestOpenReadOnly_RejectsWritesButAllowsReads(t *testing.T) {
	db := newSnapshot(t, snapshot.Input{Torrents: []domain.TorrentRecord{tr("h1", "A", nil)}})
	conn, err := db.OpenReadOnly(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	err = snapshot.Exec(conn, "DELETE FROM qbittorrent")
	if snapshot.AsSqliteError(err) == nil {
		t.Fatalf("write on the read-only connection: %v", err)
	}
	var n int64
	if err := conn.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM qbittorrent").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
