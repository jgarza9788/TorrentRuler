package domain

import "time"

// TorrentRecord is one torrent as reported by a qBittorrent instance's /torrents/info.
type TorrentRecord struct {
	InstanceID               int
	InstanceName             string
	Hash                     *string // the DTO's "= \"\"" default, but a JSON null still comes through
	Name                     *string
	Category                 *string
	Tags                     []string
	SavePath                 *string
	ContentPath              *string
	SizeBytes                int64
	Progress                 float64
	State                    *string
	DownloadedBytes          int64
	UploadedBytes            int64
	Ratio                    float64
	AddedOn                  *time.Time
	CompletionOn             *time.Time
	UploadLimitBytesPerSec   int64
	DownloadLimitBytesPerSec int64
	Tracker                  *string
	TotalSizeBytes           int64
	AmountLeftBytes          int64
	CompletedBytes           int64
	DownloadSpeedBytesPerSec int64
	UploadSpeedBytesPerSec   int64
	EtaSeconds               int64
	SeedingTimeSeconds       int64
	ActiveTimeSeconds        int64
	ConnectedSeeds           int64
	TotalSeeds               int64
	ConnectedLeechers        int64
	TotalLeechers            int64
	Availability             float64
	AutoTmmEnabled           bool
	RatioLimit               float64
	SeedingTimeLimitMinutes  int64
	LastActivityOn           *time.Time
	SeenCompleteOn           *time.Time
}

// TorrentFileRecord is one file within a torrent.
type TorrentFileRecord struct {
	TorrentHash string
	FilePath    *string
	SizeBytes   int64
	Progress    float64
}

// MediaItemRecord is one media library item (movie or episode) from Plex or Jellyfin.
type MediaItemRecord struct {
	InstanceID      int
	InstanceName    string
	SourceType      SourceType
	ExternalKey     *string
	Title           *string
	MediaType       *string
	Genres          *string
	CommunityRating *float64
	CriticRating    *float64
	OfficialRating  *string
	ProductionYear  *int
	Overview        *string
	SortName        *string
	OriginalTitle   *string
	SeriesName      *string
	SeasonNumber    *int
	EpisodeNumber   *int
	RuntimeMinutes  *float64
	PremiereDate    *time.Time
	Studios         *string
	FilePaths       []string
	AddedAt         *time.Time
}

// WatchHistoryRecord is one playback/watch event from Tautulli, Jellystat or Jellyglance.
type WatchHistoryRecord struct {
	InstanceID      int
	InstanceName    string
	SourceType      SourceType
	ExternalKey     *string
	MediaTitle      *string
	MediaType       *string
	Genres          *string
	CommunityRating *float64
	CriticRating    *float64
	OfficialRating  *string
	ProductionYear  *int
	Overview        *string
	SortName        *string
	OriginalTitle   *string
	SeriesName      *string
	SeasonNumber    *int
	EpisodeNumber   *int
	RuntimeMinutes  *float64
	PremiereDate    *time.Time
	Studios         *string
	TimesPlayed     *int64
	FilePath        *string
	UserName        *string
	WatchedAt       *time.Time
	PercentComplete *float64
}

// StorageUsageRecord is disk usage (and optionally folder size) for one storage path.
type StorageUsageRecord struct {
	StoragePathID        int
	Name                 string
	Path                 string
	Available            bool
	Error                *string
	TotalBytes           int64
	UsedBytes            int64
	FreeBytes            int64
	UsedPercent          float64
	FreePercent          float64
	FolderSizeBytes      *int64
	FolderSizeComputedAt *time.Time
}

// QbtTorrentState is the live state of one torrent, fetched right before applying actions.
type QbtTorrentState struct {
	Hash                     string
	Name                     *string
	Tags                     []string // case-insensitive set semantics; use HasTag
	Category                 *string
	SavePath                 *string
	UploadLimitBytesPerSec   int64
	DownloadLimitBytesPerSec int64
	State                    *string
}

// HasTag is HashSet<string>(OrdinalIgnoreCase).Contains.
func (s *QbtTorrentState) HasTag(tag string) bool {
	for _, t := range s.Tags {
		if EqualsIgnoreCase(t, tag) {
			return true
		}
	}
	return false
}

// SourceConnectionInfo is everything an adapter needs to talk to one instance.
type SourceConnectionInfo struct {
	InstanceID      int
	InstanceName    string
	SourceType      SourceType
	BaseURL         string
	APIKey          *string
	Username        *string
	Password        *string
	TimeoutSeconds  int
	VerifySSL       bool
	ExtraConfigJSON *string
}

// SourceFetchResult is everything one adapter fetched for one instance.
type SourceFetchResult struct {
	Torrents     []TorrentRecord
	MediaItems   []MediaItemRecord
	WatchHistory []WatchHistoryRecord
}

// ConnectionTestResult is the outcome of a connection test.
type ConnectionTestResult struct {
	Success  bool
	Message  *string
	Duration time.Duration
}

// InstanceRefreshResult is one instance's outcome in a refresh cycle.
type InstanceRefreshResult struct {
	InstanceID   int
	InstanceName string
	Success      bool
	FromCache    bool
	Error        *string
	DurationMs   int64
}

// SourceRefreshSummary is the result of one refresh cycle.
type SourceRefreshSummary struct {
	Results []InstanceRefreshResult
}
