package sources

import (
	"context"
	"errors"
	"github.com/jgarza9788/torrentruler/internal/dtparse"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
)

// HistoryItemDetails is what a per-item details lookup found out about one watched item.
type HistoryItemDetails struct {
	Path, MediaType, Genres           *string
	TimesPlayed                       *int64
	CommunityRating, CriticRating     *float64
	OfficialRating                    *string
	ProductionYear                    *int
	Overview, SortName, OriginalTitle *string
	SeriesName                        *string
	SeasonNumber, EpisodeNumber       *int
	RuntimeMinutes                    *float64
	PremiereDate                      *time.Time
	Studios                           *string
}

func (h *HistoryItemDetails) empty() bool {
	return h.Path == nil && h.MediaType == nil && h.Genres == nil && h.TimesPlayed == nil &&
		h.CommunityRating == nil && h.CriticRating == nil && h.OfficialRating == nil && h.ProductionYear == nil &&
		h.Overview == nil && h.SortName == nil && h.OriginalTitle == nil && h.SeriesName == nil &&
		h.SeasonNumber == nil && h.EpisodeNumber == nil && h.RuntimeMinutes == nil && h.PremiereDate == nil && h.Studios == nil
}

// RestHistoryConfig holds per-instance overrides parsed from ExtraConfigJson.
type RestHistoryConfig struct {
	HistoryPath string
	ResultsPath string
	FieldMap    map[string]string
}

// ParseRestHistoryConfig is RestHistoryConfig.Parse.
func ParseRestHistoryConfig(extra *string, defHistory, defResults string, defFields map[string]string) (*RestHistoryConfig, error) {
	cfg := &RestHistoryConfig{HistoryPath: defHistory, ResultsPath: defResults, FieldMap: map[string]string{}}
	for k, v := range defFields {
		cfg.FieldMap[k] = v
	}
	if extra == nil || domain.IsNullOrWhiteSpace(*extra) {
		return cfg, nil
	}
	root, err := jsonx.ParseElement([]byte(*extra))
	if err != nil {
		return nil, err
	}
	if root.Kind != jsonx.KindObject {
		return nil, wrongKind("Object", root.Kind)
	}
	if hp, ok := tryGetProperty(root, "historyPath"); ok && hp.Kind == jsonx.KindString {
		s, err := getStringOf(hp)
		if err != nil {
			return nil, err
		}
		cfg.HistoryPath = s
	}
	if rp, ok := tryGetProperty(root, "resultsPath"); ok && rp.Kind == jsonx.KindString {
		s, err := getStringOf(rp)
		if err != nil {
			return nil, err
		}
		cfg.ResultsPath = s
	}
	if fm, ok := tryGetProperty(root, "fieldMap"); ok && fm.Kind == jsonx.KindObject {
		for _, m := range fm.Members {
			name, err := memberName(m)
			if err != nil {
				return nil, err
			}
			v := ""
			switch m.Value.Kind {
			case jsonx.KindString:
				s, err := getStringOf(m.Value)
				if err != nil {
					return nil, err
				}
				v = s
			case jsonx.KindNull:
			default:
				return nil, wrongKind("String", m.Value.Kind)
			}
			cfg.FieldMap[name] = v
		}
	}
	return cfg, nil
}

var kindNames = map[jsonx.Kind]string{
	jsonx.KindObject: "Object", jsonx.KindArray: "Array", jsonx.KindString: "String", jsonx.KindNumber: "Number",
	jsonx.KindTrue: "True", jsonx.KindFalse: "False", jsonx.KindNull: "Null", jsonx.KindUndefined: "Undefined",
}

// wrongKind is the InvalidOperationException JsonElement throws for an operation on the wrong kind.
func wrongKind(want string, got jsonx.Kind) error {
	return dotnet.InvalidOperation("The requested operation requires an element of type '" + want +
		"', but the target element has type '" + kindNames[got] + "'.")
}

// restHistorySource is what a REST-history adapter supplies to the shared fetch logic.
type restHistorySource interface {
	SourceType() domain.SourceType
	defaults() (history, results string, fields map[string]string)
	buildURL(conn *domain.SourceConnectionInfo, historyPath string) string
	applyAuth(req *request, conn *domain.SourceConnectionInfo) error
	pageURL(historyURL string, page int) string
	pageCount(root *jsonx.Element) *int
	resolveItemDetails(ctx context.Context, client httpDoer, conn *domain.SourceConnectionInfo, cfg *RestHistoryConfig, ids []string) (map[string]*HistoryItemDetails, error)
}

// restHistoryBase holds the overridable defaults.
type restHistoryBase struct{ http *HTTPClientFactory }

func (restHistoryBase) buildURL(conn *domain.SourceConnectionInfo, historyPath string) string {
	key := ""
	if conn.APIKey != nil {
		key = *conn.APIKey
	}
	return baseURL(conn) + strings.ReplaceAll(historyPath, "{apiKey}", dotnet.EscapeDataString(key))
}

func (restHistoryBase) applyAuth(*request, *domain.SourceConnectionInfo) error { return nil }
func (restHistoryBase) pageURL(historyURL string, _ int) string                { return historyURL }
func (restHistoryBase) pageCount(*jsonx.Element) *int                          { return nil }
func (restHistoryBase) resolveItemDetails(context.Context, httpDoer, *domain.SourceConnectionInfo, *RestHistoryConfig, []string) (map[string]*HistoryItemDetails, error) {
	return map[string]*HistoryItemDetails{}, nil
}

// maxPages is a hard stop for paged sources, so a server that misreports its page count can't loop forever.
const maxPages = 1000

func parseDate(text *string) *time.Time {
	if text == nil {
		return nil
	}
	if o, ok := dtparse.TryParseOffset(*text, dtparse.AssumeUniversal); ok {
		t := o.Time()
		return &t
	}
	return nil
}

func restConfig(src restHistorySource, conn *domain.SourceConnectionInfo) (*RestHistoryConfig, error) {
	h, r, f := src.defaults()
	return ParseRestHistoryConfig(conn.ExtraConfigJSON, h, r, f)
}

func restFetch(ctx context.Context, src restHistorySource, f *HTTPClientFactory, conn *domain.SourceConnectionInfo) (*domain.SourceFetchResult, error) {
	cfg, err := restConfig(src, conn)
	if err != nil {
		return nil, err
	}
	records, err := fetchHistory(ctx, src, f, conn, cfg)
	if err != nil {
		return nil, err
	}
	return &domain.SourceFetchResult{WatchHistory: records}, nil
}

func restTest(ctx context.Context, src restHistorySource, f *HTTPClientFactory, conn *domain.SourceConnectionInfo) domain.ConnectionTestResult {
	start := time.Now()
	cfg, err := restConfig(src, conn)
	if err != nil {
		return failed(start, err)
	}
	records, err := fetchHistory(ctx, src, f, conn, cfg)
	if err != nil {
		return failed(start, err)
	}
	return succeeded(start, "Connected ("+strconv.Itoa(len(records))+" history record(s) found).")
}

func fieldPtr(m map[string]string, key string) *string {
	if v, ok := m[key]; ok {
		return &v
	}
	return nil
}

func fetchHistory(ctx context.Context, src restHistorySource, f *HTTPClientFactory, conn *domain.SourceConnectionInfo, cfg *RestHistoryConfig) ([]domain.WatchHistoryRecord, error) {
	client := f.For(conn)
	historyURL := src.buildURL(conn, cfg.HistoryPath)

	var items []*jsonx.Element
	for page := 1; page <= maxPages; page++ {
		root, err := func() (*jsonx.Element, error) {
			// Per request: TimeoutSeconds bounds one slow server response, not the whole download.
			cctx, cancel := timeoutCtx(ctx, conn.TimeoutSeconds)
			defer cancel()
			req, err := newRequest("GET", src.pageURL(historyURL, page))
			if err != nil {
				return nil, err
			}
			if err := src.applyAuth(req, conn); err != nil {
				return nil, err
			}
			resp, err := send(cctx, client, req)
			if err != nil {
				return nil, err
			}
			if err := resp.ensureSuccess(src.SourceType().String(), ""); err != nil {
				return nil, err
			}
			return parseDocument(resp.body)
		}()
		if err != nil {
			return nil, err
		}
		pageItems := 0
		if arr := resolvePath(root, cfg.ResultsPath); arr != nil && arr.Kind == jsonx.KindArray {
			items = append(items, arr.Items...)
			pageItems = len(arr.Items)
		}
		if pageItems == 0 {
			break
		}
		pages := src.pageCount(root)
		if pages == nil || page >= *pages {
			break
		}
	}

	keyField := fieldPtr(cfg.FieldMap, "externalKey")
	pathField := fieldPtr(cfg.FieldMap, "filePath")
	var ids []string
	seen := map[string]bool{}
	for _, it := range items {
		id, err := jpGetString(it, keyField)
		if err != nil {
			return nil, err
		}
		if id != nil && *id != "" && !seen[*id] {
			seen[*id] = true
			ids = append(ids, *id)
		}
	}
	details := map[string]*HistoryItemDetails{}
	if len(ids) > 0 {
		d, err := src.resolveItemDetails(ctx, client, conn, cfg, ids)
		if err != nil {
			return nil, err
		}
		details = d
	}

	out := make([]domain.WatchHistoryRecord, 0, len(items))
	for _, item := range items {
		r, err := historyRecord(src.SourceType(), conn, cfg, item, keyField, pathField, details)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// parseDocument is JsonDocument.ParseAsync over the raw body (a UTF-8 BOM is skipped).
func parseDocument(b []byte) (*jsonx.Element, error) {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		b = b[3:]
	}
	return jsonx.ParseElement(b)
}

func historyRecord(st domain.SourceType, conn *domain.SourceConnectionInfo, cfg *RestHistoryConfig, item *jsonx.Element,
	keyField, pathField *string, details map[string]*HistoryItemDetails) (domain.WatchHistoryRecord, error) {
	var r domain.WatchHistoryRecord
	var firstErr error
	try := func(err error) bool {
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return firstErr == nil
	}
	externalKey, err := jpGetString(item, keyField)
	if !try(err) {
		return r, firstErr
	}
	var det *HistoryItemDetails
	if externalKey != nil {
		det = details[*externalKey]
	}
	filePath, err := jpGetString(item, pathField)
	if !try(err) {
		return r, firstErr
	}
	if filePath == nil || *filePath == "" {
		filePath = nil
		if det != nil {
			filePath = det.Path
		}
	}
	text := func(key string) *string {
		s, err := jpGetString(item, fieldPtr(cfg.FieldMap, key))
		try(err)
		return s
	}
	number := func(key string) *float64 {
		v, err := jpGetDouble(item, fieldPtr(cfg.FieldMap, key))
		try(err)
		return v
	}
	whole := func(key string) *int {
		if n := number(key); n != nil {
			v := dotnet.SaturatingInt32(dotnet.RoundToEven(*n))
			return &v
		}
		return nil
	}
	var rowGenres *string
	if g := cfg.FieldMap["genres"]; g != "" {
		el, err := findElement(item, g)
		if !try(err) {
			return r, firstErr
		}
		rowGenres, err = toCommaList(el)
		if !try(err) {
			return r, firstErr
		}
	}
	r.InstanceID, r.InstanceName, r.SourceType = conn.InstanceID, conn.InstanceName, st
	r.ExternalKey = externalKey
	r.MediaTitle = text("title")
	// Each "details ?? row" pair evaluates the row side only when the details value is null.
	pickS := func(d *string, key string) *string {
		if d != nil || firstErr != nil {
			return d
		}
		return text(key)
	}
	pickF := func(d *float64, key string) *float64 {
		if d != nil || firstErr != nil {
			return d
		}
		return number(key)
	}
	pickI := func(d *int, key string) *int {
		if d != nil || firstErr != nil {
			return d
		}
		return whole(key)
	}
	if det == nil {
		det = &HistoryItemDetails{}
	}
	r.MediaType = pickS(det.MediaType, "mediaType")
	r.Genres = det.Genres
	if r.Genres == nil {
		r.Genres = rowGenres
	}
	r.TimesPlayed = det.TimesPlayed
	r.CommunityRating = pickF(det.CommunityRating, "communityRating")
	r.CriticRating = pickF(det.CriticRating, "criticRating")
	r.OfficialRating = pickS(det.OfficialRating, "officialRating")
	r.ProductionYear = pickI(det.ProductionYear, "productionYear")
	r.Overview = pickS(det.Overview, "overview")
	r.SortName = pickS(det.SortName, "sortName")
	r.OriginalTitle = pickS(det.OriginalTitle, "originalTitle")
	r.SeriesName = pickS(det.SeriesName, "seriesName")
	r.SeasonNumber = pickI(det.SeasonNumber, "seasonNumber")
	r.EpisodeNumber = pickI(det.EpisodeNumber, "episodeNumber")
	r.RuntimeMinutes = pickF(det.RuntimeMinutes, "runtimeMinutes")
	r.PremiereDate = det.PremiereDate
	if r.PremiereDate == nil && firstErr == nil {
		r.PremiereDate = parseDate(text("premiereDate"))
	}
	r.Studios = pickS(det.Studios, "studios")
	r.FilePath = filePath
	if firstErr == nil {
		r.UserName = text("user")
	}
	if firstErr == nil {
		w, err := jpGetUnixSeconds(item, fieldPtr(cfg.FieldMap, "watchedAt"))
		try(err)
		r.WatchedAt = w
	}
	if firstErr == nil {
		r.PercentComplete = number("percent")
	}
	return r, firstErr
}

// ---- Tautulli ----

// TautulliAdapter reads Tautulli's documented /api/v2 (cmd=get_history).
type TautulliAdapter struct{ restHistoryBase }

func NewTautulliAdapter(f *HTTPClientFactory) *TautulliAdapter {
	return &TautulliAdapter{restHistoryBase{http: f}}
}

func (a *TautulliAdapter) SourceType() domain.SourceType { return domain.Tautulli }

func (a *TautulliAdapter) defaults() (string, string, map[string]string) {
	return "/api/v2?apikey={apiKey}&cmd=get_history&length=1000", "response.data.data", map[string]string{
		"title":          "full_title",
		"filePath":       "file",
		"externalKey":    "rating_key",
		"mediaType":      "media_type",
		"user":           "friendly_name",
		"watchedAt":      "date",
		"percent":        "percent_complete",
		"productionYear": "year",
		"originalTitle":  "original_title",
		"seriesName":     "grandparent_title",
		"seasonNumber":   "parent_media_index",
		"episodeNumber":  "media_index",
		"premiereDate":   "originally_available_at",
	}
}

func (a *TautulliAdapter) Fetch(ctx context.Context, c *domain.SourceConnectionInfo) (*domain.SourceFetchResult, error) {
	return restFetch(ctx, a, a.http, c)
}

func (a *TautulliAdapter) TestConnection(ctx context.Context, c *domain.SourceConnectionInfo) domain.ConnectionTestResult {
	return restTest(ctx, a, a.http, c)
}

// ---- Jellyglance ----

// JellyglanceAdapter's defaults are a starting point only; ExtraConfigJson can override them.
type JellyglanceAdapter struct{ restHistoryBase }

func NewJellyglanceAdapter(f *HTTPClientFactory) *JellyglanceAdapter {
	return &JellyglanceAdapter{restHistoryBase{http: f}}
}

func (a *JellyglanceAdapter) SourceType() domain.SourceType { return domain.Jellyglance }

func (a *JellyglanceAdapter) defaults() (string, string, map[string]string) {
	return "/api/history", "", map[string]string{
		"title":          "title",
		"filePath":       "path",
		"user":           "user",
		"watchedAt":      "watchedAt",
		"percent":        "percent",
		"genres":         "genres",
		"officialRating": "officialRating",
		"productionYear": "productionYear",
		"overview":       "overview",
	}
}

func (a *JellyglanceAdapter) applyAuth(req *request, conn *domain.SourceConnectionInfo) error {
	if !domain.IsNullOrEmptyP(conn.APIKey) {
		return req.add("X-Api-Key", *conn.APIKey)
	}
	return nil
}

func (a *JellyglanceAdapter) Fetch(ctx context.Context, c *domain.SourceConnectionInfo) (*domain.SourceFetchResult, error) {
	return restFetch(ctx, a, a.http, c)
}

func (a *JellyglanceAdapter) TestConnection(ctx context.Context, c *domain.SourceConnectionInfo) domain.ConnectionTestResult {
	return restTest(ctx, a, a.http, c)
}

// ---- Jellystat ----

const (
	itemDetailsPath        = "/api/getItemDetails"
	itemDetailsParallelism = 4
	itemDetailsTTL         = time.Hour // times_played keeps growing, so an hour, not a day
)

type itemDetailsKey struct {
	instanceID int
	itemID     string
}

type cachedDetails struct {
	details   *HistoryItemDetails
	fetchedAt time.Time
}

// JellystatAdapter: paged history, plus a cached per-item getItemDetails lookup for the path,
// type, genres and play count the history rows don't carry.
type JellystatAdapter struct {
	restHistoryBase
	mu    sync.Mutex
	cache map[itemDetailsKey]cachedDetails
}

func NewJellystatAdapter(f *HTTPClientFactory) *JellystatAdapter {
	return &JellystatAdapter{restHistoryBase: restHistoryBase{http: f}, cache: map[itemDetailsKey]cachedDetails{}}
}

func (a *JellystatAdapter) SourceType() domain.SourceType { return domain.Jellystat }

func (a *JellystatAdapter) defaults() (string, string, map[string]string) {
	return "/api/getHistory?size=500", "results", map[string]string{
		"title":               "NowPlayingItemName",
		"filePath":            "FullPath",
		"externalKey":         "EpisodeId|NowPlayingItemId",
		"user":                "UserName",
		"watchedAt":           "ActivityDateInserted",
		"percent":             "PercentComplete",
		"seriesName":          "SeriesName",
		"itemPath":            "Path",
		"itemType":            "Type",
		"itemGenres":          "Genres",
		"itemTimesPlayed":     "times_played",
		"itemCommunityRating": "CommunityRating",
		"itemCriticRating":    "CriticRating",
		"itemOfficialRating":  "OfficialRating",
		"itemProductionYear":  "ProductionYear",
		"itemOverview":        "Overview",
		"itemSortName":        "SortName",
		"itemOriginalTitle":   "OriginalTitle",
		"itemSeriesName":      "SeriesName",
		"itemSeasonNumber":    "ParentIndexNumber",
		"itemEpisodeNumber":   "IndexNumber",
		"itemRunTimeTicks":    "RunTimeTicks",
		"itemPremiereDate":    "PremiereDate",
		"itemStudios":         "Studios",
	}
}

func (a *JellystatAdapter) applyAuth(req *request, conn *domain.SourceConnectionInfo) error {
	if !domain.IsNullOrEmptyP(conn.APIKey) {
		return req.add("x-api-token", *conn.APIKey)
	}
	return nil
}

func (a *JellystatAdapter) pageURL(historyURL string, page int) string {
	sep := "?"
	if strings.Contains(historyURL, "?") {
		sep = "&"
	}
	return historyURL + sep + "page=" + strconv.Itoa(page)
}

func (a *JellystatAdapter) pageCount(root *jsonx.Element) *int {
	if root.Kind != jsonx.KindObject {
		return nil
	}
	p, ok := tryGetProperty(root, "pages")
	if !ok || p.Kind != jsonx.KindNumber {
		return nil
	}
	v, ok := jsonx.ParseIntToken(p.Raw, 32)
	if !ok {
		return nil
	}
	n := int(v)
	return &n
}

func (a *JellystatAdapter) Fetch(ctx context.Context, c *domain.SourceConnectionInfo) (*domain.SourceFetchResult, error) {
	return restFetch(ctx, a, a.http, c)
}

func (a *JellystatAdapter) TestConnection(ctx context.Context, c *domain.SourceConnectionInfo) domain.ConnectionTestResult {
	return restTest(ctx, a, a.http, c)
}

func (a *JellystatAdapter) resolveItemDetails(ctx context.Context, client httpDoer, conn *domain.SourceConnectionInfo, cfg *RestHistoryConfig, ids []string) (map[string]*HistoryItemDetails, error) {
	field := func(key, fallback string) string {
		if f := cfg.FieldMap[key]; f != "" {
			return f
		}
		return fallback
	}
	pathField := field("itemPath", "Path")
	typeField := field("itemType", "Type")
	genresField := field("itemGenres", "Genres")
	timesPlayedField := field("itemTimesPlayed", "times_played")

	resolved := map[string]*HistoryItemDetails{}
	var resMu sync.Mutex
	now := dotnet.UtcNow()
	var toFetch []string
	a.mu.Lock()
	for _, id := range ids {
		if c, ok := a.cache[itemDetailsKey{conn.InstanceID, id}]; ok && now.Sub(c.fetchedAt) < itemDetailsTTL {
			resolved[id] = c.details
		} else {
			toFetch = append(toFetch, id)
		}
	}
	a.mu.Unlock()

	url := baseURL(conn) + itemDetailsPath
	pctx, cancelAll := context.WithCancel(ctx)
	defer cancelAll()
	work := make(chan string)
	var wg sync.WaitGroup
	var firstErr error
	var errMu sync.Mutex
	fail := func(err error) {
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
			cancelAll()
		}
		errMu.Unlock()
	}
	for w := 0; w < itemDetailsParallelism; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range work {
				det, err := a.fetchDetails(pctx, client, conn, url, id, cfg, pathField, typeField, genresField, timesPlayedField, field)
				if err != nil {
					// HttpRequestException, JsonException and a timeout of this request leave the
					// item without details; anything else fails the fetch.
					if dotnet.IsA(err, "HttpRequestException") || dotnet.IsA(err, "JsonException") ||
						(dotnet.IsA(err, "OperationCanceledException") && pctx.Err() == nil) {
						continue
					}
					if !(dotnet.IsA(err, "OperationCanceledException") && pctx.Err() != nil && ctx.Err() == nil) {
						fail(err)
					}
					continue
				}
				if det != nil && !det.empty() {
					resMu.Lock()
					resolved[id] = det
					resMu.Unlock()
					a.mu.Lock()
					a.cache[itemDetailsKey{conn.InstanceID, id}] = cachedDetails{det, dotnet.UtcNow()}
					a.mu.Unlock()
				}
			}
		}()
	}
feed:
	for _, id := range toFetch {
		select {
		case work <- id:
		case <-pctx.Done():
			break feed
		}
	}
	close(work)
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if ctx.Err() != nil {
		return nil, &dotnet.Exception{Type: "OperationCanceledException", Message: dotnet.OperationCanceledMsg}
	}
	return resolved, nil
}

func (a *JellystatAdapter) fetchDetails(ctx context.Context, client httpDoer, conn *domain.SourceConnectionInfo, url, id string,
	cfg *RestHistoryConfig, pathField, typeField, genresField, timesPlayedField string, field func(string, string) string) (*HistoryItemDetails, error) {
	cctx, cancel := timeoutCtx(ctx, conn.TimeoutSeconds)
	defer cancel()
	req, err := newRequest("POST", url)
	if err != nil {
		return nil, err
	}
	// A dictionary, not an anonymous object: Jellystat reads req.body.Id (capital I).
	w := jsonx.NewWriter(false)
	w.StartObject()
	w.Key("Id")
	w.Str(id)
	w.EndObject()
	req.jsonBody([]byte(w.String()))
	if err := a.applyAuth(req, conn); err != nil {
		return nil, err
	}
	resp, err := send(cctx, client, req)
	if err != nil {
		return nil, err
	}
	if !resp.success() {
		return nil, nil
	}
	root, err := parseDocument(resp.body)
	if err != nil {
		return nil, err
	}
	var firstErr error
	keep := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	str := func(name string) *string {
		if firstErr != nil {
			return nil
		}
		s, err := findString(root, name)
		keep(err)
		return s
	}
	elem := func(name string) *jsonx.Element {
		if firstErr != nil {
			return nil
		}
		e, err := findElement(root, name)
		keep(err)
		return e
	}
	num := func(e *jsonx.Element) *float64 {
		if firstErr != nil {
			return nil
		}
		v, err := toDouble(e)
		keep(err)
		return v
	}
	list := func(e *jsonx.Element) *string {
		if firstErr != nil {
			return nil
		}
		v, err := toCommaList(e)
		keep(err)
		return v
	}
	text := func(key, fallback string) *string { return str(field(key, fallback)) }
	number := func(key, fallback string) *float64 { return num(elem(field(key, fallback))) }
	whole := func(key, fallback string) *int {
		if n := number(key, fallback); n != nil {
			v := dotnet.SaturatingInt32(dotnet.RoundToEven(*n))
			return &v
		}
		return nil
	}
	det := &HistoryItemDetails{}
	det.Path = str(pathField)
	det.MediaType = str(typeField)
	det.Genres = list(elem(genresField))
	if n := num(elem(timesPlayedField)); n != nil {
		v := dotnet.SaturatingInt64(dotnet.RoundToEven(*n))
		det.TimesPlayed = &v
	}
	det.CommunityRating = number("itemCommunityRating", "CommunityRating")
	det.CriticRating = number("itemCriticRating", "CriticRating")
	det.OfficialRating = text("itemOfficialRating", "OfficialRating")
	det.ProductionYear = whole("itemProductionYear", "ProductionYear")
	det.Overview = text("itemOverview", "Overview")
	det.SortName = text("itemSortName", "SortName")
	det.OriginalTitle = text("itemOriginalTitle", "OriginalTitle")
	det.SeriesName = text("itemSeriesName", "SeriesName")
	det.SeasonNumber = whole("itemSeasonNumber", "ParentIndexNumber")
	det.EpisodeNumber = whole("itemEpisodeNumber", "IndexNumber")
	if rt := number("itemRunTimeTicks", "RunTimeTicks"); rt != nil {
		v := *rt / ticksPerMinute
		det.RuntimeMinutes = &v
	}
	det.PremiereDate = parseDate(text("itemPremiereDate", "PremiereDate"))
	det.Studios = list(elem(field("itemStudios", "Studios")))
	if firstErr != nil {
		return nil, firstErr
	}
	return det, nil
}

var _ = errors.New
