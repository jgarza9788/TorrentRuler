package snapshot

import (
	"database/sql"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
)

// Ported from PathKeyNormalizerTests and SnapshotDatabaseTests.

var p = domain.Ptr[string]

func rule(src, canon string) domain.PathMappingRule {
	return domain.PathMappingRule{SourcePrefix: src, CanonicalPrefix: canon, Enabled: true}
}

func norm(raw *string, rules ...domain.PathMappingRule) string {
	if r := NormalizePathKey(raw, rules); r != nil {
		return *r
	}
	return "<nil>"
}

func TestNormalizePathKey(t *testing.T) {
	for _, raw := range []*string{nil, p(""), p("   ")} {
		if r := NormalizePathKey(raw, nil); r != nil {
			t.Errorf("%v: %q", raw, *r)
		}
	}
	for _, c := range []struct {
		raw   string
		rules []domain.PathMappingRule
		want  string
	}{
		{`C:\Downloads\Foo\Bar.mkv`, nil, "c:/downloads/foo/bar.mkv"},
		{"/downloads/foo/", nil, "/downloads/foo"},
		{"/downloads/Foo.2020/Foo.mkv", []domain.PathMappingRule{rule("/downloads", "/media/downloads")}, "/media/downloads/foo.2020/foo.mkv"},
		{"/downloads/foo.mkv", []domain.PathMappingRule{{SourcePrefix: "/downloads", CanonicalPrefix: "/media", Enabled: false}}, "/downloads/foo.mkv"},
		{"/downloads/foo.mkv", []domain.PathMappingRule{rule("/downloads", "/first"), rule("/downloads", "/second")}, "/first/foo.mkv"},
	} {
		if got := norm(p(c.raw), c.rules...); got != c.want {
			t.Errorf("%s: got %s, want %s", c.raw, got, c.want)
		}
	}
	// qBittorrent's and Plex's paths collapse to the same key.
	r := rule("/downloads", "/media")
	if a, b := norm(p("/downloads/Foo.2020/Foo.mkv"), r), norm(p("/media/Foo.2020/Foo.mkv"), r); a != b {
		t.Errorf("%s != %s", a, b)
	}
}

func newDB(t *testing.T) *Database {
	t.Helper()
	db, err := New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

func mustRebuild(t *testing.T, db *Database, in Input) {
	t.Helper()
	if err := db.Rebuild(in); err != nil {
		t.Fatal(err)
	}
}

// rows runs a query on the read-write connection (SnapshotDatabase.Connection).
func rows(t *testing.T, db *Database, query string, args ...any) [][]any {
	t.Helper()
	var out [][]any
	err := db.WithConn(func(c *sql.Conn) error {
		r, err := Query(c, query, args...)
		if err != nil {
			return err
		}
		defer r.Close()
		for {
			ok, err := r.Next()
			if err != nil || !ok {
				return err
			}
			v, err := r.Values()
			if err != nil {
				return err
			}
			out = append(out, v)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func scalar(t *testing.T, db *Database, query string, args ...any) any {
	t.Helper()
	r := rows(t, db, query, args...)
	if len(r) != 1 || len(r[0]) != 1 {
		t.Fatalf("%s: %v", query, r)
	}
	return r[0][0]
}

func rowIs(t *testing.T, got []any, want ...any) {
	t.Helper()
	if fmt.Sprintf("%#v", got) != fmt.Sprintf("%#v", want) {
		t.Errorf("row\n got %#v\nwant %#v", got, want)
	}
}

func torrent(instance, hash, name string) domain.TorrentRecord {
	return domain.TorrentRecord{InstanceID: 1, InstanceName: instance, Hash: p(hash), Name: p(name), Tags: []string{}, SizeBytes: 1, Progress: 1}
}

func ts(s string) *time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return &t
}

func TestRebuild_InsertsTorrents_WithComputedPathKey(t *testing.T) {
	db := newDB(t)
	r := torrent("Main", "h1", "Ubuntu ISO")
	r.Category, r.Tags, r.ContentPath = p("linux"), []string{"iso", "verified"}, p("/downloads/ubuntu/ubuntu.iso")
	r.SizeBytes, r.Progress, r.State, r.DownloadedBytes, r.UploadedBytes, r.Ratio = 5_000_000_000, 1.0, p("uploading"), 5_000_000_000, 1_000_000_000, 0.2
	r.AddedOn = ts("2026-01-01T00:00:00Z")
	mustRebuild(t, db, Input{Torrents: []domain.TorrentRecord{r}})
	got := rows(t, db, "SELECT hash, name, category, tags, path_key, size_bytes FROM qbittorrent")
	if len(got) != 1 {
		t.Fatal(got)
	}
	rowIs(t, got[0], "h1", "Ubuntu ISO", "linux", "iso,verified", "/downloads/ubuntu/ubuntu.iso", int64(5_000_000_000))
}

func TestRebuild_InsertsExtendedTorrentFields_AndDerivedColumnsCompute(t *testing.T) {
	db := newDB(t)
	r := torrent("Main", "h1", "T")
	r.Tracker, r.TotalSizeBytes, r.SeedingTimeSeconds, r.ActiveTimeSeconds = p("udp://tracker.example.org:451/announce"), 8_000_000_000, 172_800, 259_200
	r.AutoTmmEnabled, r.RatioLimit = true, -2
	last := time.Now().UTC().AddDate(0, 0, -5)
	r.LastActivityOn = &last
	mustRebuild(t, db, Input{Torrents: []domain.TorrentRecord{r}})
	rowIs(t, rows(t, db, "SELECT tracker, total_size_bytes, auto_tmm FROM qbittorrent WHERE hash = 'h1'")[0],
		"udp://tracker.example.org:451/announce", int64(8_000_000_000), int64(1))
	d := rows(t, db, "SELECT seeding_time_seconds / 86400.0, days_since(last_activity) FROM qbittorrent WHERE hash = 'h1'")[0]
	if math.Abs(d[0].(float64)-2.0) > 1e-6 {
		t.Error(d[0])
	}
	if v := d[1].(float64); v < 4.9 || v > 5.1 {
		t.Error(v)
	}
}

func TestRebuild_JoinsTorrentsToMediaItems_ViaPathKey_AfterPathMapping(t *testing.T) {
	db := newDB(t)
	r := torrent("qbt", "h1", "Foo.2020")
	r.ContentPath, r.SizeBytes = p("/downloads/Foo.2020/Foo.mkv"), 1000
	mustRebuild(t, db, Input{
		PathMappingRules: []domain.PathMappingRule{rule("/downloads", "/media")},
		Torrents:         []domain.TorrentRecord{r},
		MediaItems: []domain.MediaItemRecord{{InstanceID: 2, InstanceName: "plex", SourceType: domain.Plex, ExternalKey: p("123"),
			Title: p("Foo"), MediaType: p("movie"), FilePaths: []string{"/media/Foo.2020/Foo.mkv"}}},
	})
	got := rows(t, db, "SELECT t.hash, m.title\nFROM qbittorrent t\nJOIN plex m ON t.path_key = m.path_key AND m.kind = 'media'")
	if len(got) != 1 {
		t.Fatal(got)
	}
	rowIs(t, got[0], "h1", "Foo")
}

func TestRebuild_ReplacesPreviousData_OnSecondCall(t *testing.T) {
	db := newDB(t)
	mustRebuild(t, db, Input{Torrents: []domain.TorrentRecord{torrent("a", "old", "Old")}})
	mustRebuild(t, db, Input{Torrents: []domain.TorrentRecord{torrent("a", "new", "New")}})
	got := rows(t, db, "SELECT hash FROM qbittorrent")
	if len(got) != 1 || got[0][0] != "new" {
		t.Fatal(got)
	}
}

func TestRebuild_StoragePaths_IncludesUnavailableRowsWithError(t *testing.T) {
	db := newDB(t)
	mustRebuild(t, db, Input{StoragePaths: []domain.StorageUsageRecord{{StoragePathID: 1, Name: "ghost", Path: "/nope", Available: false,
		Error: p("Path does not exist or is not mounted.")}}})
	rowIs(t, rows(t, db, "SELECT available, error FROM storage WHERE storage_path_id = 1")[0], int64(0), "Path does not exist or is not mounted.")
}

func TestWatchEvents_AggregateByPathKey_WithinTheirOwnSourceTypeTable(t *testing.T) {
	db := newDB(t)
	h := func(path, user, at string, pct float64) domain.WatchHistoryRecord {
		return domain.WatchHistoryRecord{InstanceID: 1, InstanceName: "t", SourceType: domain.Tautulli, FilePath: p(path), UserName: p(user),
			WatchedAt: ts(at), PercentComplete: &pct}
	}
	mustRebuild(t, db, Input{WatchHistory: []domain.WatchHistoryRecord{
		h("/media/foo.mkv", "alice", "2026-01-01T00:00:00Z", 100),
		h("/media/foo.mkv", "bob", "2026-01-05T00:00:00Z", 95),
		h("/media/bar.mkv", "alice", "2026-01-02T00:00:00Z", 100)}})
	rowIs(t, rows(t, db, "SELECT COUNT(*), COUNT(DISTINCT user_name)\nFROM tautulli\nWHERE kind = 'history' AND path_key = '/media/foo.mkv'")[0], int64(2), int64(2))
}

func TestUdfs(t *testing.T) {
	db := newDB(t)
	tenDaysAgo := time.Now().UTC().AddDate(0, 0, -10).Format("2006-01-02T15:04:05.0000000+00:00") // ToString("o")
	if v := scalar(t, db, "SELECT days_since($ts)", sql.Named("ts", tenDaysAgo)).(float64); v < 9.9 || v > 10.1 {
		t.Error("days_since", v)
	}
	if v := scalar(t, db, "SELECT days_since(NULL)"); v != nil {
		t.Error("days_since(NULL)", v)
	}
	if v := scalar(t, db, "SELECT size_gb(5000000000)").(float64); math.Abs(v-5.0) > 1e-6 {
		t.Error("size_gb", v)
	}
	for _, c := range []struct {
		a, b string
		want int64
	}{{"/media/foo", "/media/foo", 1}, {"/media/foo/bar.mkv", "/media/foo", 1}, {"/media/foo", "/media/bar", 0}} {
		if v := scalar(t, db, "SELECT path_matches($a, $b)", sql.Named("a", c.a), sql.Named("b", c.b)); v != c.want {
			t.Errorf("path_matches(%s, %s) = %v", c.a, c.b, v)
		}
	}
	for _, c := range []struct {
		a, b      string
		threshold float64
		want      int64
	}{
		{"/media/tv/show", "/media/tv/show", 0.99, 1},
		{"/media/tv/Show", "/media/tv/show", 1.0, 1},  // case-insensitive
		{"/media/tv/show", "/media/tv/shows", 0.9, 1}, // one edit in 15 chars
		{"/media/tv/show", "/data/movies/other", 0.8, 0},
	} {
		if v := scalar(t, db, "SELECT fuzzy_match($a, $b, $t)", sql.Named("a", c.a), sql.Named("b", c.b), sql.Named("t", c.threshold)); v != c.want {
			t.Errorf("fuzzy_match(%s, %s, %v) = %v", c.a, c.b, c.threshold, v)
		}
	}
	for _, c := range []struct {
		input, pattern string
		want           int64
	}{
		{"Show.S01E02.1080p.mkv", `s\d{2}e\d{2}`, 1}, // case-insensitive by default
		{"Show.S01E02.1080p.mkv", `(?-i)s\d{2}e\d{2}`, 0},
		{"Movie.2160p.mkv", "1080p|2160p", 1},
		{"Movie.720p.mkv", "1080p|2160p", 0},
		{"sample.mkv", "^sample", 1},
		{"the.sample.mkv", "^sample", 0},
	} {
		if v := scalar(t, db, "SELECT $input REGEXP $pattern", sql.Named("input", c.input), sql.Named("pattern", c.pattern)); v != c.want {
			t.Errorf("%s REGEXP %s = %v", c.input, c.pattern, v)
		}
	}
	if v := scalar(t, db, "SELECT regexp('1080p|2160p', 'Movie.1080p.mkv')"); v != int64(1) {
		t.Error("call form", v)
	}
	if v := scalar(t, db, "SELECT NULL REGEXP 'x'"); v != nil {
		t.Error("NULL REGEXP", v)
	}
}

func TestSchema(t *testing.T) {
	db := newDB(t)
	idx := map[string]bool{}
	for _, r := range rows(t, db, "SELECT name FROM sqlite_master WHERE type = 'index' AND name NOT LIKE 'sqlite_%'") {
		idx[r[0].(string)] = true
	}
	want := []string{"ix_qbittorrent_path_key", "ix_qbittorrent_instance", "ix_qbittorrent_category", "ix_qbittorrent_state",
		"ix_qbittorrent_files_hash", "ix_qbittorrent_files_path_key", "ix_storage_instance"}
	objects := map[string]string{}
	for _, r := range rows(t, db, "SELECT name, type FROM sqlite_master WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%'") {
		objects[r[0].(string)] = r[1].(string)
	}
	tables := []string{"qbittorrent", "qbittorrent_files", "storage"}
	for _, st := range domain.MediaHistoryTypes() {
		k := domain.TypeKey(st)
		want = append(want, "ix_"+k+"_path_key", "ix_"+k+"_instance")
		tables = append(tables, k)
	}
	for _, w := range want {
		if !idx[w] {
			t.Errorf("missing index %s", w)
		}
	}
	for _, tb := range tables {
		if objects[tb] != "table" {
			t.Errorf("%s is %q", tb, objects[tb])
		}
	}
	for _, gone := range []string{"media_items", "watch_history", "play_counts"} {
		if _, ok := objects[gone]; ok {
			t.Errorf("%s still exists", gone)
		}
	}
}

func TestRebuild_RoutesEachRecordToItsOwnSourceTypesTable(t *testing.T) {
	db := newDB(t)
	mustRebuild(t, db, Input{
		MediaItems: []domain.MediaItemRecord{{InstanceID: 1, InstanceName: "jf1", SourceType: domain.Jellyfin, ExternalKey: p("1"),
			Title: p("Library item"), FilePaths: []string{"/media/a.mkv"}}},
		WatchHistory: []domain.WatchHistoryRecord{{InstanceID: 2, InstanceName: "js1", SourceType: domain.Jellystat, MediaTitle: p("Watched item"),
			FilePath: p("/media/a.mkv"), UserName: p("alice"), WatchedAt: ts("2026-01-01T00:00:00Z")}},
	})
	sel := func(table string) [][]any { return rows(t, db, "SELECT kind, title, instance FROM "+table) }
	if r := sel("jellyfin"); len(r) != 1 {
		t.Fatal(r)
	} else {
		rowIs(t, r[0], "media", "Library item", "jf1")
	}
	if r := sel("jellystat"); len(r) != 1 {
		t.Fatal(r)
	} else {
		rowIs(t, r[0], "history", "Watched item", "js1")
	}
	// A type with no rows still has an empty table rather than not existing.
	if len(sel("tautulli")) != 0 || len(sel("jellyglance")) != 0 {
		t.Error("expected empty tables")
	}
}

func TestRebuild_HistoryWithoutPath_BorrowsTheLibraryItemsPathByExternalKey(t *testing.T) {
	db := newDB(t)
	mustRebuild(t, db, Input{
		MediaItems: []domain.MediaItemRecord{{InstanceID: 1, InstanceName: "jf1", SourceType: domain.Jellyfin, ExternalKey: p("abc"),
			Title: p("Foo"), FilePaths: []string{"/Media/Movies/Foo.mkv"}}},
		WatchHistory: []domain.WatchHistoryRecord{
			{InstanceID: 2, InstanceName: "js1", SourceType: domain.Jellystat, ExternalKey: p("abc"), MediaTitle: p("Foo"), UserName: p("alice")},
			{InstanceID: 2, InstanceName: "js1", SourceType: domain.Jellystat, ExternalKey: p("unknown"), MediaTitle: p("Bar"), UserName: p("alice")}},
	})
	got := rows(t, db, "SELECT external_key, file_path, path_key FROM jellystat ORDER BY external_key")
	if len(got) != 2 {
		t.Fatal(got)
	}
	rowIs(t, got[0], "abc", "/Media/Movies/Foo.mkv", "/media/movies/foo.mkv")
	rowIs(t, got[1], "unknown", nil, nil)
}

func TestRebuild_StoresGenresMediaTypeAndTimesPlayed_ForBothKinds(t *testing.T) {
	db := newDB(t)
	cr, crit, played := 7.4, 85.0, int64(12)
	mustRebuild(t, db, Input{
		MediaItems: []domain.MediaItemRecord{{InstanceID: 1, InstanceName: "jf1", SourceType: domain.Jellyfin, ExternalKey: p("m1"), Title: p("Foo"),
			MediaType: p("Movie"), Genres: p("Drama,Sci-Fi"), CommunityRating: &cr, CriticRating: &crit}},
		WatchHistory: []domain.WatchHistoryRecord{{InstanceID: 2, InstanceName: "js1", SourceType: domain.Jellystat, ExternalKey: p("m1"), UserName: p("alice"),
			MediaType: p("Movie"), Genres: p("Drama,Sci-Fi"), TimesPlayed: &played, CommunityRating: &cr, CriticRating: &crit}},
	})
	got := rows(t, db, "SELECT 'media', media_type, genres, times_played, community_rating, critic_rating FROM jellyfin\n"+
		"UNION ALL SELECT 'history', media_type, genres, times_played, community_rating, critic_rating FROM jellystat")
	if len(got) != 2 {
		t.Fatal(got)
	}
	rowIs(t, got[0], "media", "Movie", "Drama,Sci-Fi", nil, 7.4, 85.0) // a library item has no play count of its own
	rowIs(t, got[1], "history", "Movie", "Drama,Sci-Fi", int64(12), 7.4, 85.0)
}

func TestRebuild_StoresDescriptiveMetadata_ForBothKinds(t *testing.T) {
	db := newDB(t)
	premiere := ts("2008-01-20T00:00:00Z")
	year, season, episode, runtime := 2008, 1, 2, 58.5
	mustRebuild(t, db, Input{
		MediaItems: []domain.MediaItemRecord{{InstanceID: 1, InstanceName: "pl1", SourceType: domain.Plex, ExternalKey: p("m1"), Title: p("Pilot"),
			OfficialRating: p("TV-MA"), ProductionYear: &year, Overview: p("Crime."), SortName: p("pilot"), OriginalTitle: p("Pilot"),
			SeriesName: p("Breaking Bad"), SeasonNumber: &season, EpisodeNumber: &episode, RuntimeMinutes: &runtime, PremiereDate: premiere, Studios: p("AMC")}},
		WatchHistory: []domain.WatchHistoryRecord{{InstanceID: 2, InstanceName: "t1", SourceType: domain.Tautulli, ExternalKey: p("m1"), UserName: p("alice"),
			OfficialRating: p("TV-MA"), ProductionYear: &year, SeriesName: p("Breaking Bad"), SeasonNumber: &season, EpisodeNumber: &episode}},
	})
	got := rows(t, db, `SELECT official_rating, production_year, overview, sort_name, original_title, series_name, season_number,
       episode_number, runtime_minutes, premiere_date, studios FROM plex
UNION ALL SELECT official_rating, production_year, NULL, NULL, NULL, series_name, season_number,
       episode_number, NULL, NULL, NULL FROM tautulli`)
	if len(got) != 2 {
		t.Fatal(got)
	}
	r := got[0]
	rowIs(t, r[:9], "TV-MA", int64(2008), "Crime.", "pilot", "Pilot", "Breaking Bad", int64(1), int64(2), 58.5)
	if r[10] != "AMC" {
		t.Error(r[10])
	}
	if pd, err := time.Parse("2006-01-02T15:04:05.9999999-07:00", r[9].(string)); err != nil || !pd.Equal(*premiere) {
		t.Errorf("premiere_date %v: %v", r[9], err)
	}
	rowIs(t, []any{got[1][0], got[1][1], got[1][5]}, "TV-MA", int64(2008), "Breaking Bad")
}
