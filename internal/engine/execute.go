package engine

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/snapshot"
)

// MatchedTorrent is one (instance, hash) pair a condition selected.
type MatchedTorrent struct {
	InstanceID  int
	TorrentHash string
}

func toInt32(v int64) int { return int(int32(v)) }

// ExecuteCompiled is ConditionSqlCompiler.ExecuteAsync: runs a compiled condition on the
// snapshot's read-write connection.
func ExecuteCompiled(ctx context.Context, snap *snapshot.Database, q *CompiledQuery) ([]MatchedTorrent, error) {
	var results []MatchedTorrent
	err := snap.WithConn(func(c *sql.Conn) error {
		if ctx.Err() != nil {
			return &snapshot.CanceledError{Msg: snapshot.OperationCanceledMessage}
		}
		args := make([]any, len(q.Params))
		for i, p := range q.Params {
			v := p.Value
			if n, ok := v.(int); ok {
				v = int64(n)
			}
			args[i] = sql.Named(strings.TrimPrefix(p.Name, "$"), v)
		}
		r, err := snapshot.Query(c, q.SQL, args...)
		if err != nil {
			return err
		}
		defer r.Close()
		for {
			if ctx.Err() != nil {
				return &snapshot.CanceledError{Msg: snapshot.TaskCanceledMessage}
			}
			ok, err := r.Next()
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
			vals, err := r.Values()
			if err != nil {
				return err
			}
			id, err := getInt64(vals[0])
			if err != nil {
				return err
			}
			hash, err := getString(vals[1])
			if err != nil {
				return err
			}
			results = append(results, MatchedTorrent{toInt32(id), hash})
		}
	})
	return results, err
}

// ---- AdvancedSqlExecutor ----

// MaxRows caps how many pairs an advanced query returns.
const MaxRows = 50_000

// DefaultSQLTimeout is the advanced-SQL cooperative timeout.
const DefaultSQLTimeout = 5 * time.Second

// PreviewSampleSize is AdvancedSqlPreview.SampleSize.
const PreviewSampleSize = 20

// AdvancedSQLValidation is AdvancedSqlValidationResult.
type AdvancedSQLValidation struct {
	IsValid      bool
	ErrorMessage string
	CompiledSQL  string
}

// AdvancedSQLPreview is AdvancedSqlPreview.
type AdvancedSQLPreview struct {
	IsValid          bool
	Error            *string
	Columns          []string
	SampleRows       [][]any
	PairCount        int
	UnknownPairCount int
}

func previewFailure(msg string) *AdvancedSQLPreview {
	return &AdvancedSQLPreview{Error: &msg, Columns: []string{}, SampleRows: [][]any{}}
}

func wrapSQL(userSQL string) string {
	return "SELECT DISTINCT instance_id, torrent_hash FROM (\n" + userSQL + "\n)"
}

// ValidateAdvancedSQL is AdvancedSqlExecutor.Validate.
func ValidateAdvancedSQL(snap *snapshot.Database, rawSQL string, res *FieldResolutionContext) (*AdvancedSQLValidation, error) {
	conn, err := snap.OpenReadOnly(context.Background())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	msg, userSQL, _, err := prepareAdvanced(conn, rawSQL, res)
	if err != nil {
		return nil, err
	}
	if msg != "" {
		return &AdvancedSQLValidation{ErrorMessage: msg}, nil
	}
	return &AdvancedSQLValidation{IsValid: true, CompiledSQL: wrapSQL(userSQL)}, nil
}

// PreviewAdvancedSQL is AdvancedSqlExecutor.PreviewAsync.
func PreviewAdvancedSQL(ctx context.Context, snap *snapshot.Database, rawSQL string, res *FieldResolutionContext) (*AdvancedSQLPreview, error) {
	conn, err := snap.OpenReadOnly(context.Background())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	msg, userSQL, columns, err := prepareAdvanced(conn, rawSQL, res)
	if err != nil {
		return nil, err
	}
	if msg != "" {
		return previewFailure(msg), nil
	}
	dl := snapshot.Deadline{Ctx: ctx, At: time.Now().Add(DefaultSQLTimeout)}

	sqlFail := func(err error) (*AdvancedSQLPreview, error) {
		if se := snapshot.AsSqliteError(err); se != nil {
			return previewFailure("Invalid SQL: " + se.Error()), nil
		}
		return nil, err
	}

	rows := [][]any{}
	if dl.Cancelled() {
		return nil, &snapshot.CanceledError{Msg: snapshot.OperationCanceledMessage}
	}
	r, err := snapshot.Query(conn, "SELECT * FROM (\n"+userSQL+"\n) LIMIT "+itoa(PreviewSampleSize))
	if err != nil {
		return sqlFail(err)
	}
	for {
		if dl.Cancelled() {
			r.Close()
			return nil, &snapshot.CanceledError{Msg: snapshot.TaskCanceledMessage}
		}
		ok, err := r.Next()
		if err != nil {
			return sqlFail(err)
		}
		if !ok {
			break
		}
		vals, err := r.Values()
		if err != nil {
			r.Close()
			return sqlFail(err)
		}
		rows = append(rows, vals)
	}

	if dl.Cancelled() {
		return nil, &snapshot.CanceledError{Msg: snapshot.OperationCanceledMessage}
	}
	cr, err := snapshot.Query(conn, "SELECT COUNT(*), COALESCE(SUM(q.hash IS NULL), 0)\nFROM ("+wrapSQL(userSQL)+") w\nLEFT JOIN qbittorrent q ON q.instance_id = w.instance_id AND q.hash = w.torrent_hash")
	if err != nil {
		return sqlFail(err)
	}
	defer cr.Close()
	if dl.Cancelled() {
		return nil, &snapshot.CanceledError{Msg: snapshot.TaskCanceledMessage}
	}
	if _, err := cr.Next(); err != nil {
		return sqlFail(err)
	}
	vals, err := cr.Values()
	if err != nil {
		return sqlFail(err)
	}
	pairs, err := getInt64(vals[0])
	if err != nil {
		return nil, err
	}
	unknown, err := getInt64(vals[1])
	if err != nil {
		return nil, err
	}
	return &AdvancedSQLPreview{IsValid: true, Columns: columns, SampleRows: rows, PairCount: toInt32(pairs), UnknownPairCount: toInt32(unknown)}, nil
}

// ExecuteAdvancedSQL is AdvancedSqlExecutor.ExecuteAsync.
func ExecuteAdvancedSQL(ctx context.Context, snap *snapshot.Database, compiledSQL string, timeout time.Duration) ([]MatchedTorrent, error) {
	conn, err := snap.OpenReadOnly(context.Background())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if timeout == 0 {
		timeout = DefaultSQLTimeout
	}
	dl := snapshot.Deadline{Ctx: ctx, At: time.Now().Add(timeout)}
	if dl.Cancelled() {
		return nil, &snapshot.CanceledError{Msg: snapshot.OperationCanceledMessage}
	}
	r, err := snapshot.Query(conn, compiledSQL)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	idCol, hashCol, err := ordinals(r.Columns())
	if err != nil {
		return nil, err
	}
	var results []MatchedTorrent
	for len(results) < MaxRows {
		if dl.Cancelled() {
			return nil, &snapshot.CanceledError{Msg: snapshot.TaskCanceledMessage}
		}
		ok, err := r.Next()
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		vals, err := r.Values()
		if err != nil {
			return nil, err
		}
		id, isLong := vals[idCol].(int64)
		hash, isText := vals[hashCol].(string)
		if isLong && isText {
			results = append(results, MatchedTorrent{toInt32(id), hash})
		}
	}
	return results, nil
}

// ordinals is SqliteDataRecord.GetOrdinal for the two contract columns: an exact match first,
// then a case-insensitive one.
func ordinals(cols []string) (int, int, error) {
	find := func(name string) (int, error) {
		for i, c := range cols {
			if c == name {
				return i, nil
			}
		}
		for i, c := range cols {
			if domain.EqualsIgnoreCase(c, name) {
				return i, nil
			}
		}
		return 0, &ArgumentOutOfRangeError{Msg: "Specified argument was out of the range of valid values. (Parameter 'name')"}
	}
	a, err := find("instance_id")
	if err != nil {
		return 0, 0, err
	}
	b, err := find("torrent_hash")
	return a, b, err
}

// ArgumentOutOfRangeError is ArgumentOutOfRangeException.
type ArgumentOutOfRangeError struct{ Msg string }

func (e *ArgumentOutOfRangeError) Error() string { return e.Msg }

// prepareAdvanced guards, expands field keys and probes the query. It returns an author-facing
// message (empty on success), the expanded user SQL and its columns.
func prepareAdvanced(conn *sql.Conn, rawSQL string, res *FieldResolutionContext) (msg, userSQL string, columns []string, err error) {
	if m := SqlGuardCheck(rawSQL, false); m != "" {
		return m, "", nil, nil
	}
	expandedSQL, expandedAny, err := ExpandFieldKeys(rawSQL, res)
	if err != nil {
		if ce, ok := err.(*CompileError); ok {
			return ce.Error(), "", nil, nil
		}
		return "", "", nil, err
	}
	userSQL = StripTrailingSemicolon(expandedSQL)

	sqliteFail := func(err error) (string, string, []string, error) {
		se := snapshot.AsSqliteError(err)
		if se == nil {
			return "", "", nil, err
		}
		message := "Invalid SQL: " + se.Error()
		if expandedAny && containsIgnoreCase(se.Error(), "no such column: t.") {
			message += " Field keys refer to the torrent as alias t, so the query needs FROM qbittorrent t."
		}
		return message, "", nil, nil
	}

	r, err := snapshot.Query(conn, "SELECT * FROM (\n"+userSQL+"\n) LIMIT 0")
	if err != nil {
		return sqliteFail(err)
	}
	columns = append([]string{}, r.Columns()...)
	r.Close()

	hasID, hasHash := false, false
	for _, c := range columns {
		if domain.EqualsIgnoreCase(c, "instance_id") {
			hasID = true
		}
		if domain.EqualsIgnoreCase(c, "torrent_hash") {
			hasHash = true
		}
	}
	if !hasID || !hasHash {
		return "Query must return columns instance_id and torrent_hash; got: " + strings.Join(columns, ", "), "", nil, nil
	}

	er, err := snapshot.Query(conn, "EXPLAIN QUERY PLAN "+wrapSQL(userSQL))
	if err != nil {
		return sqliteFail(err)
	}
	for {
		ok, err := er.Next()
		if err != nil {
			return sqliteFail(err)
		}
		if !ok {
			break
		}
	}
	return "", userSQL, columns, nil
}

// containsIgnoreCase is string.Contains(value, OrdinalIgnoreCase).
func containsIgnoreCase(s, sub string) bool { return domain.ContainsIgnoreCase(s, sub) }

// InvalidCastError is InvalidCastException.
type InvalidCastError struct{ Msg string }

func (e *InvalidCastError) Error() string { return e.Msg }

// getInt64 is SqliteDataReader.GetInt64 on a value already read.
func getInt64(v any) (int64, error) {
	switch x := v.(type) {
	case int64:
		return x, nil
	case float64, string, []byte:
		return snapshot.ValueInt64(x), nil
	case nil:
		return 0, &InvalidCastError{Msg: "Unable to cast object of type 'System.DBNull' to type 'System.Int64'."}
	}
	return 0, nil
}

// getString is SqliteDataReader.GetString on a value already read.
func getString(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return x, nil
	case int64, float64:
		return snapshot.FormatSQLiteText(x), nil
	case []byte:
		return string(x), nil
	case nil:
		return "", &InvalidCastError{Msg: "Unable to cast object of type 'System.DBNull' to type 'System.String'."}
	}
	return "", nil
}

// ---- PreviewTorrentLookup ----

// PreviewTorrent is one matched torrent as a dry run lists it.
type PreviewTorrent struct {
	InstanceName string
	Hash         string
	Name         string
	SizeBytes    int64
	Tags         []string
}

// DescribeMatches returns the first max matches that exist in the snapshot, in match order.
func DescribeMatches(snap *snapshot.Database, matches []MatchedTorrent, max int) ([]PreviewTorrent, error) {
	conn, err := snap.OpenReadOnly(context.Background())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	result := []PreviewTorrent{}
	for _, m := range matches {
		if len(result) >= max {
			break
		}
		r, err := snapshot.Query(conn, "SELECT instance, name, size_bytes, tags FROM qbittorrent WHERE instance_id = $id AND hash = $hash",
			sql.Named("id", int64(m.InstanceID)), sql.Named("hash", m.TorrentHash))
		if err != nil {
			return nil, err
		}
		ok, err := r.Next()
		if err != nil {
			return nil, err
		}
		if !ok {
			r.Close()
			continue
		}
		vals, err := r.Values()
		r.Close()
		if err != nil {
			return nil, err
		}
		tags := []string{}
		if vals[3] != nil {
			s, _ := getString(vals[3])
			for _, t := range strings.Split(s, ",") {
				if t = domain.Trim(t); t != "" {
					tags = append(tags, t)
				}
			}
		}
		inst, err := getString(vals[0])
		if err != nil {
			return nil, err
		}
		name, err := getString(vals[1])
		if err != nil {
			return nil, err
		}
		size, err := getInt64(vals[2])
		if err != nil {
			return nil, err
		}
		result = append(result, PreviewTorrent{inst, m.TorrentHash, name, size, tags})
	}
	return result, nil
}

func (e *ArgumentOutOfRangeError) ExceptionType() string { return "ArgumentOutOfRangeException" }
func (e *InvalidCastError) ExceptionType() string        { return "InvalidCastException" }
