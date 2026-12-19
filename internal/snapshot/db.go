package snapshot

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/jgarza9788/torrentruler/internal/dtparse"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	sqlite "modernc.org/sqlite"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/netregex"
)

// Input is everything one rebuild ingests.
type Input struct {
	Torrents         []domain.TorrentRecord
	TorrentFiles     []domain.TorrentFileRecord
	MediaItems       []domain.MediaItemRecord
	WatchHistory     []domain.WatchHistoryRecord
	StoragePaths     []domain.StorageUsageRecord
	PathMappingRules []domain.PathMappingRule
}

// Database is one in-memory shared-cache SQLite database.
type Database struct {
	DataSourceName string
	rw             *sql.DB
	ro             *sql.DB
	conn           *sql.Conn
	mu             sync.Mutex
}

func newGUID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// New creates the database, registers the UDFs and creates the schema.
func New() (*Database, error) {
	RegisterFunctions()
	name := "torrentruler-snapshot-" + newGUID()
	d := &Database{DataSourceName: "file:" + name}
	var err error
	d.rw, err = sql.Open("sqlite", "file:"+name+"?mode=memory&cache=shared")
	if err != nil {
		return nil, err
	}
	d.conn, err = d.rw.Conn(context.Background())
	if err != nil {
		return nil, err
	}
	if _, err := d.conn.ExecContext(context.Background(), BuildDDL()); err != nil {
		return nil, err
	}
	d.ro, err = sql.Open("sqlite", "file:"+name+"?mode=memory&cache=shared&_pragma=query_only(1)")
	if err != nil {
		return nil, err
	}
	return d, nil
}

// Close releases the database.
func (d *Database) Close() {
	d.ro.Close()
	d.conn.Close()
	d.rw.Close()
}

// WithConn runs f on the live read-write connection (serialized).
func (d *Database) WithConn(f func(*sql.Conn) error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return f(d.conn)
}

// OpenReadOnly opens a connection with PRAGMA query_only = ON. The caller closes it.
func (d *Database) OpenReadOnly(ctx context.Context) (*sql.Conn, error) {
	return d.ro.Conn(ctx)
}

func ofStr(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func ofTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return dotnet.FormatO(*t)
}

func ofFloat(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

func ofInt(i *int64) any {
	if i == nil {
		return nil
	}
	return *i
}

func ofInt32(i *int) any {
	if i == nil {
		return nil
	}
	return int64(*i)
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

const insertTorrent = `INSERT INTO qbittorrent
(instance_id, instance, hash, name, category, tags, save_path, content_path, path_key,
 size_bytes, progress, state, downloaded_bytes, uploaded_bytes, ratio, added_on, completion_on,
 upload_limit_bps, download_limit_bps, tracker, total_size_bytes, amount_left_bytes, completed_bytes,
 dl_speed_bps, up_speed_bps, eta_seconds, seeding_time_seconds, active_time_seconds,
 connected_seeds, total_seeds, connected_leechers, total_leechers, availability, auto_tmm,
 ratio_limit, seeding_time_limit_minutes, last_activity, seen_complete)
VALUES
(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

const insertMediaHistory = `INSERT INTO %s
(instance_id, instance, kind, external_key, title, media_type, genres, community_rating, critic_rating, official_rating, production_year, overview, sort_name, original_title, series_name, season_number, episode_number, runtime_minutes, premiere_date, studios, file_path, path_key,
 added_at, user_name, watched_at, percent_complete, times_played)
VALUES
(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

const insertStorage = `INSERT INTO storage
(storage_path_id, instance, path, available, error, total_bytes, used_bytes, free_bytes,
 used_percent, free_percent, folder_size_bytes, folder_size_computed_at)
VALUES
(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

// Rebuild replaces every table's contents in one transaction.
func (d *Database) Rebuild(in Input) error {
	return d.WithConn(func(c *sql.Conn) error {
		if err := Exec(c, "BEGIN;"); err != nil {
			return err
		}
		if err := rebuild(c, in); err != nil {
			Exec(c, "ROLLBACK;")
			return err
		}
		return Exec(c, "COMMIT;")
	})
}

func rebuild(tx execer, in Input) error {
	rules := in.PathMappingRules
	if err := Exec(tx, "DELETE FROM qbittorrent"); err != nil {
		return err
	}
	for _, t := range in.Torrents {
		var tags any
		if len(t.Tags) > 0 {
			tags = strings.Join(t.Tags, ",")
		}
		src := t.ContentPath
		if src == nil {
			src = t.SavePath
		}
		if t.Hash == nil || t.Name == nil {
			return valueMustBeSet()
		}
		err := Exec(tx, insertTorrent,
			int64(t.InstanceID), t.InstanceName, *t.Hash, *t.Name, ofStr(t.Category), tags, ofStr(t.SavePath), ofStr(t.ContentPath),
			ofStr(NormalizePathKey(src, rules)), t.SizeBytes, t.Progress, ofStr(t.State), t.DownloadedBytes, t.UploadedBytes, t.Ratio,
			ofTime(t.AddedOn), ofTime(t.CompletionOn), t.UploadLimitBytesPerSec, t.DownloadLimitBytesPerSec, ofStr(t.Tracker),
			t.TotalSizeBytes, t.AmountLeftBytes, t.CompletedBytes, t.DownloadSpeedBytesPerSec, t.UploadSpeedBytesPerSec,
			t.EtaSeconds, t.SeedingTimeSeconds, t.ActiveTimeSeconds, t.ConnectedSeeds, t.TotalSeeds, t.ConnectedLeechers,
			t.TotalLeechers, t.Availability, b2i(t.AutoTmmEnabled), t.RatioLimit, t.SeedingTimeLimitMinutes,
			ofTime(t.LastActivityOn), ofTime(t.SeenCompleteOn))
		if err != nil {
			return err
		}
	}
	if err := Exec(tx, "DELETE FROM qbittorrent_files"); err != nil {
		return err
	}
	for _, f := range in.TorrentFiles {
		if f.FilePath == nil {
			return valueMustBeSet()
		}
		err := Exec(tx, `INSERT INTO qbittorrent_files (instance_id, torrent_hash, file_path, path_key, size_bytes, progress)
VALUES (?, ?, ?, ?, ?, ?)`, int64(0), f.TorrentHash, *f.FilePath, ofStr(NormalizePathKey(f.FilePath, rules)), f.SizeBytes, f.Progress)
		if err != nil {
			return err
		}
	}
	for _, st := range domain.MediaHistoryTypes() {
		if err := Exec(tx, "DELETE FROM "+TableFor(st)); err != nil {
			return err
		}
	}
	pathByExternalKey := map[string]string{}
	for _, m := range in.MediaItems {
		if len(m.FilePaths) > 0 {
			if m.ExternalKey == nil {
				return dotnet.ArgumentNull("key")
			}
			if _, ok := pathByExternalKey[*m.ExternalKey]; !ok {
				pathByExternalKey[*m.ExternalKey] = m.FilePaths[0]
			}
		}
	}
	for _, m := range in.MediaItems {
		if m.SourceType == domain.AnchorType {
			return fmt.Errorf("%s records belong in the qbittorrent table, not the shared media/history shape.", m.SourceType)
		}
		paths := []*string{nil}
		if len(m.FilePaths) > 0 {
			paths = nil
			for i := range m.FilePaths {
				paths = append(paths, &m.FilePaths[i])
			}
		}
		for _, fp := range paths {
			if m.ExternalKey == nil || m.Title == nil {
				return valueMustBeSet()
			}
			err := Exec(tx, fmt.Sprintf(insertMediaHistory, TableFor(m.SourceType)),
				int64(m.InstanceID), m.InstanceName, KindMedia, *m.ExternalKey, *m.Title, ofStr(m.MediaType), ofStr(m.Genres),
				ofFloat(m.CommunityRating), ofFloat(m.CriticRating), ofStr(m.OfficialRating), ofInt32(m.ProductionYear),
				ofStr(m.Overview), ofStr(m.SortName), ofStr(m.OriginalTitle), ofStr(m.SeriesName), ofInt32(m.SeasonNumber),
				ofInt32(m.EpisodeNumber), ofFloat(m.RuntimeMinutes), ofTime(m.PremiereDate), ofStr(m.Studios), ofStr(fp),
				ofStr(NormalizePathKey(fp, rules)), ofTime(m.AddedAt), nil, nil, nil, nil)
			if err != nil {
				return err
			}
		}
	}
	for _, w := range in.WatchHistory {
		if w.SourceType == domain.AnchorType {
			return fmt.Errorf("%s records belong in the qbittorrent table, not the shared media/history shape.", w.SourceType)
		}
		fp := w.FilePath
		if domain.IsNullOrEmptyP(w.FilePath) && w.ExternalKey != nil {
			if p, ok := pathByExternalKey[*w.ExternalKey]; ok {
				fp = &p
			} else {
				fp = nil
			}
		}
		err := Exec(tx, fmt.Sprintf(insertMediaHistory, TableFor(w.SourceType)),
			int64(w.InstanceID), w.InstanceName, KindHistory, ofStr(w.ExternalKey), ofStr(w.MediaTitle), ofStr(w.MediaType),
			ofStr(w.Genres), ofFloat(w.CommunityRating), ofFloat(w.CriticRating), ofStr(w.OfficialRating), ofInt32(w.ProductionYear),
			ofStr(w.Overview), ofStr(w.SortName), ofStr(w.OriginalTitle), ofStr(w.SeriesName), ofInt32(w.SeasonNumber),
			ofInt32(w.EpisodeNumber), ofFloat(w.RuntimeMinutes), ofTime(w.PremiereDate), ofStr(w.Studios), ofStr(fp),
			ofStr(NormalizePathKey(fp, rules)), nil, ofStr(w.UserName), ofTime(w.WatchedAt), ofFloat(w.PercentComplete), ofInt(w.TimesPlayed))
		if err != nil {
			return err
		}
	}
	if err := Exec(tx, "DELETE FROM storage"); err != nil {
		return err
	}
	for _, s := range in.StoragePaths {
		err := Exec(tx, insertStorage, int64(s.StoragePathID), s.Name, s.Path, b2i(s.Available), ofStr(s.Error),
			s.TotalBytes, s.UsedBytes, s.FreeBytes, s.UsedPercent, s.FreePercent, ofInt(s.FolderSizeBytes), ofTime(s.FolderSizeComputedAt))
		if err != nil {
			return err
		}
	}
	return nil
}

// valueMustBeSet is what Microsoft.Data.Sqlite throws for a parameter whose Value is null
// (not DBNull) -- here, a record field the source sent as JSON null.
func valueMustBeSet() error { return dotnet.InvalidOperation("Value must be set.") }

// ---- SQLite errors in Microsoft.Data.Sqlite's shape ----

// SqliteError is SqliteException: "SQLite Error {code}: '{errmsg}'."
type SqliteError struct {
	Code   int
	ErrMsg string
}

func (e *SqliteError) Error() string {
	return "SQLite Error " + strconv.Itoa(e.Code) + ": '" + e.ErrMsg + "'."
}

var codeSuffix = regexp.MustCompile(`^(.*) \((\d+)\)( \(SQLITE_BUSY\))?$`)

// AsSqliteError converts a modernc error into SqliteError (nil if err is not a SQLite error).
func AsSqliteError(err error) *SqliteError {
	if err == nil {
		return nil
	}
	var se *SqliteError
	if errors.As(err, &se) {
		return se
	}
	var me *sqlite.Error
	if !errors.As(err, &me) {
		return nil
	}
	msg := me.Error()
	code := me.Code() & 0xff
	if m := codeSuffix.FindStringSubmatch(msg); m != nil {
		msg = m[1]
	}
	if prefix, ok := errstr[code]; ok {
		if msg == prefix {
			return &SqliteError{Code: code, ErrMsg: msg}
		}
		msg = strings.TrimPrefix(msg, prefix+": ")
	}
	return &SqliteError{Code: code, ErrMsg: msg}
}

// sqlite3_errstr for primary result codes.
var errstr = map[int]string{
	1: "SQL logic error", 2: "internal logic error", 3: "access permission denied", 4: "query aborted",
	5: "database is locked", 6: "database table is locked", 7: "out of memory", 8: "attempt to write a readonly database",
	9: "interrupted", 10: "disk I/O error", 11: "database disk image is malformed", 12: "unknown operation",
	13: "database or disk is full", 14: "unable to open database file", 15: "locking protocol", 17: "database schema has changed",
	18: "string or blob too big", 19: "constraint failed", 20: "datatype mismatch", 21: "bad parameter or other API misuse",
	23: "authorization denied", 25: "column index out of range", 26: "file is not a database",
}

// ---- UDFs ----

var registerOnce sync.Once

// sqliteText converts a value to text the way sqlite3_value_text does.
func sqliteText(v driver.Value) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", false
	case string:
		return x, true
	case []byte:
		return string(x), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case float64:
		return FormatReal(x), true
	}
	return fmt.Sprint(v), true
}

// FormatReal is SQLite's REAL-to-text conversion ("%!.15g", or 17 digits when 15 don't
// round-trip).
func FormatReal(f float64) string {
	if math.IsInf(f, 1) {
		return "Inf"
	}
	if math.IsInf(f, -1) {
		return "-Inf"
	}
	if f == 0 {
		return "0.0" // SQLite renders -0.0 as "0.0"
	}
	s := strconv.FormatFloat(f, 'g', 15, 64)
	if v, _ := strconv.ParseFloat(s, 64); v != f {
		s = strconv.FormatFloat(f, 'g', 17, 64)
	}
	// %g style: Go uses e+06; SQLite uses e+06 too. Add ".0" like the '!' flag.
	mant, exp, hasExp := strings.Cut(s, "e")
	if !strings.Contains(mant, ".") {
		mant += ".0"
	}
	if hasExp {
		return mant + "e" + exp
	}
	return mant
}

// sqliteInt64 converts a value like sqlite3_value_int64.
func sqliteInt64(v driver.Value) (int64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, false
	case int64:
		return x, true
	case float64:
		if x != x {
			return 0, true
		}
		if x >= 9.223372036854775807e18 {
			return math.MaxInt64, true
		}
		if x <= -9.223372036854775808e18 {
			return math.MinInt64, true
		}
		return int64(x), true
	case string:
		return atoi64(x), true
	case []byte:
		return atoi64(string(x)), true
	}
	return 0, true
}

// atoi64 is sqlite3Atoi64's leading-integer parse (saturating).
func atoi64(s string) int64 {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\f' || s[i] == '\v') {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		neg = s[i] == '-'
		i++
	}
	var v uint64
	overflow := false
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		if v > (math.MaxUint64-9)/10 {
			overflow = true
		}
		v = v*10 + uint64(s[i]-'0')
		i++
	}
	if neg {
		if overflow || v > 1<<63 {
			return math.MinInt64
		}
		return -int64(v)
	}
	if overflow || v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

var realPrefix = regexp.MustCompile(`^[ \t\n\r\f\v]*[-+]?(\d+\.?\d*|\.\d+)([eE][-+]?\d+)?`)

// sqliteDouble converts a value like sqlite3_value_double.
func sqliteDouble(v driver.Value) (float64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, false
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case string, []byte:
		s, _ := sqliteText(x)
		m := realPrefix.FindString(s)
		if m == "" {
			return 0, true
		}
		f, _ := strconv.ParseFloat(strings.TrimLeft(m, " \t\n\r\f\v"), 64)
		return f, true
	}
	return 0, true
}

// RegisterFunctions registers days_since, size_gb, path_matches, regexp, fuzzy_score and
// fuzzy_match with the driver (they apply to every connection).
func RegisterFunctions() {
	registerOnce.Do(func() {
		sqlite.MustRegisterScalarFunction("days_since", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			s, ok := sqliteText(args[0])
			if !ok || s == "" {
				return nil, nil
			}
			o, ok := dtparse.TryParseOffset(s, dtparse.RoundtripKind)
			t := o.Time()
			if !ok {
				return nil, nil
			}
			return float64(dotnet.TicksBetween(dotnet.UtcNow(), t)) / 864e9, nil
		})
		sqlite.MustRegisterScalarFunction("size_gb", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			n, ok := sqliteInt64(args[0])
			if !ok {
				return nil, nil
			}
			return float64(n) / 1_000_000_000.0, nil
		})
		sqlite.MustRegisterScalarFunction("path_matches", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			a, aok := sqliteText(args[0])
			b, bok := sqliteText(args[1])
			if !aok || !bok || a == "" || b == "" {
				return int64(0), nil
			}
			if a == b || strings.HasPrefix(a, b) || strings.HasPrefix(b, a) {
				return int64(1), nil
			}
			return int64(0), nil
		})
		sqlite.MustRegisterScalarFunction("regexp", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			pattern, pok := sqliteText(args[0])
			input, iok := sqliteText(args[1])
			if !pok || !iok {
				return nil, nil
			}
			re, err := netregex.CachedSQL(pattern)
			if err != nil {
				return nil, err
			}
			m, err := re.IsMatch(input)
			if err != nil {
				return nil, err
			}
			if m {
				return int64(1), nil
			}
			return int64(0), nil
		})
		sqlite.MustRegisterScalarFunction("fuzzy_score", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			a, aok := sqliteText(args[0])
			b, bok := sqliteText(args[1])
			if !aok || !bok {
				return nil, nil
			}
			return Similarity(a, b), nil
		})
		sqlite.MustRegisterScalarFunction("fuzzy_match", 3, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			a, aok := sqliteText(args[0])
			b, bok := sqliteText(args[1])
			t, tok := sqliteDouble(args[2])
			if !aok || !bok || !tok {
				return int64(0), nil
			}
			if Similarity(a, b) >= t {
				return int64(1), nil
			}
			return int64(0), nil
		})
	})
}

// Similarity is 1 - Levenshtein/maxLen over UTF-16 code units, case-insensitively.
func Similarity(a, b string) float64 {
	ua, ub := utf16Units(domain.LowerInvariant(a)), utf16Units(domain.LowerInvariant(b))
	la, lb := len(utf16Units(a)), len(utf16Units(b))
	if la == 0 && lb == 0 {
		return 1
	}
	maxLen := la
	if lb > maxLen {
		maxLen = lb
	}
	return 1.0 - float64(levenshtein(ua, ub))/float64(maxLen)
}

func levenshtein(a, b []uint16) int {
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			curr[j] = min(curr[j-1]+1, prev[j]+1, prev[j-1]+cost)
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}

func utf16Units(s string) []uint16 { return utf16.Encode([]rune(s)) }

// FormatSQLiteText is sqlite3_value_text for an INTEGER or REAL value.
func FormatSQLiteText(v any) string {
	s, _ := sqliteText(v)
	return s
}

// Atoi64 is SQLite's TEXT-to-INTEGER conversion.
func Atoi64(s string) int64 { return atoi64(s) }

// ValueInt64 is sqlite3_value_int64.
func ValueInt64(v any) int64 {
	n, _ := sqliteInt64(v)
	return n
}

func (e *SqliteError) ExceptionType() string { return "SqliteException" }
