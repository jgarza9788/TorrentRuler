// Package store is the application database: the same SQLite file, schema and value encoding
// the EF Core version used, so either version can open a database the other wrote.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/jgarza9788/torrentruler/internal/dtparse"
	"github.com/jgarza9788/torrentruler/internal/tzinfo"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jgarza9788/torrentruler/internal/domain"
	"github.com/jgarza9788/torrentruler/internal/dotnet"
	"github.com/jgarza9788/torrentruler/internal/snapshot"
)

// Store wraps the database connection pool.
type Store struct {
	db   *sql.DB
	path string
}

func dsn(path string, readOnly bool) string {
	mode := "rwc"
	if readOnly {
		mode = "ro"
	}
	// busy_timeout stands in for Microsoft.Data.Sqlite's 30 s retry on SQLITE_BUSY.
	return "file:" + escapePath(path) + "?mode=" + mode + "&_pragma=busy_timeout(30000)&_pragma=foreign_keys(1)"
}

func escapePath(p string) string {
	r := strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23")
	return r.Replace(p)
}

// Open opens (creating if needed) the database file.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return nil, err
	}
	return &Store{db: db, path: path}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// DB exposes the pool (health checks).
func (s *Store) DB() *sql.DB { return s.db }

// CanConnect is Database.CanConnectAsync: the file must exist and open.
func (s *Store) CanConnect(ctx context.Context) bool {
	if _, err := os.Stat(s.path); err != nil {
		return false
	}
	c, err := s.db.Conn(ctx)
	if err != nil {
		return false
	}
	defer c.Close()
	return c.PingContext(ctx) == nil
}

// ReadPersistedLogLevelName reads AppSettings.LogLevel directly, falling back to "Information".
func ReadPersistedLogLevelName(path string) string {
	if _, err := os.Stat(path); err != nil {
		return "Information"
	}
	db, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		return "Information"
	}
	defer db.Close()
	var v any
	if err := db.QueryRow("SELECT LogLevel FROM AppSettings WHERE Id = 1").Scan(&v); err != nil {
		return "Information"
	}
	if s, ok := v.(string); ok {
		return s
	}
	return "Information"
}

// ---- value encoding (EF Core SQLite) ----

// FormatDTO is EF's DateTimeOffset text: yyyy-MM-dd HH:mm:ss.FFFFFFFzzz.
func FormatDTO(t time.Time) string {
	_, off := t.Zone()
	sign := byte('+')
	if off < 0 {
		sign, off = '-', -off
	}
	frac := ""
	if ticks := t.Nanosecond() / 100; ticks != 0 {
		frac = "." + strings.TrimRight(fmt.Sprintf("%07d", ticks), "0")
	}
	return fmt.Sprintf("%04d-%02d-%02d %02d:%02d:%02d%s%c%02d:%02d", t.Year(), int(t.Month()), t.Day(),
		t.Hour(), t.Minute(), t.Second(), frac, sign, off/3600, (off%3600)/60)
}

func dto(t time.Time) any { return FormatDTO(t) }

func dtoP(t *time.Time) any {
	if t == nil {
		return nil
	}
	return FormatDTO(*t)
}

func strP(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func boolP(b *bool) any {
	if b == nil {
		return nil
	}
	return b2i(*b)
}

func intP(i *int) any {
	if i == nil {
		return nil
	}
	return int64(*i)
}

func formatErr(msg string) error { return dotnet.NewException("FormatException", msg) }

func invalidCast(from, to string) error {
	return dotnet.NewException("InvalidCastException", "Unable to cast object of type '"+from+"' to type '"+to+"'.")
}

// parseDTO is SqliteDataReader.GetDateTimeOffset: text goes through
// DateTimeOffset.Parse(text, InvariantCulture); an INTEGER or REAL is a Julian day number.
func parseDTO(v any) (time.Time, error) {
	switch x := v.(type) {
	case string:
		o, err := dtparse.ParseOffset(x, dtparse.None)
		if err != nil {
			return time.Time{}, err
		}
		return o.Time(), nil
	case []byte:
		return parseDTO(string(x))
	case int64:
		return fromJulianDTO(float64(x))
	case float64:
		return fromJulianDTO(x)
	case nil:
		return time.Time{}, dotnet.InvalidOperation("The data is NULL at ordinal 0. This method can't be called on NULL values. Check using IsDBNull before calling.")
	}
	return time.Time{}, invalidCast(fmt.Sprintf("%T", v), "System.String")
}

// satI64 / satI32 are .NET 9's saturating double-to-integer conversions (NaN gives 0).
func satI64(d float64) int64 {
	switch {
	case d != d:
		return 0
	case d >= 9.223372036854775807e18:
		return math.MaxInt64
	case d <= -9.223372036854775808e18:
		return math.MinInt64
	}
	return int64(d)
}

func satI32(d float64) int32 {
	switch {
	case d != d:
		return 0
	case d >= 2147483647:
		return math.MaxInt32
	case d <= -2147483648:
		return math.MinInt32
	}
	return int32(d)
}

func argRange(msg string) error { return dotnet.NewException("ArgumentOutOfRangeException", msg) }

// fromJulianDTO is new DateTimeOffset(SqliteValueReader.FromJulianDate(d)): the DateTime is
// Unspecified, so the offset is the local zone's at that clock time.
func fromJulianDTO(julian float64) (time.Time, error) {
	num := satI64(julian*86400000.0 + 0.5)
	num2 := int32((num + 43200000) / 86400000)
	num3 := satI32((float64(num2) - 1867216.25) / 36524.25)
	num3 = num2 + 1 + num3 - num3/4
	num4 := num3 + 1524
	num5 := satI32((float64(num4) - 122.1) / 365.25)
	num6 := 36525 * (num5 & 0x7FFF) / 100
	num7 := satI32(float64(num4-num6) / 30.6001)
	num8 := satI32(30.6001 * float64(num7))
	day := num4 - num6 - num8
	month := num7 - 13
	if num7 < 14 {
		month = num7 - 1
	}
	year := num5 - 4715
	if month > 2 {
		year = num5 - 4716
	}
	num12 := int32((num + 43200000) % 86400000)
	num13 := float64(num12) / 1000.0
	num12 = satI32(num13)
	num14 := num13 - float64(num12)
	hour := num12 / 3600
	num12 -= hour * 3600
	minute := num12 / 60
	num17 := num14 + float64(num12-minute*60)
	second := satI32(num17)
	ms := satI32(math.RoundToEven((num17 - float64(second)) * 1000.0))
	if uint32(ms) >= 1000 {
		return time.Time{}, argRange("Valid values are between 0 and 999, inclusive. (Parameter 'millisecond')")
	}
	y, m, d := int(year), int(month), int(day)
	if y < 1 || y > 9999 || m < 1 || m > 12 || d < 1 || d > tzinfo.DaysInMonth(y, m) {
		return time.Time{}, argRange("Year, Month, and Day parameters describe an un-representable DateTime.")
	}
	if uint32(hour) >= 24 || uint32(minute) >= 60 || uint32(second) >= 60 {
		return time.Time{}, argRange("Hour, Minute, and Second parameters describe an un-representable DateTime.")
	}
	ticks := tzinfo.NewDate(y, m, d).Ticks + int64(hour)*tzinfo.TicksPerHour + int64(minute)*tzinfo.TicksPerMinute +
		int64(second)*tzinfo.TicksPerSecond + int64(ms)*tzinfo.TicksPerMillisecond
	off := tzinfo.LocalOffset(ticks)
	if utc := ticks - off; utc < 0 || utc > tzinfo.MaxTicks {
		return time.Time{}, argRange("The UTC time represented when the offset is applied must be between year 0 and 10,000. (Parameter 'offset')")
	}
	return dtparse.Offset{Ticks: ticks, Offset: off}.Time(), nil
}

func parseDTOP(v any) (*time.Time, error) {
	if v == nil {
		return nil, nil
	}
	t, err := parseDTO(v)
	return &t, err
}

func asInt(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case float64:
		return int64(x)
	case string:
		return snapshot.Atoi64(x)
	case []byte:
		return snapshot.Atoi64(string(x))
	case bool:
		return b2i(x)
	}
	return 0
}

func asStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case nil:
		return ""
	}
	return snapshot.FormatSQLiteText(v)
}

func asStrP(v any) *string {
	if v == nil {
		return nil
	}
	s := asStr(v)
	return &s
}

func asBoolP(v any) *bool {
	if v == nil {
		return nil
	}
	b := asInt(v) != 0
	return &b
}

func asIntP(v any) *int {
	if v == nil {
		return nil
	}
	i := int(int32(asInt(v)))
	return &i
}

// parseEnumStr is EF Core's StringEnumConverter.ConvertToEnum: Enum.TryParse, then
// case-insensitively, then ulong/long (whose boxed value then fails the unboxing cast unless
// TryParse already took it), "" as the zero value, else InvalidOperationException.
func parseEnumStr(v any, names []string, typ string) (int, error) {
	if v == nil {
		return 0, dotnet.NewException("ArgumentNullException", "Value cannot be null. (Parameter 'value')")
	}
	s := asStr(v)
	if n, ok := domain.ParseEnum(s, names, false); ok {
		return n, nil
	}
	if n, ok := domain.ParseEnum(s, names, true); ok {
		return n, nil
	}
	if neg, mag, ok := parseIntegerStyle(s); ok {
		cast := func(from string) error {
			return dotnet.NewException("InvalidCastException", "Unable to cast object of type 'System."+from+"' to type 'TorrentRuler.Core.Domain."+typ+"'.")
		}
		if !neg || mag == 0 { // ulong.TryParse ("-0" is 0)
			return 0, cast("UInt64")
		}
		if mag <= 1<<63 { // long.TryParse
			return 0, cast("Int64")
		}
	}
	if s == "" {
		return 0, nil
	}
	return 0, dotnet.NewException("InvalidOperationException", "Cannot convert string value '"+s+"' from the database to any value in the mapped '"+typ+"' enum.")
}

// parseIntegerStyle is NumberStyles.Integer with invariant signs: ASCII number whitespace
// around, an optional sign, digits, trailing NULs. mag saturates past 2^64-1 (ok is false then).
func parseIntegerStyle(s string) (neg bool, mag uint64, ok bool) {
	ws := func(c byte) bool { return c == ' ' || (c >= 9 && c <= 13) }
	i := 0
	for i < len(s) && ws(s[i]) {
		i++
	}
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		neg = s[i] == '-'
		i++
	}
	start := i
	over := false
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		d := uint64(s[i] - '0')
		if mag > (1<<64-1-d)/10 {
			over = true
		} else if !over {
			mag = mag*10 + d
		}
	}
	if i == start {
		return false, 0, false
	}
	for i < len(s) && ws(s[i]) {
		i++
	}
	for i < len(s) && s[i] == 0 {
		i++
	}
	if i != len(s) || over {
		return false, 0, false
	}
	return neg, mag, true
}

// ---- unit of work (SaveChanges) ----

type op struct {
	sql    string
	args   []any
	expect bool // a 0-row result is a concurrency failure
	setID  func(int64)
}

// UnitOfWork collects changes and applies them in one transaction, like DbContext.SaveChanges.
type UnitOfWork struct {
	s   *Store
	ops []op
}

func (s *Store) Begin() *UnitOfWork { return &UnitOfWork{s: s} }

// Pending reports whether anything will be written.
func (u *UnitOfWork) Pending() bool { return len(u.ops) > 0 }

type column struct {
	name string
	val  any
}

func (u *UnitOfWork) insert(table string, id int64, cols []column, setID func(int64)) {
	var names, ph []string
	var args []any
	if id != 0 {
		names, ph, args = append(names, `"Id"`), append(ph, "?"), append(args, id)
	}
	for _, c := range cols {
		names = append(names, `"`+c.name+`"`)
		ph = append(ph, "?")
		args = append(args, c.val)
	}
	u.ops = append(u.ops, op{
		sql:  `INSERT INTO "` + table + `" (` + strings.Join(names, ", ") + `) VALUES (` + strings.Join(ph, ", ") + `) RETURNING "Id";`,
		args: args, expect: true, setID: setID,
	})
}

func (u *UnitOfWork) update(table string, id int64, orig, cur []column) {
	var sets []string
	var args []any
	for i := range cur {
		if !sameValue(orig[i].val, cur[i].val) {
			sets = append(sets, `"`+cur[i].name+`" = ?`)
			args = append(args, cur[i].val)
		}
	}
	if len(sets) == 0 {
		return
	}
	args = append(args, id)
	u.ops = append(u.ops, op{sql: `UPDATE "` + table + `" SET ` + strings.Join(sets, ", ") + ` WHERE "Id" = ? RETURNING 1;`, args: args, expect: true})
}

func (u *UnitOfWork) delete(table string, id int64) {
	u.ops = append(u.ops, op{sql: `DELETE FROM "` + table + `" WHERE "Id" = ? RETURNING 1;`, args: []any{id}, expect: true})
}

func sameValue(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a == b
}

// ConcurrencyMsg is DbUpdateConcurrencyException's message for a missing row.
const ConcurrencyMsg = "The database operation was expected to affect 1 row(s), but actually affected 0 row(s); data may have been modified or deleted since entities were loaded. See https://go.microsoft.com/fwlink/?LinkId=527962 for information on understanding and handling optimistic concurrency exceptions."

// UpdateErrorMsg is DbUpdateException's message.
const UpdateErrorMsg = "An error occurred while saving the entity changes. See the inner exception for details."

// Save is SaveChangesAsync.
func (u *UnitOfWork) Save(ctx context.Context) error {
	if len(u.ops) == 0 {
		return nil
	}
	ops := u.ops
	u.ops = nil
	tx, err := u.s.db.BeginTx(ctx, nil)
	if err != nil {
		return wrapUpdate(err)
	}
	for _, o := range ops {
		rows, err := tx.QueryContext(ctx, o.sql, o.args...)
		if err != nil {
			tx.Rollback()
			return wrapUpdate(err)
		}
		got := false
		var id int64
		if rows.Next() {
			got = true
			if o.setID != nil {
				rows.Scan(&id)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			tx.Rollback()
			return wrapUpdate(err)
		}
		if o.expect && !got {
			tx.Rollback()
			return dotnet.NewException("DbUpdateConcurrencyException", ConcurrencyMsg)
		}
		if o.setID != nil {
			o.setID(id)
		}
	}
	if err := tx.Commit(); err != nil {
		return wrapUpdate(err)
	}
	return nil
}

func wrapUpdate(err error) error {
	if ctxErr := errors.Unwrap(err); ctxErr == context.Canceled {
		return dotnet.NewException("OperationCanceledException", dotnet.OperationCanceledMsg)
	}
	if se := snapshot.AsSqliteError(err); se != nil {
		return &dotnet.Exception{Type: "DbUpdateException", Message: UpdateErrorMsg, Inner: se}
	}
	return &dotnet.Exception{Type: "DbUpdateException", Message: UpdateErrorMsg, Inner: err}
}

// ---- query helpers ----

func (s *Store) query(ctx context.Context, q string, args ...any) ([][]any, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, wrapQuery(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var out [][]any
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, wrapQuery(err)
		}
		out = append(out, vals)
	}
	if err := rows.Err(); err != nil {
		return nil, wrapQuery(err)
	}
	return out, nil
}

func wrapQuery(err error) error {
	if errors.Is(err, context.Canceled) {
		return dotnet.NewException("OperationCanceledException", dotnet.OperationCanceledMsg)
	}
	if se := snapshot.AsSqliteError(err); se != nil {
		return se
	}
	return err
}

// SequenceEmpty is EF Core's SingleAsync exception for no rows (CoreStrings, with the period).
func SequenceEmpty() error { return dotnet.InvalidOperation("Sequence contains no elements.") }

// SequenceMany is EF Core's Single(OrDefault)Async exception for more than one row.
func SequenceMany() error { return dotnet.InvalidOperation("Sequence contains more than one element.") }

func jsonIntList(ids []int) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.Itoa(id)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func jsonInt64List(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// LikeStartsWith is EF's StartsWith parameter: LIKE metacharacters escaped with '\', then '%'.
func LikeStartsWith(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s) + "%"
}

func dupKey(k int) error {
	return dotnet.NewException("ArgumentException", "An item with the same key has already been added. Key: "+strconv.Itoa(k))
}
