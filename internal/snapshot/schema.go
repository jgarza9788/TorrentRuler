// Package snapshot is the in-memory SQLite database rules evaluate against.
package snapshot

import (
	"strings"

	"github.com/jgarza9788/torrentruler/internal/domain"
)

const KindMedia = "media"
const KindHistory = "history"

const qbittorrentDDL = `CREATE TABLE qbittorrent (
    instance_id INTEGER NOT NULL,
    instance TEXT NOT NULL,
    hash TEXT NOT NULL,
    name TEXT NOT NULL,
    category TEXT,
    tags TEXT,
    save_path TEXT,
    content_path TEXT,
    path_key TEXT,
    size_bytes INTEGER NOT NULL,
    progress REAL NOT NULL,
    state TEXT,
    downloaded_bytes INTEGER NOT NULL,
    uploaded_bytes INTEGER NOT NULL,
    ratio REAL NOT NULL,
    added_on TEXT,
    completion_on TEXT,
    upload_limit_bps INTEGER NOT NULL,
    download_limit_bps INTEGER NOT NULL,
    tracker TEXT,
    total_size_bytes INTEGER NOT NULL,
    amount_left_bytes INTEGER NOT NULL,
    completed_bytes INTEGER NOT NULL,
    dl_speed_bps INTEGER NOT NULL,
    up_speed_bps INTEGER NOT NULL,
    eta_seconds INTEGER NOT NULL,
    seeding_time_seconds INTEGER NOT NULL,
    active_time_seconds INTEGER NOT NULL,
    connected_seeds INTEGER NOT NULL,
    total_seeds INTEGER NOT NULL,
    connected_leechers INTEGER NOT NULL,
    total_leechers INTEGER NOT NULL,
    availability REAL NOT NULL,
    auto_tmm INTEGER NOT NULL,
    ratio_limit REAL NOT NULL,
    seeding_time_limit_minutes INTEGER NOT NULL,
    last_activity TEXT,
    seen_complete TEXT,
    PRIMARY KEY (instance_id, hash)
);
CREATE INDEX ix_qbittorrent_path_key ON qbittorrent(path_key);
CREATE INDEX ix_qbittorrent_instance ON qbittorrent(instance);
CREATE INDEX ix_qbittorrent_category ON qbittorrent(category);
CREATE INDEX ix_qbittorrent_state ON qbittorrent(state);
CREATE INDEX ix_qbittorrent_tracker ON qbittorrent(tracker);

CREATE TABLE qbittorrent_files (
    instance_id INTEGER NOT NULL,
    torrent_hash TEXT NOT NULL,
    file_path TEXT NOT NULL,
    path_key TEXT,
    size_bytes INTEGER NOT NULL,
    progress REAL NOT NULL
);
CREATE INDEX ix_qbittorrent_files_hash ON qbittorrent_files(instance_id, torrent_hash);
CREATE INDEX ix_qbittorrent_files_path_key ON qbittorrent_files(path_key);`

const storageDDL = `CREATE TABLE storage (
    storage_path_id INTEGER PRIMARY KEY,
    instance TEXT NOT NULL,
    path TEXT NOT NULL,
    available INTEGER NOT NULL,
    error TEXT,
    total_bytes INTEGER NOT NULL,
    used_bytes INTEGER NOT NULL,
    free_bytes INTEGER NOT NULL,
    used_percent REAL NOT NULL,
    free_percent REAL NOT NULL,
    folder_size_bytes INTEGER,
    folder_size_computed_at TEXT
);
CREATE INDEX ix_storage_instance ON storage(instance);`

func mediaHistoryDDL(table string) string {
	return strings.ReplaceAll(`CREATE TABLE {table} (
    instance_id INTEGER NOT NULL,
    instance TEXT NOT NULL,
    kind TEXT NOT NULL,
    external_key TEXT,
    title TEXT,
    media_type TEXT,
    genres TEXT,
    community_rating REAL,
    critic_rating REAL,
    official_rating TEXT,
    production_year INTEGER,
    overview TEXT,
    sort_name TEXT,
    original_title TEXT,
    series_name TEXT,
    season_number INTEGER,
    episode_number INTEGER,
    runtime_minutes REAL,
    premiere_date TEXT,
    studios TEXT,
    file_path TEXT,
    path_key TEXT,
    added_at TEXT,
    user_name TEXT,
    watched_at TEXT,
    percent_complete REAL,
    times_played INTEGER
);
CREATE INDEX ix_{table}_path_key ON {table}(path_key, kind, instance);
CREATE INDEX ix_{table}_instance ON {table}(instance);
CREATE INDEX ix_{table}_external_key ON {table}(external_key);`, "{table}", table)
}

// TableFor is the table for a source type (its field-key type segment).
func TableFor(t domain.SourceType) string { return domain.TypeKey(t) }

// BuildDDL returns the whole schema.
func BuildDDL() string {
	var sb strings.Builder
	sb.WriteString(qbittorrentDDL + "\n\n")
	for _, t := range domain.MediaHistoryTypes() {
		sb.WriteString(mediaHistoryDDL(TableFor(t)) + "\n\n")
	}
	sb.WriteString(storageDDL + "\n")
	return sb.String()
}

// NormalizePathKey is PathKeyNormalizer.Normalize; nil means NULL.
func NormalizePathKey(rawPath *string, rules []domain.PathMappingRule) *string {
	if rawPath == nil || domain.IsNullOrWhiteSpace(*rawPath) {
		return nil
	}
	path := strings.ReplaceAll(*rawPath, "\\", "/")
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		from := strings.ReplaceAll(r.SourcePrefix, "\\", "/")
		if domain.HasPrefixIgnoreCase(path, from) {
			to := strings.TrimRight(strings.ReplaceAll(r.CanonicalPrefix, "\\", "/"), "/")
			// path[from.Length..] in UTF-16 units; the prefix matched case-insensitively, so
			// cut by the same number of runes.
			remainder := strings.TrimLeft(string([]rune(path)[len([]rune(from)):]), "/")
			if remainder != "" {
				path = to + "/" + remainder
			} else {
				path = to
			}
			break
		}
	}
	path = strings.TrimRight(path, "/")
	s := domain.LowerInvariant(path)
	return &s
}
