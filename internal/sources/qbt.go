package sources

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/jsonx"
	"github.com/jgarza9788/torrentruler/internal/logx"
)

// QbtAdapter talks to the qBittorrent WebUI API: it is the qBittorrent source adapter, the
// torrent-files provider, and the action client.
type QbtAdapter struct {
	http *HTTPClientFactory
	log  *logx.Logger
}

func NewQbtAdapter(f *HTTPClientFactory) *QbtAdapter {
	return &QbtAdapter{http: f, log: logx.Get("TorrentRuler.Sources.Adapters.QbtAdapter")}
}

func (a *QbtAdapter) SourceType() domain.SourceType { return domain.Qbittorrent }

func baseURL(c *domain.SourceConnectionInfo) string { return strings.TrimRight(c.BaseURL, "/") }

func (a *QbtAdapter) TestConnection(ctx context.Context, conn *domain.SourceConnectionInfo) domain.ConnectionTestResult {
	start := time.Now()
	a.log.Info("Testing qBittorrent connection to {Url} ({Instance})", conn.BaseURL, conn.InstanceName)
	version, err := func() (string, error) {
		client := a.http.For(conn)
		cctx, cancel := timeoutCtx(ctx, conn.TimeoutSeconds)
		defer cancel()
		sid, err := a.login(cctx, client, conn)
		if err != nil {
			return "", err
		}
		req, err := newRequest("GET", baseURL(conn)+"/api/v2/app/version")
		if err != nil {
			return "", err
		}
		if sid != nil {
			if err := req.addCookie(*sid); err != nil {
				return "", err
			}
		}
		resp, err := send(cctx, client, req)
		if err != nil {
			return "", err
		}
		if err := resp.ensureSuccessStatusCode(); err != nil {
			return "", err
		}
		s, err := resp.readString()
		if err != nil {
			return "", err
		}
		return domain.Trim(s), nil
	}()
	if err != nil {
		a.log.Warn(err, "qBittorrent connection test failed for {Instance} ({Url})", conn.InstanceName, conn.BaseURL)
		msg := err.Error()
		if dotnet.IsA(err, "HttpRequestException") {
			msg = "Could not reach qBittorrent at " + conn.BaseURL + ": " + msg
		}
		return domain.ConnectionTestResult{Success: false, Message: &msg, Duration: time.Since(start)}
	}
	a.log.Info("qBittorrent connection OK: {Instance} is {Version}", conn.InstanceName, version)
	msg := "Connected (qBittorrent " + version + ")."
	return domain.ConnectionTestResult{Success: true, Message: &msg, Duration: time.Since(start)}
}

func (a *QbtAdapter) Fetch(ctx context.Context, conn *domain.SourceConnectionInfo) (*domain.SourceFetchResult, error) {
	client := a.http.For(conn)
	cctx, cancel := timeoutCtx(ctx, conn.TimeoutSeconds)
	defer cancel()
	sid, err := a.login(cctx, client, conn)
	if err != nil {
		return nil, err
	}
	torrents, err := qbtGetTorrents(cctx, client, conn, "/api/v2/torrents/info", sid)
	if err != nil {
		return nil, err
	}
	records := make([]domain.TorrentRecord, 0, len(torrents))
	for _, t := range torrents {
		if t == nil {
			return nil, dotnet.NullReference()
		}
		r := domain.TorrentRecord{
			InstanceID:               conn.InstanceID,
			InstanceName:             conn.InstanceName,
			Hash:                     t.Hash,
			Name:                     t.Name,
			Category:                 nullIfEmpty(t.Category),
			Tags:                     splitTags(t.Tags),
			SavePath:                 t.SavePath,
			ContentPath:              t.ContentPath,
			SizeBytes:                t.Size,
			Progress:                 t.Progress,
			State:                    t.State,
			DownloadedBytes:          t.Downloaded,
			UploadedBytes:            t.Uploaded,
			Ratio:                    t.Ratio,
			UploadLimitBytesPerSec:   t.UpLimit,
			DownloadLimitBytesPerSec: t.DlLimit,
			Tracker:                  nullIfEmpty(t.Tracker),
			TotalSizeBytes:           t.TotalSize,
			AmountLeftBytes:          t.AmountLeft,
			CompletedBytes:           t.Completed,
			DownloadSpeedBytesPerSec: t.DlSpeed,
			UploadSpeedBytesPerSec:   t.UpSpeed,
			EtaSeconds:               t.Eta,
			SeedingTimeSeconds:       t.SeedingTime,
			ActiveTimeSeconds:        t.TimeActive,
			ConnectedSeeds:           t.NumSeeds,
			TotalSeeds:               t.NumComplete,
			ConnectedLeechers:        t.NumLeechs,
			TotalLeechers:            t.NumIncomplete,
			Availability:             t.Availability,
			AutoTmmEnabled:           t.AutoTmm,
			RatioLimit:               t.RatioLimit,
			SeedingTimeLimitMinutes:  t.SeedingTimeLimit,
		}
		for _, f := range []struct {
			v   int64
			dst **time.Time
		}{{t.AddedOn, &r.AddedOn}, {t.CompletionOn, &r.CompletionOn}, {t.LastActivity, &r.LastActivityOn}, {t.SeenComplete, &r.SeenCompleteOn}} {
			if f.v > 0 {
				tm, err := dotnet.FromUnixTimeSeconds(f.v)
				if err != nil {
					return nil, err
				}
				*f.dst = &tm
			}
		}
		records = append(records, r)
	}
	return &domain.SourceFetchResult{Torrents: records}, nil
}

func nullIfEmpty(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

// splitTags is Split(',', TrimEntries | RemoveEmptyEntries) of a non-blank tags string.
func splitTags(tags *string) []string {
	out := []string{}
	if tags == nil || domain.IsNullOrWhiteSpace(*tags) {
		return out
	}
	for _, t := range strings.Split(*tags, ",") {
		if t = domain.Trim(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// GetFiles fetches one torrent's file list (IQbtTorrentFilesProvider).
func (a *QbtAdapter) GetFiles(ctx context.Context, conn *domain.SourceConnectionInfo, hash string) ([]domain.TorrentFileRecord, error) {
	client := a.http.For(conn)
	cctx, cancel := timeoutCtx(ctx, conn.TimeoutSeconds)
	defer cancel()
	sid, err := a.login(cctx, client, conn)
	if err != nil {
		return nil, err
	}
	data, err := qbtGet(cctx, client, conn, "/api/v2/torrents/files?hash="+dotnet.EscapeDataString(hash), sid)
	if err != nil {
		return nil, err
	}
	const fileType = adaptersNS + "QbtAdapter+QbtTorrentFileDto"
	var files []*qbtFileDto
	err = decodeRoot(data, func(d *jsonx.Dec) error {
		var err error
		files, err = readList(d, fileType, func(d *jsonx.Dec) (*qbtFileDto, error) {
			f := &qbtFileDto{Name: domain.Ptr("")}
			isNull, err := readObject(d, fileType, []prop{
				{"name", strField(&f.Name)},
				{"size", int64Field(&f.Size)},
				{"progress", doubleField(&f.Progress)},
			})
			if isNull {
				return nil, err
			}
			return f, err
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.TorrentFileRecord, 0, len(files))
	for _, f := range files {
		if f == nil {
			return nil, dotnet.NullReference()
		}
		out = append(out, domain.TorrentFileRecord{TorrentHash: hash, FilePath: f.Name, SizeBytes: f.Size, Progress: f.Progress})
	}
	return out, nil
}

// GetCurrentState reads the live state of the given torrents, keyed by hash.
func (a *QbtAdapter) GetCurrentState(ctx context.Context, conn *domain.SourceConnectionInfo, hashes []string) (map[string]*domain.QbtTorrentState, error) {
	client := a.http.For(conn)
	cctx, cancel := timeoutCtx(ctx, conn.TimeoutSeconds)
	defer cancel()
	sid, err := a.login(cctx, client, conn)
	if err != nil {
		return nil, err
	}
	torrents, err := qbtGetTorrents(cctx, client, conn, "/api/v2/torrents/info?hashes="+dotnet.EscapeDataString(strings.Join(hashes, "|")), sid)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*domain.QbtTorrentState, len(torrents))
	for _, t := range torrents {
		if t == nil {
			return nil, dotnet.NullReference()
		}
		if t.Hash == nil {
			return nil, dotnet.ArgumentNull("key")
		}
		if _, dup := out[*t.Hash]; dup {
			return nil, dotnet.NewException("ArgumentException", "An item with the same key has already been added. Key: "+*t.Hash)
		}
		var tags []string
		if t.Tags != nil && !domain.IsNullOrWhiteSpace(*t.Tags) {
			for _, tag := range splitTags(t.Tags) {
				dup := false
				for _, have := range tags {
					if domain.EqualsIgnoreCase(have, tag) {
						dup = true
						break
					}
				}
				if !dup {
					tags = append(tags, tag)
				}
			}
		}
		if tags == nil {
			tags = []string{}
		}
		out[*t.Hash] = &domain.QbtTorrentState{
			Hash: *t.Hash, Name: t.Name, Tags: tags, Category: nullIfEmpty(t.Category), SavePath: t.SavePath,
			UploadLimitBytesPerSec: t.UpLimit, DownloadLimitBytesPerSec: t.DlLimit, State: t.State,
		}
	}
	return out, nil
}

func (a *QbtAdapter) AddTags(ctx context.Context, conn *domain.SourceConnectionInfo, hashes, tags []string) error {
	return a.postForm(ctx, conn, "/api/v2/torrents/addTags", [][2]string{{"hashes", strings.Join(hashes, "|")}, {"tags", strings.Join(tags, ",")}})
}

func (a *QbtAdapter) RemoveTags(ctx context.Context, conn *domain.SourceConnectionInfo, hashes, tags []string) error {
	return a.postForm(ctx, conn, "/api/v2/torrents/removeTags", [][2]string{{"hashes", strings.Join(hashes, "|")}, {"tags", strings.Join(tags, ",")}})
}

func (a *QbtAdapter) SetCategory(ctx context.Context, conn *domain.SourceConnectionInfo, hashes []string, category string) error {
	joined := strings.Join(hashes, "|")
	if err := a.postForm(ctx, conn, "/api/v2/torrents/setCategory", [][2]string{{"hashes", joined}, {"category", category}}); err != nil {
		return err
	}
	// Re-enable Automatic Torrent Management so qBittorrent relocates the torrents to the
	// category's configured save path (the mirror of SetLocation, which turns it off).
	return a.postForm(ctx, conn, "/api/v2/torrents/setAutoManagement", [][2]string{{"hashes", joined}, {"enable", "true"}})
}

func (a *QbtAdapter) SetLocation(ctx context.Context, conn *domain.SourceConnectionInfo, hashes []string, location *string) error {
	joined := strings.Join(hashes, "|")
	if err := a.postForm(ctx, conn, "/api/v2/torrents/setAutoManagement", [][2]string{{"hashes", joined}, {"enable", "false"}}); err != nil {
		return err
	}
	if location == nil {
		return dotnet.NullReference() // location.Trim()
	}
	return a.postForm(ctx, conn, "/api/v2/torrents/setLocation", [][2]string{{"hashes", joined}, {"location", domain.Trim(*location)}})
}

func (a *QbtAdapter) SetUploadLimit(ctx context.Context, conn *domain.SourceConnectionInfo, hashes []string, bytesPerSec int64) error {
	return a.postForm(ctx, conn, "/api/v2/torrents/setUploadLimit", [][2]string{{"hashes", strings.Join(hashes, "|")}, {"limit", strconv.FormatInt(bytesPerSec, 10)}})
}

func (a *QbtAdapter) SetDownloadLimit(ctx context.Context, conn *domain.SourceConnectionInfo, hashes []string, bytesPerSec int64) error {
	return a.postForm(ctx, conn, "/api/v2/torrents/setDownloadLimit", [][2]string{{"hashes", strings.Join(hashes, "|")}, {"limit", strconv.FormatInt(bytesPerSec, 10)}})
}

// StartTorrents / StopTorrents use qBittorrent 5's /start and /stop endpoints.
func (a *QbtAdapter) StartTorrents(ctx context.Context, conn *domain.SourceConnectionInfo, hashes []string) error {
	return a.postForm(ctx, conn, "/api/v2/torrents/start", [][2]string{{"hashes", strings.Join(hashes, "|")}})
}

func (a *QbtAdapter) StopTorrents(ctx context.Context, conn *domain.SourceConnectionInfo, hashes []string) error {
	return a.postForm(ctx, conn, "/api/v2/torrents/stop", [][2]string{{"hashes", strings.Join(hashes, "|")}})
}

// ExportTorrent downloads one torrent's .torrent file.
func (a *QbtAdapter) ExportTorrent(ctx context.Context, conn *domain.SourceConnectionInfo, hash string) ([]byte, error) {
	client := a.http.For(conn)
	cctx, cancel := timeoutCtx(ctx, conn.TimeoutSeconds)
	defer cancel()
	sid, err := a.login(cctx, client, conn)
	if err != nil {
		return nil, err
	}
	req, err := newRequest("GET", baseURL(conn)+"/api/v2/torrents/export?hash="+dotnet.EscapeDataString(hash))
	if err != nil {
		return nil, err
	}
	if sid != nil {
		if err := req.addCookie(*sid); err != nil {
			return nil, err
		}
	}
	resp, err := send(cctx, client, req)
	if err != nil {
		return nil, err
	}
	hint := ""
	if resp.status == 404 {
		hint = " Torrent '" + hash + "' is not present on this instance."
	}
	if err := resp.ensureSuccess("qBittorrent (/api/v2/torrents/export)", hint); err != nil {
		return nil, err
	}
	return resp.body, nil
}

func (a *QbtAdapter) postForm(ctx context.Context, conn *domain.SourceConnectionInfo, path string, form [][2]string) error {
	client := a.http.For(conn)
	cctx, cancel := timeoutCtx(ctx, conn.TimeoutSeconds)
	defer cancel()
	sid, err := a.login(cctx, client, conn)
	if err != nil {
		return err
	}
	req, err := newRequest("POST", baseURL(conn)+path)
	if err != nil {
		return err
	}
	req.form(form)
	if sid != nil {
		if err := req.addCookie(*sid); err != nil {
			return err
		}
	}
	resp, err := send(cctx, client, req)
	if err != nil {
		return err
	}
	return resp.ensureSuccess("qBittorrent ("+path+")", actionFailureHint(path, resp.status, form))
}

func formValue(form [][2]string, key string) string {
	for _, p := range form {
		if p[0] == key {
			return p[1]
		}
	}
	return ""
}

// actionFailureHint translates qBittorrent's per-endpoint status codes.
func actionFailureHint(path string, status int, form [][2]string) string {
	location := formValue(form, "location")
	category := formValue(form, "category")
	switch {
	case path == "/api/v2/torrents/setLocation" && status == 400:
		return " The destination path was empty."
	case path == "/api/v2/torrents/setLocation" && status == 403:
		return " qBittorrent has no write access to '" + location + "'."
	case path == "/api/v2/torrents/setLocation" && status == 409:
		return " qBittorrent could not create the save directory '" + location + "'. That path is resolved by " +
			"qBittorrent itself, not by torrentruler, so it must exist -- or be creatable -- from inside the " +
			"qBittorrent container/host, with its parent directory writable by the user qBittorrent runs as. " +
			"Path-mapping rules are only used to correlate the snapshot and are NOT applied to move destinations."
	case path == "/api/v2/torrents/setCategory" && status == 409:
		return " The category '" + category + "' does not exist in qBittorrent (categories must be created there first)."
	}
	return ""
}

// login returns the session cookie ("name=value") to attach to later requests, or nil when
// no credentials are configured.
func (a *QbtAdapter) login(ctx context.Context, client httpDoer, conn *domain.SourceConnectionInfo) (*string, error) {
	if domain.IsNullOrEmptyP(conn.Username) {
		return nil, nil
	}
	req, err := newRequest("POST", baseURL(conn)+"/api/v2/auth/login")
	if err != nil {
		return nil, err
	}
	pw := ""
	if conn.Password != nil {
		pw = *conn.Password
	}
	req.form([][2]string{{"username", *conn.Username}, {"password", pw}})
	resp, err := send(ctx, client, req)
	if err != nil {
		return nil, err
	}
	body := ""
	if s, err := resp.readString(); err == nil {
		body = truncUTF16(domain.Trim(s), 512)
	}
	if !resp.success() {
		a.log.Warn(nil, "qBittorrent auth returned HTTP {Status} {Reason} for {Instance} ({Url}). Body: {Body}",
			resp.status, statusName(resp.status), conn.InstanceName, conn.BaseURL, body)
		hint := ""
		if resp.status == 401 || resp.status == 403 {
			hint = " Check the username/password; qBittorrent also temporarily bans an IP after repeated failures -- see its Tools -> Log."
		}
		detail := ""
		if body != "" && !domain.EqualsIgnoreCase(body, statusName(resp.status)) {
			detail = " " + body
		}
		return nil, dotnet.InvalidOperation("qBittorrent auth returned HTTP " + strconv.Itoa(resp.status) + " " + statusName(resp.status) + "." + detail + hint)
	}
	if domain.EqualsIgnoreCase(body, "Fails.") {
		a.log.Warn(nil, "qBittorrent rejected the login for {Instance} ({Url}); response body: {Body}", conn.InstanceName, conn.BaseURL, body)
		return nil, dotnet.InvalidOperation("qBittorrent rejected the login (response: \"Fails.\"). Verify the username/password; " +
			"qBittorrent also temporarily bans an IP after repeated failures -- check its Tools -> Log.")
	}
	for _, cookie := range resp.header.Values("Set-Cookie") {
		pair := cookie
		if i := strings.IndexByte(pair, ';'); i >= 0 {
			pair = pair[:i]
		}
		pair = domain.Trim(pair)
		name := pair
		if i := strings.IndexByte(name, '='); i >= 0 {
			name = name[:i]
		}
		if domain.ContainsIgnoreCase(name, "SID") {
			return &pair, nil
		}
	}
	return nil, dotnet.InvalidOperation("qBittorrent login succeeded but no session cookie was returned.")
}

func qbtGet(ctx context.Context, client httpDoer, conn *domain.SourceConnectionInfo, path string, sid *string) ([]byte, error) {
	req, err := newRequest("GET", baseURL(conn)+path)
	if err != nil {
		return nil, err
	}
	if sid != nil {
		if err := req.addCookie(*sid); err != nil {
			return nil, err
		}
	}
	resp, err := send(ctx, client, req)
	if err != nil {
		return nil, err
	}
	if err := resp.ensureSuccessStatusCode(); err != nil {
		return nil, err
	}
	return resp.jsonBytes()
}

type qbtTorrentDto struct {
	Hash, Name, Category, Tags, SavePath, ContentPath, State, Tracker    *string
	Size, Downloaded, Uploaded, AddedOn, CompletionOn, UpLimit, DlLimit  int64
	TotalSize, AmountLeft, Completed, DlSpeed, UpSpeed, Eta, SeedingTime int64
	TimeActive, NumSeeds, NumComplete, NumLeechs, NumIncomplete          int64
	SeedingTimeLimit, LastActivity, SeenComplete                         int64
	Progress, Ratio, Availability, RatioLimit                            float64
	AutoTmm                                                              bool
}

type qbtFileDto struct {
	Name     *string
	Size     int64
	Progress float64
}

func qbtGetTorrents(ctx context.Context, client httpDoer, conn *domain.SourceConnectionInfo, path string, sid *string) ([]*qbtTorrentDto, error) {
	data, err := qbtGet(ctx, client, conn, path, sid)
	if err != nil {
		return nil, err
	}
	const typ = adaptersNS + "QbtAdapter+QbtTorrentDto"
	var out []*qbtTorrentDto
	err = decodeRoot(data, func(d *jsonx.Dec) error {
		var err error
		out, err = readList(d, typ, func(d *jsonx.Dec) (*qbtTorrentDto, error) {
			t := &qbtTorrentDto{Hash: domain.Ptr(""), Name: domain.Ptr("")}
			isNull, err := readObject(d, typ, []prop{
				{"hash", strField(&t.Hash)},
				{"name", strField(&t.Name)},
				{"category", strField(&t.Category)},
				{"tags", strField(&t.Tags)},
				{"save_path", strField(&t.SavePath)},
				{"content_path", strField(&t.ContentPath)},
				{"size", int64Field(&t.Size)},
				{"progress", doubleField(&t.Progress)},
				{"state", strField(&t.State)},
				{"downloaded", int64Field(&t.Downloaded)},
				{"uploaded", int64Field(&t.Uploaded)},
				{"ratio", doubleField(&t.Ratio)},
				{"added_on", int64Field(&t.AddedOn)},
				{"completion_on", int64Field(&t.CompletionOn)},
				{"up_limit", int64Field(&t.UpLimit)},
				{"dl_limit", int64Field(&t.DlLimit)},
				{"tracker", strField(&t.Tracker)},
				{"total_size", int64Field(&t.TotalSize)},
				{"amount_left", int64Field(&t.AmountLeft)},
				{"completed", int64Field(&t.Completed)},
				{"dlspeed", int64Field(&t.DlSpeed)},
				{"upspeed", int64Field(&t.UpSpeed)},
				{"eta", int64Field(&t.Eta)},
				{"seeding_time", int64Field(&t.SeedingTime)},
				{"time_active", int64Field(&t.TimeActive)},
				{"num_seeds", int64Field(&t.NumSeeds)},
				{"num_complete", int64Field(&t.NumComplete)},
				{"num_leechs", int64Field(&t.NumLeechs)},
				{"num_incomplete", int64Field(&t.NumIncomplete)},
				{"availability", doubleField(&t.Availability)},
				{"auto_tmm", boolField(&t.AutoTmm)},
				{"ratio_limit", doubleField(&t.RatioLimit)},
				{"seeding_time_limit", int64Field(&t.SeedingTimeLimit)},
				{"last_activity", int64Field(&t.LastActivity)},
				{"seen_complete", int64Field(&t.SeenComplete)},
			})
			if isNull {
				return nil, err
			}
			return t, err
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
