package sources

import (
	"context"
	"strings"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

type JellyfinAdapter struct{ http *HTTPClientFactory }

func NewJellyfinAdapter(f *HTTPClientFactory) *JellyfinAdapter { return &JellyfinAdapter{http: f} }

func (a *JellyfinAdapter) SourceType() domain.SourceType { return domain.Jellyfin }

// jellyfinItemFields are the item fields both the library fetch and the per-user fetches ask for.
const jellyfinItemFields = "Path,Genres,CommunityRating,CriticRating,Overview,OriginalTitle,SortName,Studios"

const ticksPerMinute = 600_000_000.0

const jellyfinNS = adaptersNS + "JellyfinAdapter+"

func (a *JellyfinAdapter) TestConnection(ctx context.Context, conn *domain.SourceConnectionInfo) domain.ConnectionTestResult {
	start := time.Now()
	err := func() error {
		client := a.http.For(conn)
		cctx, cancel := timeoutCtx(ctx, conn.TimeoutSeconds)
		defer cancel()
		req, err := jellyfinRequest(conn, "/System/Info")
		if err != nil {
			return err
		}
		resp, err := send(cctx, client, req)
		if err != nil {
			return err
		}
		return resp.ensureSuccess("Jellyfin", "")
	}()
	if err != nil {
		return failed(start, err)
	}
	return succeeded(start, "Connected to Jellyfin.")
}

// jellyfinRequest authenticates with Authorization: MediaBrowser Token="<key>".
func jellyfinRequest(conn *domain.SourceConnectionInfo, pathAndQuery string) (*request, error) {
	req, err := newRequest("GET", baseURL(conn)+pathAndQuery)
	if err != nil {
		return nil, err
	}
	req.add("Accept", "application/json")
	if !domain.IsNullOrEmptyP(conn.APIKey) {
		req.tryAdd("Authorization", "MediaBrowser Token=\""+*conn.APIKey+"\"")
	}
	return req, nil
}

func jellyfinGet(ctx context.Context, client httpDoer, conn *domain.SourceConnectionInfo, pathAndQuery string) ([]byte, error) {
	req, err := jellyfinRequest(conn, pathAndQuery)
	if err != nil {
		return nil, err
	}
	resp, err := send(ctx, client, req)
	if err != nil {
		return nil, err
	}
	if err := resp.ensureSuccess("Jellyfin", ""); err != nil {
		return nil, err
	}
	return resp.jsonBytes()
}

type jellyfinItem struct {
	ID, Name, Type, Path                       *string
	Genres                                     []*string
	CommunityRating, CriticRating              *float64
	OfficialRating, Overview, SortName         *string
	OriginalTitle, SeriesName                  *string
	ProductionYear, ParentIndexNumber, IndexNo *int
	RunTimeTicks                               *int64
	PremiereDate, DateCreated                  *time.Time
	Studios                                    []*jellyfinNamed
	UserData                                   *jellyfinUserData
}

type jellyfinNamed struct{ Name *string }

type jellyfinUser struct{ ID, Name *string }

type jellyfinUserData struct {
	PlayedPercentage      *float64
	PlaybackPositionTicks int64
	PlayCount             int64
	Played                bool
	LastPlayedDate        *time.Time
}

func readJellyfinItems(data []byte) ([]*jellyfinItem, error) {
	var items []*jellyfinItem
	err := decodeRoot(data, func(d *jsonx.Dec) error {
		_, err := readObject(d, jellyfinNS+"JellyfinItemsResponse", []prop{{"Items", func(d *jsonx.Dec) error {
			var err error
			items, err = readList(d, jellyfinNS+"JellyfinItem", readJellyfinItem)
			return err
		}}})
		return err
	})
	return items, err
}

func readJellyfinItem(d *jsonx.Dec) (*jellyfinItem, error) {
	i := &jellyfinItem{ID: domain.Ptr(""), Name: domain.Ptr(""), Type: domain.Ptr("")}
	isNull, err := readObject(d, jellyfinNS+"JellyfinItem", []prop{
		{"Id", strField(&i.ID)},
		{"Name", strField(&i.Name)},
		{"Type", strField(&i.Type)},
		{"Path", strField(&i.Path)},
		{"Genres", strListField(&i.Genres)},
		{"CommunityRating", doublePField(&i.CommunityRating)},
		{"CriticRating", doublePField(&i.CriticRating)},
		{"OfficialRating", strField(&i.OfficialRating)},
		{"ProductionYear", int32PField(&i.ProductionYear)},
		{"Overview", strField(&i.Overview)},
		{"SortName", strField(&i.SortName)},
		{"OriginalTitle", strField(&i.OriginalTitle)},
		{"SeriesName", strField(&i.SeriesName)},
		{"ParentIndexNumber", int32PField(&i.ParentIndexNumber)},
		{"IndexNumber", int32PField(&i.IndexNo)},
		{"RunTimeTicks", int64PField(&i.RunTimeTicks)},
		{"PremiereDate", dtoPField(&i.PremiereDate)},
		{"Studios", func(d *jsonx.Dec) error {
			var err error
			i.Studios, err = readList(d, jellyfinNS+"JellyfinNamed", func(d *jsonx.Dec) (*jellyfinNamed, error) {
				n := &jellyfinNamed{Name: domain.Ptr("")}
				isNull, err := readObject(d, jellyfinNS+"JellyfinNamed", []prop{{"Name", strField(&n.Name)}})
				if isNull {
					return nil, err
				}
				return n, err
			})
			return err
		}},
		{"DateCreated", dtoPField(&i.DateCreated)},
		{"UserData", func(d *jsonx.Dec) error {
			u := &jellyfinUserData{}
			isNull, err := readObject(d, jellyfinNS+"JellyfinUserData", []prop{
				{"PlayedPercentage", doublePField(&u.PlayedPercentage)},
				{"PlaybackPositionTicks", int64Field(&u.PlaybackPositionTicks)},
				{"PlayCount", int64Field(&u.PlayCount)},
				{"Played", boolField(&u.Played)},
				{"LastPlayedDate", dtoPField(&u.LastPlayedDate)},
			})
			if isNull {
				i.UserData = nil
			} else {
				i.UserData = u
			}
			return err
		}},
	})
	if isNull {
		return nil, err
	}
	return i, err
}

// joinNames joins the non-blank names, trimmed, with commas; nil when there are none.
func joinNames(names []*string) *string {
	var list []string
	for _, n := range names {
		if n != nil && !domain.IsNullOrWhiteSpace(*n) {
			list = append(list, domain.Trim(*n))
		}
	}
	if len(list) == 0 {
		return nil
	}
	s := strings.Join(list, ",")
	return &s
}

func studioNames(studios []*jellyfinNamed) (*string, error) {
	if studios == nil {
		return nil, nil
	}
	names := make([]*string, 0, len(studios))
	for _, s := range studios {
		if s == nil {
			return nil, dotnet.NullReference()
		}
		names = append(names, s.Name)
	}
	return joinNames(names), nil
}

func runtimeMinutes(ticks *int64) *float64 {
	if ticks == nil {
		return nil
	}
	v := float64(*ticks) / ticksPerMinute
	return &v
}

func (a *JellyfinAdapter) Fetch(ctx context.Context, conn *domain.SourceConnectionInfo) (*domain.SourceFetchResult, error) {
	client := a.http.For(conn)
	cctx, cancel := timeoutCtx(ctx, conn.TimeoutSeconds)
	defer cancel()

	data, err := jellyfinGet(cctx, client, conn, "/Items?Recursive=true&IncludeItemTypes=Movie,Episode&Fields="+jellyfinItemFields+",DateCreated")
	if err != nil {
		return nil, err
	}
	payload, err := readJellyfinItems(data)
	if err != nil {
		return nil, err
	}
	items := make([]domain.MediaItemRecord, 0, len(payload))
	for _, i := range payload {
		if i == nil {
			return nil, dotnet.NullReference()
		}
		studios, err := studioNames(i.Studios)
		if err != nil {
			return nil, err
		}
		paths := []string{}
		if !domain.IsNullOrEmptyP(i.Path) {
			paths = []string{*i.Path}
		}
		items = append(items, domain.MediaItemRecord{
			InstanceID: conn.InstanceID, InstanceName: conn.InstanceName, SourceType: domain.Jellyfin,
			ExternalKey: i.ID, Title: i.Name, MediaType: i.Type, Genres: joinNames(i.Genres),
			CommunityRating: i.CommunityRating, CriticRating: i.CriticRating, OfficialRating: i.OfficialRating,
			ProductionYear: i.ProductionYear, Overview: i.Overview, SortName: i.SortName, OriginalTitle: i.OriginalTitle,
			SeriesName: i.SeriesName, SeasonNumber: i.ParentIndexNumber, EpisodeNumber: i.IndexNo,
			RuntimeMinutes: runtimeMinutes(i.RunTimeTicks), PremiereDate: i.PremiereDate, Studios: studios,
			FilePaths: paths, AddedAt: i.DateCreated,
		})
	}
	history, err := a.fetchWatchHistory(ctx, client, conn)
	if err != nil {
		return nil, err
	}
	return &domain.SourceFetchResult{MediaItems: items, WatchHistory: history}, nil
}

// isRecoverable: a failed request or unreadable response is recoverable; the caller cancelling
// the whole fetch is not.
func isRecoverable(err error, ctx context.Context) bool {
	return dotnet.IsA(err, "HttpRequestException") || dotnet.IsA(err, "InvalidOperationException") ||
		dotnet.IsA(err, "JsonException") || (dotnet.IsA(err, "OperationCanceledException") && ctx.Err() == nil)
}

// fetchWatchHistory reads each user's own play data. Listing users needs an admin key; without
// one this returns nothing rather than failing the fetch.
func (a *JellyfinAdapter) fetchWatchHistory(ctx context.Context, client httpDoer, conn *domain.SourceConnectionInfo) ([]domain.WatchHistoryRecord, error) {
	history := []domain.WatchHistoryRecord{}
	users, err := func() ([]*jellyfinUser, error) {
		cctx, cancel := timeoutCtx(ctx, conn.TimeoutSeconds)
		defer cancel()
		data, err := jellyfinGet(cctx, client, conn, "/Users")
		if err != nil {
			return nil, err
		}
		const typ = jellyfinNS + "JellyfinUser"
		var users []*jellyfinUser
		err = decodeRoot(data, func(d *jsonx.Dec) error {
			var err error
			users, err = readList(d, typ, func(d *jsonx.Dec) (*jellyfinUser, error) {
				u := &jellyfinUser{ID: domain.Ptr(""), Name: domain.Ptr("")}
				isNull, err := readObject(d, typ, []prop{{"Id", strField(&u.ID)}, {"Name", strField(&u.Name)}})
				if isNull {
					return nil, err
				}
				return u, err
			})
			return err
		})
		return users, err
	}()
	if err != nil {
		if isRecoverable(err, ctx) {
			return history, nil
		}
		return nil, err
	}

	for _, user := range users {
		if user == nil {
			return nil, dotnet.NullReference()
		}
		if domain.IsNullOrEmptyP(user.ID) {
			continue
		}
		err := func() error {
			// Per request, like the library fetch: TimeoutSeconds bounds one response, not the whole refresh.
			cctx, cancel := timeoutCtx(ctx, conn.TimeoutSeconds)
			defer cancel()
			data, err := jellyfinGet(cctx, client, conn, "/Users/"+dotnet.EscapeDataString(*user.ID)+
				"/Items?Recursive=true&IncludeItemTypes=Movie,Episode&Fields="+jellyfinItemFields+"&EnableImages=false")
			if err != nil {
				return err
			}
			payload, err := readJellyfinItems(data)
			if err != nil {
				return err
			}
			for _, i := range payload {
				if i == nil {
					return dotnet.NullReference()
				}
				ud := i.UserData
				if ud == nil || !(ud.Played || ud.PlayCount > 0 || ud.PlaybackPositionTicks > 0) {
					continue // never started by this user
				}
				studios, err := studioNames(i.Studios)
				if err != nil {
					return err
				}
				pct := ud.PlayedPercentage
				if pct == nil && ud.Played {
					pct = domain.Ptr(100.0)
				}
				playCount := ud.PlayCount
				history = append(history, domain.WatchHistoryRecord{
					InstanceID: conn.InstanceID, InstanceName: conn.InstanceName, SourceType: domain.Jellyfin,
					ExternalKey: i.ID, MediaTitle: i.Name, MediaType: i.Type, Genres: joinNames(i.Genres),
					CommunityRating: i.CommunityRating, CriticRating: i.CriticRating, OfficialRating: i.OfficialRating,
					ProductionYear: i.ProductionYear, Overview: i.Overview, SortName: i.SortName, OriginalTitle: i.OriginalTitle,
					SeriesName: i.SeriesName, SeasonNumber: i.ParentIndexNumber, EpisodeNumber: i.IndexNo,
					RuntimeMinutes: runtimeMinutes(i.RunTimeTicks), PremiereDate: i.PremiereDate, Studios: studios,
					FilePath: i.Path, UserName: user.Name, WatchedAt: ud.LastPlayedDate, PercentComplete: pct,
					TimesPlayed: &playCount,
				})
			}
			return nil
		}()
		if err != nil && !isRecoverable(err, ctx) {
			return nil, err
		}
	}
	return history, nil
}
