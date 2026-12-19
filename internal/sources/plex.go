package sources

import (
	"context"
	"github.com/jgarza9788/torrentruler/internal/dtparse"
	"strings"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

// Adapter is ISourceAdapter: one data source's connector.
type Adapter interface {
	SourceType() domain.SourceType
	TestConnection(ctx context.Context, conn *domain.SourceConnectionInfo) domain.ConnectionTestResult
	Fetch(ctx context.Context, conn *domain.SourceConnectionInfo) (*domain.SourceFetchResult, error)
}

type PlexAdapter struct{ http *HTTPClientFactory }

func NewPlexAdapter(f *HTTPClientFactory) *PlexAdapter { return &PlexAdapter{http: f} }

func (a *PlexAdapter) SourceType() domain.SourceType { return domain.Plex }

func failed(start time.Time, err error) domain.ConnectionTestResult {
	msg := err.Error()
	return domain.ConnectionTestResult{Success: false, Message: &msg, Duration: time.Since(start)}
}

func succeeded(start time.Time, msg string) domain.ConnectionTestResult {
	return domain.ConnectionTestResult{Success: true, Message: &msg, Duration: time.Since(start)}
}

func (a *PlexAdapter) TestConnection(ctx context.Context, conn *domain.SourceConnectionInfo) domain.ConnectionTestResult {
	start := time.Now()
	err := func() error {
		client := a.http.For(conn)
		cctx, cancel := timeoutCtx(ctx, conn.TimeoutSeconds)
		defer cancel()
		// /library/sections (not /identity) so a missing/invalid X-Plex-Token actually fails the test.
		req, err := plexRequest(conn, "/library/sections")
		if err != nil {
			return err
		}
		resp, err := send(cctx, client, req)
		if err != nil {
			return err
		}
		return resp.ensureSuccess("Plex", "")
	}()
	if err != nil {
		return failed(start, err)
	}
	return succeeded(start, "Connected to Plex Media Server.")
}

func plexRequest(conn *domain.SourceConnectionInfo, path string) (*request, error) {
	req, err := newRequest("GET", baseURL(conn)+path)
	if err != nil {
		return nil, err
	}
	req.add("Accept", "application/json")
	if !domain.IsNullOrEmptyP(conn.APIKey) {
		if err := req.add("X-Plex-Token", *conn.APIKey); err != nil {
			return nil, err
		}
	}
	return req, nil
}

func plexGet(ctx context.Context, client httpDoer, conn *domain.SourceConnectionInfo, path string) ([]byte, error) {
	req, err := plexRequest(conn, path)
	if err != nil {
		return nil, err
	}
	resp, err := send(ctx, client, req)
	if err != nil {
		return nil, err
	}
	if err := resp.ensureSuccess("Plex", ""); err != nil {
		return nil, err
	}
	return resp.jsonBytes()
}

type plexDirectory struct{ Key, Type *string }

type plexTag struct{ Tag *string }

type plexMedia struct{ Part []*plexPart }

type plexPart struct{ File *string }

type plexMetadata struct {
	RatingKey, Title, Type                           *string
	AddedAt, Duration                                int64
	Genre                                            []*plexTag
	AudienceRating, Rating                           *float64
	ContentRating, Summary, TitleSort, OriginalTitle *string
	GrandparentTitle, OriginallyAvailableAt, Studio  *string
	Year, ParentIndex, Index                         *int
	Media                                            []*plexMedia
}

const plexNS = adaptersNS + "PlexAdapter+"

// readContainer reads {"MediaContainer": {"<listName>": [...]}}, returning the list (nil when
// any level is null or absent).
func readContainer[T any](data []byte, respType, containerType, listName, elemType string, item func(*jsonx.Dec) (T, error)) ([]T, bool, error) {
	var list []T
	hasList := false
	err := decodeRoot(data, func(d *jsonx.Dec) error {
		_, err := readObject(d, plexNS+respType, []prop{{"MediaContainer", func(d *jsonx.Dec) error {
			list, hasList = nil, false
			isNull, err := readObject(d, plexNS+containerType, []prop{{listName, func(d *jsonx.Dec) error {
				var err error
				list, err = readList(d, plexNS+elemType, item)
				hasList = true
				return err
			}}})
			if !isNull && !hasList {
				hasList = true // the container's default: an empty list
			}
			return err
		}}})
		return err
	})
	return list, hasList, err
}

func (a *PlexAdapter) Fetch(ctx context.Context, conn *domain.SourceConnectionInfo) (*domain.SourceFetchResult, error) {
	client := a.http.For(conn)
	cctx, cancel := timeoutCtx(ctx, conn.TimeoutSeconds)
	defer cancel()

	data, err := plexGet(cctx, client, conn, "/library/sections")
	if err != nil {
		return nil, err
	}
	dirs, _, err := readContainer(data, "PlexSectionsResponse", "PlexSectionsContainer", "Directory", "PlexDirectory",
		func(d *jsonx.Dec) (*plexDirectory, error) {
			x := &plexDirectory{Key: domain.Ptr(""), Type: domain.Ptr("")}
			isNull, err := readObject(d, plexNS+"PlexDirectory", []prop{{"key", strField(&x.Key)}, {"type", strField(&x.Type)}})
			if isNull {
				return nil, err
			}
			return x, err
		})
	if err != nil {
		return nil, err
	}

	items := []domain.MediaItemRecord{}
	for _, dir := range dirs {
		if dir == nil {
			return nil, dotnet.NullReference()
		}
		typeFilter := ""
		if dir.Type != nil && *dir.Type == "show" {
			typeFilter = "?type=4"
		}
		data, err := plexGet(cctx, client, conn, "/library/sections/"+domain.Str(dir.Key)+"/all"+typeFilter)
		if err != nil {
			return nil, err
		}
		metas, _, err := readContainer(data, "PlexItemsResponse", "PlexItemsContainer", "Metadata", "PlexMetadata", readPlexMetadata)
		if err != nil {
			return nil, err
		}
		for _, meta := range metas {
			if meta == nil {
				return nil, dotnet.NullReference()
			}
			filePaths := []string{}
			for _, m := range meta.Media {
				if m == nil {
					return nil, dotnet.NullReference()
				}
				for _, p := range m.Part {
					if p == nil {
						return nil, dotnet.NullReference()
					}
					if !domain.IsNullOrEmptyP(p.File) {
						filePaths = append(filePaths, *p.File)
					}
				}
			}
			genres, err := joinPlexTags(meta.Genre)
			if err != nil {
				return nil, err
			}
			r := domain.MediaItemRecord{
				InstanceID: conn.InstanceID, InstanceName: conn.InstanceName, SourceType: domain.Plex,
				ExternalKey: meta.RatingKey, Title: meta.Title, MediaType: meta.Type, Genres: genres,
				CommunityRating: meta.AudienceRating, CriticRating: meta.Rating, OfficialRating: meta.ContentRating,
				ProductionYear: meta.Year, Overview: meta.Summary, SortName: meta.TitleSort, OriginalTitle: meta.OriginalTitle,
				SeriesName: meta.GrandparentTitle, SeasonNumber: meta.ParentIndex, EpisodeNumber: meta.Index,
				Studios: meta.Studio, FilePaths: filePaths,
			}
			if meta.Duration > 0 {
				r.RuntimeMinutes = domain.Ptr(float64(meta.Duration) / 60_000.0)
			}
			if meta.OriginallyAvailableAt != nil {
				if o, ok := dtparse.TryParseOffset(*meta.OriginallyAvailableAt, dtparse.AssumeUniversal); ok {
					t := o.Time()
					r.PremiereDate = &t
				}
			}
			if meta.AddedAt > 0 {
				t, err := dotnet.FromUnixTimeSeconds(meta.AddedAt)
				if err != nil {
					return nil, err
				}
				r.AddedAt = &t
			}
			items = append(items, r)
		}
	}
	return &domain.SourceFetchResult{MediaItems: items}, nil
}

func joinPlexTags(tags []*plexTag) (*string, error) {
	if tags == nil {
		return nil, nil
	}
	var list []string
	for _, t := range tags {
		if t == nil {
			return nil, dotnet.NullReference()
		}
		if t.Tag != nil {
			if s := domain.Trim(*t.Tag); s != "" {
				list = append(list, s)
			}
		}
	}
	if len(list) == 0 {
		return nil, nil
	}
	s := strings.Join(list, ",")
	return &s, nil
}

func readPlexMetadata(d *jsonx.Dec) (*plexMetadata, error) {
	m := &plexMetadata{RatingKey: domain.Ptr(""), Title: domain.Ptr(""), Type: domain.Ptr("")}
	isNull, err := readObject(d, plexNS+"PlexMetadata", []prop{
		{"ratingKey", strField(&m.RatingKey)},
		{"title", strField(&m.Title)},
		{"type", strField(&m.Type)},
		{"addedAt", int64Field(&m.AddedAt)},
		{"Genre", func(d *jsonx.Dec) error {
			var err error
			m.Genre, err = readList(d, plexNS+"PlexTag", func(d *jsonx.Dec) (*plexTag, error) {
				t := &plexTag{}
				isNull, err := readObject(d, plexNS+"PlexTag", []prop{{"tag", strField(&t.Tag)}})
				if isNull {
					return nil, err
				}
				return t, err
			})
			return err
		}},
		{"audienceRating", doublePField(&m.AudienceRating)},
		{"rating", doublePField(&m.Rating)},
		{"contentRating", strField(&m.ContentRating)},
		{"year", int32PField(&m.Year)},
		{"summary", strField(&m.Summary)},
		{"titleSort", strField(&m.TitleSort)},
		{"originalTitle", strField(&m.OriginalTitle)},
		{"grandparentTitle", strField(&m.GrandparentTitle)},
		{"parentIndex", int32PField(&m.ParentIndex)},
		{"index", int32PField(&m.Index)},
		{"duration", int64Field(&m.Duration)},
		{"originallyAvailableAt", strField(&m.OriginallyAvailableAt)},
		{"studio", strField(&m.Studio)},
		{"Media", func(d *jsonx.Dec) error {
			var err error
			m.Media, err = readList(d, plexNS+"PlexMedia", func(d *jsonx.Dec) (*plexMedia, error) {
				x := &plexMedia{}
				isNull, err := readObject(d, plexNS+"PlexMedia", []prop{{"Part", func(d *jsonx.Dec) error {
					var err error
					x.Part, err = readList(d, plexNS+"PlexPart", func(d *jsonx.Dec) (*plexPart, error) {
						p := &plexPart{}
						isNull, err := readObject(d, plexNS+"PlexPart", []prop{{"file", strField(&p.File)}})
						if isNull {
							return nil, err
						}
						return p, err
					})
					return err
				}}})
				if isNull {
					return nil, err
				}
				return x, err
			})
			return err
		}},
	})
	if isNull {
		return nil, err
	}
	return m, err
}
