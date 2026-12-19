package sources

import (
	"context"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

// Ported from TautulliAdapterTests, JellyfinAdapterTests, JellystatAdapterTests.

var bg = context.Background()

func utc(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		panic(err)
	}
	return t
}

func timeIs(t *testing.T, got *time.Time, want string) {
	t.Helper()
	if got == nil || !got.Equal(utc(want)) {
		t.Errorf("time %v, want %s", got, want)
	}
}

func intIs(t *testing.T, got *int, want int) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("int %v, want %d", got, want)
	}
}

func floatIs(t *testing.T, got *float64, want float64) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("float %v, want %v", got, want)
	}
}

func strIs(t *testing.T, got *string, want string) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("string %v, want %q", got, want)
	}
}

func TestTautulli_MapsDescriptiveFieldsFromTheHistoryRow(t *testing.T) {
	base := fakeServer(t, func(fakeReq) reply {
		return jsonReply(`{"response":{"data":{"data":[
  {"rating_key":42,"full_title":"Show - Pilot","media_type":"episode","friendly_name":"alice","date":1767225600,
   "year":2008,"original_title":"Pilote","grandparent_title":"Show","parent_media_index":1,"media_index":2,
   "originally_available_at":"2008-01-20"}
]}}}`)
	})
	res, err := NewTautulliAdapter(NewHTTPClientFactory()).Fetch(bg, withKey(conn(4, "t1", domain.Tautulli, base), "key"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.WatchHistory) != 1 {
		t.Fatal(res.WatchHistory)
	}
	r := res.WatchHistory[0]
	intIs(t, r.ProductionYear, 2008)
	strIs(t, r.OriginalTitle, "Pilote")
	strIs(t, r.SeriesName, "Show")
	intIs(t, r.SeasonNumber, 1)
	intIs(t, r.EpisodeNumber, 2)
	timeIs(t, r.PremiereDate, "2008-01-20T00:00:00Z")
}

const jfLibrary = `{"Items":[
  {"Id":"m1","Name":"Foo","Type":"Movie","Path":"/media/Foo.mkv","Genres":["Drama","Sci-Fi"],"CommunityRating":7.4,"CriticRating":85},
  {"Id":"e1","Name":"Bar S01E01","Type":"Episode","Path":"/media/Bar.mkv","Genres":[]}
]}`

func jellyfinServer(t *testing.T, perUser func(user string) *reply, usersForbidden bool) string {
	return fakeServer(t, func(r fakeReq) reply {
		switch {
		case r.Path == "/Items":
			return jsonReply(jfLibrary)
		case r.Path == "/Users":
			if usersForbidden {
				return reply{Status: 403}
			}
			return jsonReply(`[{"Id":"u-alice","Name":"alice"},{"Id":"u-bob","Name":"bob"}]`)
		case strings.HasPrefix(r.Path, "/Users/") && strings.HasSuffix(r.Path, "/Items"):
			if rep := perUser(strings.Split(r.Path, "/")[2]); rep != nil {
				return *rep
			}
			return jsonReply(`{"Items":[]}`)
		}
		return reply{Status: 404}
	})
}

func jfFetch(t *testing.T, base string) *domain.SourceFetchResult {
	t.Helper()
	res, err := NewJellyfinAdapter(NewHTTPClientFactory()).Fetch(bg, withKey(conn(3, "jf1", domain.Jellyfin, base), "key"))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func mediaByKey(t *testing.T, r *domain.SourceFetchResult, key string) domain.MediaItemRecord {
	t.Helper()
	for _, m := range r.MediaItems {
		if str(m.ExternalKey) == key {
			return m
		}
	}
	t.Fatalf("no media item %s", key)
	return domain.MediaItemRecord{}
}

func historyBy(t *testing.T, r *domain.SourceFetchResult, pred func(domain.WatchHistoryRecord) bool) domain.WatchHistoryRecord {
	t.Helper()
	var found []domain.WatchHistoryRecord
	for _, w := range r.WatchHistory {
		if pred(w) {
			found = append(found, w)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d matching history rows", len(found))
	}
	return found[0]
}

func byKey(k string) func(domain.WatchHistoryRecord) bool {
	return func(w domain.WatchHistoryRecord) bool { return str(w.ExternalKey) == k }
}

func TestJellyfin_TurnsEachUsersPlayedItemsIntoHistoryRows(t *testing.T) {
	alice := jsonReply(`{"Items":[
  {"Id":"m1","Name":"Foo","Type":"Movie","Path":"/media/Foo.mkv","Genres":["Drama","Sci-Fi"],"CommunityRating":7.4,"CriticRating":85,
   "UserData":{"PlayedPercentage":87.5,"PlaybackPositionTicks":63576250000,"PlayCount":2,"Played":true,"LastPlayedDate":"2026-10-09T00:00:21.2336812Z"}},
  {"Id":"e1","Name":"Bar S01E01","Type":"Episode","Path":"/media/Bar.mkv",
   "UserData":{"PlayCount":1,"Played":true,"LastPlayedDate":"2026-10-01T12:00:00Z"}}
]}`)
	res := jfFetch(t, jellyfinServer(t, func(u string) *reply {
		if u == "u-alice" {
			return &alice
		}
		return nil
	}, false))
	if len(res.MediaItems) != 2 || len(res.WatchHistory) != 2 {
		t.Fatalf("%d media, %d history", len(res.MediaItems), len(res.WatchHistory))
	}
	lib := mediaByKey(t, res, "m1")
	floatIs(t, lib.CommunityRating, 7.4)
	floatIs(t, lib.CriticRating, 85)
	strIs(t, lib.Genres, "Drama,Sci-Fi")
	if e := mediaByKey(t, res, "e1"); e.CommunityRating != nil || e.CriticRating != nil || e.Genres != nil {
		t.Errorf("e1: %v %v %v", e.CommunityRating, e.CriticRating, e.Genres)
	}
	m := historyBy(t, res, byKey("m1"))
	strIs(t, m.UserName, "alice")
	strIs(t, m.MediaTitle, "Foo")
	strIs(t, m.MediaType, "Movie")
	strIs(t, m.Genres, "Drama,Sci-Fi")
	floatIs(t, m.PercentComplete, 87.5)
	if m.TimesPlayed == nil || *m.TimesPlayed != 2 {
		t.Error("times played", m.TimesPlayed)
	}
	floatIs(t, m.CommunityRating, 7.4)
	floatIs(t, m.CriticRating, 85)
	timeIs(t, m.WatchedAt, "2026-10-09T00:00:21.2336812Z")
	if m.InstanceID != 3 || m.InstanceName != "jf1" || m.SourceType != domain.Jellyfin || str(m.FilePath) != "/media/Foo.mkv" {
		t.Errorf("%+v", m)
	}
	// A fully played item with no recorded percentage counts as 100% watched.
	floatIs(t, historyBy(t, res, byKey("e1")).PercentComplete, 100)
}

func TestJellyfin_CarriesDescriptiveMetadataOntoLibraryAndHistoryRows(t *testing.T) {
	const item = `{"Id":"e9","Name":"Pilot","Type":"Episode","Path":"/media/Pilot.mkv","OfficialRating":"TV-MA","ProductionYear":2008,
 "Overview":"A teacher turns to crime.","SortName":"pilot","OriginalTitle":"Pilot (orig)","SeriesName":"Breaking Bad",
 "ParentIndexNumber":1,"IndexNumber":2,"RunTimeTicks":36000000000,"PremiereDate":"2008-01-20T00:00:00.0000000Z",
 "Studios":[{"Name":"Sony"},{"Name":"AMC"}],
 "UserData":{"PlayCount":1,"Played":true}}`
	res := jfFetch(t, fakeServer(t, func(r fakeReq) reply {
		if r.Path == "/Users" {
			return jsonReply(`[{"Id":"u1","Name":"alice"}]`)
		}
		return jsonReply(`{"Items":[` + item + `]}`)
	}))
	if len(res.MediaItems) != 1 || len(res.WatchHistory) != 1 {
		t.Fatalf("%d media, %d history", len(res.MediaItems), len(res.WatchHistory))
	}
	l := res.MediaItems[0]
	strIs(t, l.OfficialRating, "TV-MA")
	intIs(t, l.ProductionYear, 2008)
	strIs(t, l.Overview, "A teacher turns to crime.")
	strIs(t, l.SortName, "pilot")
	strIs(t, l.OriginalTitle, "Pilot (orig)")
	strIs(t, l.SeriesName, "Breaking Bad")
	intIs(t, l.SeasonNumber, 1)
	intIs(t, l.EpisodeNumber, 2)
	floatIs(t, l.RuntimeMinutes, 60)
	strIs(t, l.Studios, "Sony,AMC")
	timeIs(t, l.PremiereDate, "2008-01-20T00:00:00Z")
	w := res.WatchHistory[0]
	strIs(t, w.OfficialRating, "TV-MA")
	intIs(t, w.ProductionYear, 2008)
	strIs(t, w.SeriesName, "Breaking Bad")
}

func TestJellyfin_SkipsItemsAUserNeverStarted_AndKeepsPartiallyWatchedOnes(t *testing.T) {
	bob := jsonReply(`{"Items":[
  {"Id":"m1","Name":"Foo","Type":"Movie","UserData":{"PlayCount":0,"Played":false,"PlaybackPositionTicks":0}},
  {"Id":"e1","Name":"Bar","Type":"Episode","UserData":{"PlayCount":0,"Played":false,"PlaybackPositionTicks":9000000000,"PlayedPercentage":12.5}},
  {"Id":"x9","Name":"No data at all","Type":"Movie"}
]}`)
	res := jfFetch(t, jellyfinServer(t, func(u string) *reply {
		if u == "u-bob" {
			return &bob
		}
		return nil
	}, false))
	if len(res.WatchHistory) != 1 {
		t.Fatal(res.WatchHistory)
	}
	r := res.WatchHistory[0]
	strIs(t, r.UserName, "bob")
	strIs(t, r.ExternalKey, "e1")
	floatIs(t, r.PercentComplete, 12.5)
	if r.TimesPlayed == nil || *r.TimesPlayed != 0 {
		t.Error(r.TimesPlayed)
	}
}

func TestJellyfin_WhenUsersCantBeListed_StillReturnsTheLibrary(t *testing.T) {
	res := jfFetch(t, jellyfinServer(t, func(string) *reply { return nil }, true))
	if len(res.MediaItems) != 2 || len(res.WatchHistory) != 0 {
		t.Fatalf("%d media, %d history", len(res.MediaItems), len(res.WatchHistory))
	}
}

func TestJellyfin_OneUsersFailure_DoesNotDropTheOthers(t *testing.T) {
	ok := jsonReply(`{"Items":[{"Id":"m1","Name":"Foo","Type":"Movie","UserData":{"PlayCount":1,"Played":true}}]}`)
	res := jfFetch(t, jellyfinServer(t, func(u string) *reply {
		if u == "u-alice" {
			return &reply{Status: 500}
		}
		return &ok
	}, false))
	if len(res.WatchHistory) != 1 || str(res.WatchHistory[0].UserName) != "bob" {
		t.Fatal(res.WatchHistory)
	}
}

func detailID(t *testing.T, body string) string {
	e, err := jsonx.ParseElement([]byte(body))
	if err != nil {
		t.Error(err)
		return ""
	}
	id, _ := e.GetFirst("Id")
	return id.Str
}

func jsFetch(t *testing.T, a *JellystatAdapter, base string) *domain.SourceFetchResult {
	t.Helper()
	res, err := a.Fetch(bg, withKey(conn(7, "js1", domain.Jellystat, base), "key"))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestJellystat_ReadsEveryPage_AndResolvesPathsThroughItemDetails(t *testing.T) {
	var details, pages []string
	base := fakeServer(t, func(r fakeReq) reply {
		if v := r.Header.Values("x-api-token"); len(v) != 1 || v[0] != "key" {
			t.Errorf("x-api-token %v", v)
		}
		if r.Path == "/api/getHistory" {
			pages = append(pages, r.Query)
			if strings.Contains(r.Query, "page=1") {
				return jsonReply(`{"current_page":1,"pages":2,"results":[
  {"NowPlayingItemId":"movie1","NowPlayingItemName":"Foo","UserName":"alice","ActivityDateInserted":"2026-01-01T00:00:00Z","PercentComplete":90},
  {"NowPlayingItemId":"series1","EpisodeId":"ep1","NowPlayingItemName":"Bar S01E01","UserName":"bob","ActivityDateInserted":"2026-01-02T00:00:00Z"}
]}`)
			}
			return jsonReply(`{"current_page":2,"pages":2,"results":[
  {"NowPlayingItemId":"movie1","NowPlayingItemName":"Foo","UserName":"bob","ActivityDateInserted":"2026-01-03T00:00:00Z"}
]}`)
		}
		if r.Path != "/api/getItemDetails" || r.Method != "POST" {
			t.Errorf("%s %s", r.Method, r.Path)
		}
		id := detailID(t, r.Body)
		details = append(details, id)
		switch id {
		case "movie1":
			return jsonReply(`[{"Id":"movie1","Name":"Foo","Type":"Movie","Genres":["Drama","Sci-Fi"],"times_played":12,"Path":"/media/movies/Foo/Foo.mkv","Size":123}]`)
		case "ep1":
			return jsonReply(`[{"EpisodeId":"ep1","FileName":"Bar","Type":"Episode","Genres":[],"Path":"/media/tv/Bar/S01E01.mkv"}]`)
		}
		return reply{Status: 404}
	})
	res := jsFetch(t, NewJellystatAdapter(NewHTTPClientFactory()), base)
	if len(pages) != 2 || len(res.WatchHistory) != 3 {
		t.Fatalf("%d pages, %d rows", len(pages), len(res.WatchHistory))
	}
	// Each distinct item is looked up once, however many plays it has.
	sort.Strings(details)
	if strings.Join(details, ",") != "ep1,movie1" {
		t.Error(details)
	}
	ep := historyBy(t, res, func(w domain.WatchHistoryRecord) bool {
		return str(w.UserName) == "bob" && str(w.MediaTitle) == "Bar S01E01"
	})
	strIs(t, ep.ExternalKey, "ep1")
	strIs(t, ep.FilePath, "/media/tv/Bar/S01E01.mkv")
	for _, w := range res.WatchHistory {
		if str(w.ExternalKey) == "movie1" {
			strIs(t, w.FilePath, "/media/movies/Foo/Foo.mkv")
		}
	}
}

func TestJellystat_TakesTypeGenresAndTimesPlayedFromItemDetails(t *testing.T) {
	base := fakeServer(t, func(r fakeReq) reply {
		if r.Path == "/api/getHistory" {
			return jsonReply(`{"pages":1,"results":[{"NowPlayingItemId":"m1","UserName":"a"},{"NowPlayingItemId":"e1","EpisodeId":"e1","UserName":"a"},{"NowPlayingItemId":"x1","UserName":"a"}]}`)
		}
		switch detailID(t, r.Body) {
		case "m1":
			return jsonReply(`[{"Type":"Movie","Genres":["Drama","Sci-Fi"],"times_played":"12","Path":"/m.mkv"}]`)
		case "e1":
			// Genres as objects, and a nested "Type" that must not win over the item's own.
			return jsonReply(`[{"Type":"Episode","Genres":[{"Name":"Comedy"}],"Path":"/e.mkv","MediaStreams":[{"Type":"Video"}]}]`)
		}
		// No genres, no time played, no type: all three stay null rather than empty.
		return jsonReply(`[{"Path":"/x.mkv"}]`)
	})
	res := jsFetch(t, NewJellystatAdapter(NewHTTPClientFactory()), base)
	m := historyBy(t, res, byKey("m1"))
	strIs(t, m.MediaType, "Movie")
	strIs(t, m.Genres, "Drama,Sci-Fi")
	if m.TimesPlayed == nil || *m.TimesPlayed != 12 {
		t.Error(m.TimesPlayed)
	}
	e := historyBy(t, res, byKey("e1"))
	strIs(t, e.MediaType, "Episode")
	strIs(t, e.Genres, "Comedy")
	if e.TimesPlayed != nil {
		t.Error(*e.TimesPlayed)
	}
	if x := historyBy(t, res, byKey("x1")); x.MediaType != nil || x.Genres != nil || x.TimesPlayed != nil {
		t.Errorf("%+v", x)
	}
}

func TestJellystat_LooksUpDetailsEvenWhenHistoryAlreadyHasAPath(t *testing.T) {
	var lookups int32
	base := fakeServer(t, func(r fakeReq) reply {
		if r.Path == "/api/getHistory" {
			return jsonReply(`{"pages":1,"results":[{"NowPlayingItemId":"m1","FullPath":"/from/history.mkv","UserName":"a"}]}`)
		}
		atomic.AddInt32(&lookups, 1)
		return jsonReply(`[{"Type":"Movie","Path":"/from/details.mkv"}]`)
	})
	res := jsFetch(t, NewJellystatAdapter(NewHTTPClientFactory()), base)
	if len(res.WatchHistory) != 1 || lookups != 1 {
		t.Fatal(len(res.WatchHistory), lookups)
	}
	strIs(t, res.WatchHistory[0].MediaType, "Movie")
	strIs(t, res.WatchHistory[0].FilePath, "/from/history.mkv") // a path the history already carried wins
}

func TestJellystat_CachesItemPaths_AndKeepsRowsWhoseLookupFails(t *testing.T) {
	var calls int32
	base := fakeServer(t, func(r fakeReq) reply {
		if r.Path == "/api/getHistory" {
			return jsonReply(`{"pages":1,"results":[
  {"NowPlayingItemId":"movie1","UserName":"alice"},
  {"NowPlayingItemId":"gone","UserName":"alice"}
]}`)
		}
		atomic.AddInt32(&calls, 1)
		if detailID(t, r.Body) == "movie1" {
			return jsonReply(`[{"Path":"/media/movies/Foo.mkv"}]`)
		}
		return reply{Status: 500}
	})
	a := NewJellystatAdapter(NewHTTPClientFactory())
	first := jsFetch(t, a, base)
	if len(first.WatchHistory) != 2 || historyBy(t, first, byKey("gone")).FilePath != nil || calls != 2 {
		t.Fatal(len(first.WatchHistory), calls)
	}
	// movie1 is cached; only the failed lookup is retried.
	jsFetch(t, a, base)
	if calls != 3 {
		t.Fatal(calls)
	}
}

func TestJellystat_TakesDescriptiveMetadataFromItemDetails(t *testing.T) {
	base := fakeServer(t, func(r fakeReq) reply {
		if r.Path == "/api/getHistory" {
			return jsonReply(`{"pages":1,"results":[{"NowPlayingItemId":"m1","NowPlayingItemName":"Foo","SeriesName":"Show","UserName":"alice","ActivityDateInserted":"2026-01-01T00:00:00Z"}]}`)
		}
		return jsonReply(`[{"Path":"/media/Foo.mkv","OfficialRating":"PG-13","ProductionYear":2020,"Overview":"A film.","RunTimeTicks":54000000000,"PremiereDate":"2020-05-01T00:00:00Z","Studios":[{"Name":"Acme"}],"ParentIndexNumber":3,"IndexNumber":4}]`)
	})
	res := jsFetch(t, NewJellystatAdapter(NewHTTPClientFactory()), base)
	if len(res.WatchHistory) != 1 {
		t.Fatal(res.WatchHistory)
	}
	r := res.WatchHistory[0]
	strIs(t, r.OfficialRating, "PG-13")
	intIs(t, r.ProductionYear, 2020)
	strIs(t, r.Overview, "A film.")
	floatIs(t, r.RuntimeMinutes, 90)
	strIs(t, r.Studios, "Acme")
	strIs(t, r.SeriesName, "Show")
	intIs(t, r.SeasonNumber, 3)
	intIs(t, r.EpisodeNumber, 4)
	timeIs(t, r.PremiereDate, "2020-05-01T00:00:00Z")
}
