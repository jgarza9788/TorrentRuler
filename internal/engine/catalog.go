// Package engine compiles rule conditions to SQL, runs advanced SQL, applies actions and
// schedules rules.
package engine

import (
	"sort"
	"strings"

	"github.com/jgarza9788/torrentruler/internal/domain"
)

// CompileError is ConditionCompileException.
type CompileError struct{ Msg string }

func (e *CompileError) Error() string { return e.Msg }

func compileErr(msg string) error { return &CompileError{Msg: msg} }

// NullReferenceMessage is NullReferenceException's message.
const NullReferenceMessage = "Object reference not set to an instance of an object."

// NullRefError stands in for a NullReferenceException the C# code would have thrown.
type NullRefError struct{}

func (NullRefError) Error() string { return NullReferenceMessage }

type FieldValueType int

const (
	TypeText FieldValueType = iota
	TypeInteger
	TypeReal
	TypeBoolean
	TypeDateTime
)

var FieldValueTypeNames = []string{"Text", "Integer", "Real", "Boolean", "DateTime"}

func (t FieldValueType) String() string { return domain.EnumName(int(t), FieldValueTypeNames) }

type SourceCorrelation int

const (
	CorrelationAnchor SourceCorrelation = iota
	CorrelationPathKey
	CorrelationStandalone
)

const KindMedia = "media"
const KindHistory = "history"

type FieldDefinition struct {
	Key                 string
	ValueType           FieldValueType
	Description         string
	ExampleValue        string
	RowExpression       string // "" = none
	AggregateExpression string // "" = none
	AggregateWrapper    string
	KindFilter          string // "" = any
}

func (f *FieldDefinition) IsAggregate() bool { return f.AggregateExpression != "" }

func (f *FieldDefinition) ResolveRow(alias string) (string, error) {
	if f.RowExpression == "" {
		return "", compileErr("Field '" + f.Key + "' has no row-level form.")
	}
	return strings.ReplaceAll(f.RowExpression, "{alias}", alias), nil
}

func (f *FieldDefinition) ResolveAggregate(alias string) (string, error) {
	if f.AggregateExpression == "" {
		return "", compileErr("Field '" + f.Key + "' is not an aggregate.")
	}
	return strings.ReplaceAll(f.AggregateExpression, "{alias}", alias), nil
}

// FieldMap is an insertion-ordered dictionary of fields.
type FieldMap struct {
	Keys []string
	m    map[string]*FieldDefinition
}

func (fm *FieldMap) Get(k string) (*FieldDefinition, bool) {
	f, ok := fm.m[k]
	return f, ok
}

// Values in insertion order.
func (fm *FieldMap) Values() []*FieldDefinition {
	out := make([]*FieldDefinition, len(fm.Keys))
	for i, k := range fm.Keys {
		out[i] = fm.m[k]
	}
	return out
}

// SortedKeys is Keys.Order() (ordinal, as in invariant-globalization mode).
func (fm *FieldMap) SortedKeys() []string {
	ks := append([]string(nil), fm.Keys...)
	sort.Strings(ks)
	return ks
}

func newFieldMap(fields ...*FieldDefinition) *FieldMap {
	fm := &FieldMap{m: map[string]*FieldDefinition{}}
	for _, f := range fields {
		fm.Keys = append(fm.Keys, f.Key)
		fm.m[f.Key] = f
	}
	return fm
}

type SourceTypeDefinition struct {
	TypeKey     string
	DisplayName string
	TableName   string
	AliasPrefix string
	Correlation SourceCorrelation
	Fields      *FieldMap
}

// Catalog types in the C# dictionary's insertion order.
var (
	CatalogTypeKeys []string
	catalogTypes    = map[string]*SourceTypeDefinition{}
)

// CatalogType looks up a source type definition by key.
func CatalogType(key string) (*SourceTypeDefinition, bool) {
	t, ok := catalogTypes[key]
	return t, ok
}

// UdfHelper is one SQLite helper function shown in the reference panels.
type UdfHelper struct{ Signature, Description string }

var Helpers = []UdfHelper{
	{"days_since(timestamp)", "Days between now and an ISO-8601 timestamp column. NULL if the timestamp is NULL."},
	{"size_gb(bytes)", "Converts a byte count to gigabytes (decimal, 1e9). NULL if bytes is NULL."},
	{"path_matches(a, b)", "True if two normalized path_keys are equal, or one contains the other."},
	{"fuzzy_match(a, b, t)", "True if a and b are at least t similar (0-1, case-insensitive edit-distance ratio). Use to join paths that differ slightly, e.g. fuzzy_match(t.path_key, j.path_key, 0.85)."},
	{"fuzzy_score(a, b)", "Similarity of a and b from 0 (nothing alike) to 1 (identical). NULL if either is NULL."},
	{"regexp(pattern, text)", "True if text matches the .NET regex pattern; also usable as 'text REGEXP pattern'. Case-insensitive unless the pattern has (?-i). NULL if either argument is NULL."},
}

func init() {
	add := func(t *SourceTypeDefinition) {
		CatalogTypeKeys = append(CatalogTypeKeys, t.TypeKey)
		catalogTypes[t.TypeKey] = t
	}
	anchorKey := domain.TypeKey(domain.AnchorType)
	add(&SourceTypeDefinition{TypeKey: anchorKey, DisplayName: "qBittorrent", TableName: anchorKey, AliasPrefix: "t", Correlation: CorrelationAnchor, Fields: torrentFields()})
	add(&SourceTypeDefinition{TypeKey: domain.StorageTypeKey, DisplayName: "Storage", TableName: domain.StorageTypeKey, AliasPrefix: domain.StorageTypeKey, Correlation: CorrelationStandalone, Fields: storageFields()})
	all := mediaHistoryFields()
	for _, st := range domain.MediaHistoryTypes() {
		key := domain.TypeKey(st)
		var keep []*FieldDefinition
		for _, f := range all.Values() {
			ok := true
			switch f.KindFilter {
			case KindMedia:
				ok = domain.ProvidesMedia(st)
			case KindHistory:
				ok = domain.ProvidesWatchHistory(st)
			}
			if ok {
				keep = append(keep, f)
			}
		}
		add(&SourceTypeDefinition{TypeKey: key, DisplayName: st.String(), TableName: key, AliasPrefix: key, Correlation: CorrelationPathKey, Fields: newFieldMap(keep...)})
	}
}

func row(key, expr string, t FieldValueType, desc, example string) *FieldDefinition {
	return &FieldDefinition{Key: key, RowExpression: expr, ValueType: t, Description: desc, ExampleValue: example}
}

func rowOfKind(key, expr string, t FieldValueType, kind, desc, example string) *FieldDefinition {
	return &FieldDefinition{Key: key, RowExpression: expr, ValueType: t, KindFilter: kind, Description: desc, ExampleValue: example}
}

func agg(key, aggregate, wrapper string, t FieldValueType, kind, desc, example string) *FieldDefinition {
	return &FieldDefinition{Key: key, AggregateExpression: aggregate, AggregateWrapper: wrapper, ValueType: t, KindFilter: kind, Description: desc, ExampleValue: example}
}

func torrentFields() *FieldMap {
	return newFieldMap(
		row("name", "{alias}.name", TypeText, "The torrent's display name.", "Ubuntu 24.04 ISO"),
		row("category", "{alias}.category", TypeText, "qBittorrent category, if assigned.", "linux"),
		row("tags", "{alias}.tags", TypeText, "Comma-separated tag list; use Contains to match one tag.", "iso,verified"),
		row("state", "{alias}.state", TypeText, "qBittorrent status string.", "uploading"),
		row("save_path", "{alias}.save_path", TypeText, "Torrent's save location.", "/downloads"),
		row("content_path", "{alias}.content_path", TypeText, "Torrent's content path (file or folder).", "/downloads/Ubuntu.iso"),
		row("size_bytes", "{alias}.size_bytes", TypeInteger, "Total size in bytes.", "5368709120"),
		row("size_gb", "size_gb({alias}.size_bytes)", TypeReal, "Total size in GB.", "5.37"),
		row("progress", "{alias}.progress", TypeReal, "Download progress, 0..1.", "1.0"),
		row("ratio", "{alias}.ratio", TypeReal, "Upload/download ratio.", "0.42"),
		row("downloaded_bytes", "{alias}.downloaded_bytes", TypeInteger, "Bytes downloaded.", "5368709120"),
		row("uploaded_bytes", "{alias}.uploaded_bytes", TypeInteger, "Bytes uploaded.", "2147483648"),
		row("upload_limit_bps", "{alias}.upload_limit_bps", TypeInteger, "Upload speed limit, bytes/sec (0 = unlimited).", "0"),
		row("download_limit_bps", "{alias}.download_limit_bps", TypeInteger, "Download speed limit, bytes/sec (0 = unlimited).", "0"),
		row("added_on", "{alias}.added_on", TypeDateTime, "When the torrent was added.", "2026-01-01T00:00:00+00:00"),
		row("days_since_added", "days_since({alias}.added_on)", TypeReal, "Days since the torrent was added.", "42.5"),
		row("completion_on", "{alias}.completion_on", TypeDateTime, "When the torrent finished downloading.", "2026-01-02T00:00:00+00:00"),
		row("days_since_completed", "days_since({alias}.completion_on)", TypeReal, "Days since the torrent finished downloading.", "41.5"),
		row("tracker", "{alias}.tracker", TypeText, "Currently-working tracker URL (empty when none is working).", "udp://tracker.example.org:451/announce"),
		row("total_size_bytes", "{alias}.total_size_bytes", TypeInteger, "Size of all selected files in bytes (>= size_bytes).", "8561604253"),
		row("total_size_gb", "size_gb({alias}.total_size_bytes)", TypeReal, "Size of all selected files in GB.", "8.56"),
		row("amount_left_bytes", "{alias}.amount_left_bytes", TypeInteger, "Bytes still to download (0 once complete).", "0"),
		row("amount_left_gb", "size_gb({alias}.amount_left_bytes)", TypeReal, "GB still to download.", "0.0"),
		row("completed_bytes", "{alias}.completed_bytes", TypeInteger, "Bytes of selected content already downloaded.", "8561604253"),
		row("download_speed_bps", "{alias}.dl_speed_bps", TypeInteger, "Current download rate, bytes/sec.", "0"),
		row("upload_speed_bps", "{alias}.up_speed_bps", TypeInteger, "Current upload rate, bytes/sec.", "1048576"),
		row("eta_seconds", "{alias}.eta_seconds", TypeInteger, "Estimated seconds to completion (8640000 means qBittorrent reports no ETA).", "8640000"),
		row("eta_hours", "{alias}.eta_seconds / 3600.0", TypeReal, "Estimated hours to completion.", "2400.0"),
		row("seeding_time_seconds", "{alias}.seeding_time_seconds", TypeInteger, "Seconds spent seeding.", "62777820"),
		row("seeding_days", "{alias}.seeding_time_seconds / 86400.0", TypeReal, "Days spent seeding.", "726.6"),
		row("active_time_seconds", "{alias}.active_time_seconds", TypeInteger, "Seconds the torrent has been active (downloading or seeding).", "62828030"),
		row("active_days", "{alias}.active_time_seconds / 86400.0", TypeReal, "Days the torrent has been active.", "727.2"),
		row("connected_seeds", "{alias}.connected_seeds", TypeInteger, "Seeds currently connected to.", "3"),
		row("total_seeds", "{alias}.total_seeds", TypeInteger, "Seeds in the swarm reported by the tracker.", "12"),
		row("connected_leechers", "{alias}.connected_leechers", TypeInteger, "Leechers currently connected to.", "1"),
		row("total_leechers", "{alias}.total_leechers", TypeInteger, "Leechers in the swarm reported by the tracker.", "50"),
		row("availability", "{alias}.availability", TypeReal, "Fraction of the torrent available across peers; -1 when unknown.", "1.0"),
		row("auto_tmm", "{alias}.auto_tmm", TypeBoolean, "Whether Automatic Torrent Management is enabled for this torrent.", "true"),
		row("ratio_limit", "{alias}.ratio_limit", TypeReal, "Per-torrent share-ratio limit: -2 = use global, -1 = unlimited.", "-2.0"),
		row("seeding_time_limit_minutes", "{alias}.seeding_time_limit_minutes", TypeInteger, "Per-torrent seeding-time limit in minutes: -2 = use global, -1 = unlimited.", "-2"),
		row("last_activity", "{alias}.last_activity", TypeDateTime, "When the torrent last had tracker/peer activity.", "2026-07-27T06:44:34+00:00"),
		row("days_since_activity", "days_since({alias}.last_activity)", TypeReal, "Days since the torrent last had activity.", "40.3"),
		row("seen_complete", "{alias}.seen_complete", TypeDateTime, "When a complete copy was last seen in the swarm.", "2026-07-27T06:44:34+00:00"),
		row("days_since_seen_complete", "days_since({alias}.seen_complete)", TypeReal, "Days since a complete copy was last seen in the swarm.", "40.3"),
	)
}

func mediaHistoryFields() *FieldMap {
	return newFieldMap(
		row("kind", "{alias}.kind", TypeText, "Which kind of row this is: 'media' (a library item) or 'history' (a playback event).", "history"),
		row("title", "{alias}.title", TypeText, "Item title, as reported by the source.", "Foo (2020)"),
		row("file_path", "{alias}.file_path", TypeText, "File path the source reported for this row (for a watch event with none, the path of the library item with the same external_key).", "/media/movies/Foo.mkv"),
		row("external_key", "{alias}.external_key", TypeText, "The media server's id for the item. A watch event and its library item share it (Jellystat <-> Jellyfin item id, Tautulli <-> Plex rating key).", "12345"),
		row("media_type", "{alias}.media_type", TypeText, "movie, episode, etc. as reported by the source (Movie / Episode from Jellyfin and Jellystat).", "Movie"),
		row("genres", "{alias}.genres", TypeText, "The item's genres, comma-separated; use Contains to match one genre.", "Drama,Sci-Fi"),
		row("community_rating", "{alias}.community_rating", TypeReal, "The item's community (audience) rating, as the source reports it (Jellyfin: 0-10).", "7.4"),
		row("critic_rating", "{alias}.critic_rating", TypeReal, "The item's critic rating, as the source reports it (Jellyfin: 0-100).", "85"),
		row("official_rating", "{alias}.official_rating", TypeText, "The content rating, as the source reports it (Jellyfin and Plex).", "PG-13"),
		row("production_year", "{alias}.production_year", TypeInteger, "The year the item was produced or released.", "2020"),
		row("overview", "{alias}.overview", TypeText, "The item's synopsis; use Contains to search it.", "A hacker learns the truth about his reality."),
		row("sort_name", "{alias}.sort_name", TypeText, "The title the source sorts by (no leading 'The').", "Matrix, The"),
		row("original_title", "{alias}.original_title", TypeText, "The title in its original language.", "The Matrix"),
		row("series_name", "{alias}.series_name", TypeText, "For an episode, the name of its series.", "Breaking Bad"),
		row("season_number", "{alias}.season_number", TypeInteger, "For an episode, its season number.", "2"),
		row("episode_number", "{alias}.episode_number", TypeInteger, "For an episode, its number within the season.", "5"),
		row("runtime_minutes", "{alias}.runtime_minutes", TypeReal, "How long the item runs, in minutes.", "136.0"),
		row("premiere_date", "{alias}.premiere_date", TypeDateTime, "When the item first aired or was released.", "1999-03-31T00:00:00+00:00"),
		row("studios", "{alias}.studios", TypeText, "The item's studios, comma-separated; use Contains to match one.", "Warner Bros."),
		rowOfKind("added_at", "{alias}.added_at", TypeDateTime, KindMedia, "When the media library added this item.", "2026-01-01T00:00:00+00:00"),
		rowOfKind("days_since_added", "days_since({alias}.added_at)", TypeReal, KindMedia, "Days since the media library added this item.", "42.5"),
		rowOfKind("user_name", "{alias}.user_name", TypeText, KindHistory, "Viewer's username.", "alice"),
		rowOfKind("percent_complete", "{alias}.percent_complete", TypeReal, KindHistory, "Percent of the item watched, 0..100.", "95.0"),
		rowOfKind("times_played", "{alias}.times_played", TypeInteger, KindHistory, "How many times the item has been played, as the source counts it (Jellystat's times_played across users; Jellyfin's PlayCount for that user).", "12"),
		rowOfKind("watched_at", "{alias}.watched_at", TypeDateTime, KindHistory, "When this watch event occurred.", "2026-01-01T00:00:00+00:00"),
		rowOfKind("days_since_watched", "days_since({alias}.watched_at)", TypeReal, KindHistory, "Days since this watch event.", "10.2"),
		agg("play_count", "COUNT(*)", "", TypeInteger, KindHistory, "How many times this torrent's content was watched. 0 when never watched.", "3"),
		agg("distinct_viewers", "COUNT(DISTINCT {alias}.user_name)", "", TypeInteger, KindHistory, "How many different users watched it.", "2"),
		agg("first_watched_at", "MIN({alias}.watched_at)", "", TypeDateTime, KindHistory, "Earliest watch event. NULL when never watched.", "2025-06-01T00:00:00+00:00"),
		agg("last_watched_at", "MAX({alias}.watched_at)", "", TypeDateTime, KindHistory, "Most recent watch event. NULL when never watched.", "2026-01-01T00:00:00+00:00"),
		agg("days_since_last_watched", "MAX({alias}.watched_at)", "days_since({inner})", TypeReal, KindHistory, "Days since the most recent watch event. NULL when never watched.", "10.2"),
		agg("media_count", "COUNT(*)", "", TypeInteger, KindMedia, "How many library items point at this torrent's content. 0 when the library doesn't have it.", "1"),
	)
}

func storageFields() *FieldMap {
	return newFieldMap(
		row("total_bytes", "{alias}.total_bytes", TypeInteger, "Total capacity of the filesystem, in bytes.", "2000398934016"),
		row("used_bytes", "{alias}.used_bytes", TypeInteger, "Bytes in use.", "1500299200512"),
		row("free_bytes", "{alias}.free_bytes", TypeInteger, "Bytes free.", "500099733504"),
		row("used_percent", "{alias}.used_percent", TypeReal, "Percent of capacity in use, 0..100.", "75.0"),
		row("free_percent", "{alias}.free_percent", TypeReal, "Percent of capacity free, 0..100.", "25.0"),
		row("free_gb", "size_gb({alias}.free_bytes)", TypeReal, "Free space in GB.", "500.1"),
		row("used_gb", "size_gb({alias}.used_bytes)", TypeReal, "Used space in GB.", "1500.3"),
		row("folder_size_gb", "size_gb({alias}.folder_size_bytes)", TypeReal, "Recursive size of the configured folder in GB, if scanned.", "820.4"),
		row("available", "{alias}.available", TypeBoolean, "False when the path doesn't exist, isn't mounted, or couldn't be read.", "true"),
	)
}

// ---- FieldKey ----

const FieldKeyShape = "<type>.<instance>.<field>"

type FieldKey struct{ Type, Instance, Field string }

func (k FieldKey) IsWildcardInstance() bool { return k.Instance == domain.Wildcard }
func (k FieldKey) Source() string           { return k.Type + "." + k.Instance }
func (k FieldKey) String() string           { return k.Type + "." + k.Instance + "." + k.Field }

// ParseFieldKey is FieldKey.TryParse; raw nil is a null string.
func ParseFieldKey(raw *string) (FieldKey, string) {
	if raw == nil || domain.IsNullOrWhiteSpace(*raw) {
		return FieldKey{}, "Field key is empty; expected " + FieldKeyShape + " (e.g. qbittorrent.*.category)."
	}
	parts := strings.Split(*raw, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return FieldKey{}, "Field key '" + *raw + "' is invalid; expected " + FieldKeyShape + " (e.g. qbittorrent.*.category)."
	}
	return FieldKey{parts[0], parts[1], parts[2]}, ""
}

// ParseSource is FieldKey.TryParseSource.
func ParseSource(raw *string) (typ, instance, errMsg string) {
	parts := strings.Split(domain.Str(raw), ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", "Source '" + domain.Str(raw) + "' is invalid; expected <type>.<instance> (e.g. jellyfin.jellyfin1 or jellyfin.*)."
	}
	return parts[0], parts[1], ""
}

// ---- FieldResolutionContext ----

type InstanceRef struct {
	ID   int
	Name string
	Type domain.SourceType
}

type FieldResolutionContext struct {
	Instances          []InstanceRef
	StoragePathNames   []string
	ValidatesInstances bool
}

var Lenient = &FieldResolutionContext{ValidatesInstances: false}

func ResolutionFor(instances []InstanceRef, storagePathNames []string) *FieldResolutionContext {
	return &FieldResolutionContext{Instances: instances, StoragePathNames: storagePathNames, ValidatesInstances: true}
}

func (r *FieldResolutionContext) NamesFor(typeKey string) []string {
	if typeKey == domain.StorageTypeKey {
		return r.StoragePathNames
	}
	var out []string
	for _, i := range r.Instances {
		if domain.TypeKey(i.Type) == typeKey {
			out = append(out, i.Name)
		}
	}
	return out
}

func (r *FieldResolutionContext) TypeOf(name string) (string, bool) {
	for _, i := range r.Instances {
		if domain.EqualsIgnoreCase(i.Name, name) {
			return domain.TypeKey(i.Type), true
		}
	}
	for _, n := range r.StoragePathNames {
		if domain.EqualsIgnoreCase(n, name) {
			return domain.StorageTypeKey, true
		}
	}
	return "", false
}

func (e *CompileError) ExceptionType() string { return "ConditionCompileException" }
func (e NullRefError) ExceptionType() string  { return "NullReferenceException" }
