package snapshot

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// CommandTimeout is SqliteCommand.CommandTimeout's default: how long a statement keeps retrying
// while the database or a shared-cache table is locked.
const CommandTimeout = 30 * time.Second

const busyRetryDelay = 150 * time.Millisecond

// CanceledError is the OperationCanceledException / TaskCanceledException a .NET async ADO.NET
// call raises when its token is already cancelled.
type CanceledError struct{ Msg string }

func (e *CanceledError) Error() string { return e.Msg }

// Cancellation messages as .NET words them.
const (
	OperationCanceledMessage = "The operation was canceled."
	TaskCanceledMessage      = "A task was canceled."
)

func isBusy(err error) bool {
	se := AsSqliteError(err)
	return se != nil && (se.Code == 5 || se.Code == 6)
}

// Deadline is a .NET CancellationToken as these call sites use it: cancelled once the time
// passes or the parent context ends. The zero value never cancels.
type Deadline struct {
	Ctx context.Context
	At  time.Time
}

// Cancelled reports whether the token has fired.
func (d Deadline) Cancelled() bool {
	if d.Ctx != nil && d.Ctx.Err() != nil {
		return true
	}
	return !d.At.IsZero() && !time.Now().Before(d.At)
}

// Reader walks a query's rows the way SqliteDataReader does: prepare and the first step retry
// while SQLITE_BUSY/SQLITE_LOCKED (150ms apart, up to CommandTimeout); later steps don't.
type Reader struct {
	rows    *sql.Rows
	cols    []string
	pending bool // the first row has been stepped but not yet handed out
	done    bool
}

// Query executes sql on conn. Statements are never interrupted mid-step: like
// Microsoft.Data.Sqlite, cancellation is only observed between calls.
func Query(conn *sql.Conn, query string, args ...any) (*Reader, error) {
	start := time.Now()
	for {
		rows, err := conn.QueryContext(context.Background(), query, args...)
		if err == nil {
			r := &Reader{rows: rows}
			r.cols, _ = rows.Columns()
			if rows.Next() {
				r.pending = true
				return r, nil
			}
			err = rows.Err()
			if err == nil {
				r.done = true
				rows.Close()
				return r, nil
			}
			rows.Close()
		}
		if !isBusy(err) || time.Since(start) >= CommandTimeout {
			return nil, wrapErr(err)
		}
		time.Sleep(busyRetryDelay)
	}
}

// Columns are the result's column names.
func (r *Reader) Columns() []string { return r.cols }

// Next advances to the next row.
func (r *Reader) Next() (bool, error) {
	if r.done {
		return false, nil
	}
	if r.pending {
		r.pending = false
		return true, nil
	}
	if r.rows.Next() {
		return true, nil
	}
	r.done = true
	err := r.rows.Err()
	r.rows.Close()
	return false, wrapErr(err)
}

// Values returns the current row (int64, float64, string, []byte or nil per column).
func (r *Reader) Values() ([]any, error) {
	vals := make([]any, len(r.cols))
	ptrs := make([]any, len(vals))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := r.rows.Scan(ptrs...); err != nil {
		return nil, wrapErr(err)
	}
	for i, v := range vals {
		if b, ok := v.([]byte); ok {
			vals[i] = append([]byte(nil), b...)
		}
	}
	return vals, nil
}

// Close releases the statement.
func (r *Reader) Close() {
	if !r.done {
		r.done = true
		r.rows.Close()
	}
}

// Exec runs a statement with the same busy/locked retry.
func Exec(conn execer, query string, args ...any) error {
	start := time.Now()
	for {
		_, err := conn.ExecContext(context.Background(), query, args...)
		if err == nil {
			return nil
		}
		if !isBusy(err) || time.Since(start) >= CommandTimeout {
			return wrapErr(err)
		}
		time.Sleep(busyRetryDelay)
	}
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func wrapErr(err error) error {
	if err == nil {
		return nil
	}
	if se := AsSqliteError(err); se != nil {
		return se
	}
	var ce *CanceledError
	if errors.As(err, &ce) {
		return ce
	}
	return err
}

// ExceptionType: OperationCanceledException or TaskCanceledException, by message.
func (e *CanceledError) ExceptionType() string {
	if e.Msg == TaskCanceledMessage {
		return "TaskCanceledException"
	}
	return "OperationCanceledException"
}
