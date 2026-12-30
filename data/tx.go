// Package data provides explicit, single-goroutine transactions with savepoints.
package data

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"time"
)

type State string

const (
	NotStarted State = "not_started"
	RolledBack State = "rolled_back"
	Committed  State = "committed"
	Unknown    State = "unknown"
)

type Outcome struct {
	State State `json:"state"`
	Err   error `json:"-"`
}
type Hook func(context.Context) error

// A Scope is only valid within its callback. Return any error to abort that scope.
// Do not retain or share the transaction across goroutines.
type Scope struct {
	tx          *sql.Tx
	probe       *sql.Conn
	hooks       []Hook
	next        uint64
	poisoned    error
	rollbackErr error
}

// A failed savepoint or a server-side rollback makes the *sql.Tx unsafe:
// the server may already be auto-committing statements on this connection.
// End it now, including for QueryRowContext, whose error is returned by Scan.
func (s *Scope) abort(cause error) {
	if s.poisoned == nil {
		s.poisoned = cause
		s.rollbackErr = s.tx.Rollback()
	}
}

// mysqlDeadlock is set only in builds that include the MySQL driver.
var mysqlDeadlock error

// SQLite reports the same constraint code for ABORT and ROLLBACK. Check
// the pinned connection before every statement and commit: a previous Row
// may have been executed by Scan or Next after intervening statements.
func (s *Scope) checkActive(err error) {
	if s.poisoned != nil || s.probe == nil {
		return
	}
	var ended bool
	if e := s.probe.Raw(func(raw any) error {
		if db, ok := raw.(interface{ AutoCommit() bool }); ok {
			ended = db.AutoCommit()
		} else {
			// Other drivers need no further connection inspections.
			s.probe = nil
		}
		return nil
	}); e != nil {
		s.abort(errors.Join(err, e))
	} else if ended {
		if err == nil {
			err = sql.ErrTxDone
		}
		s.abort(err)
	}
}

func (s *Scope) statementFailed(err error) {
	if mysqlDeadlock != nil && errors.Is(err, mysqlDeadlock) {
		s.abort(err)
		return
	}
	s.checkActive(err)
}

func (s *Scope) ExecContext(c context.Context, q string, a ...any) (sql.Result, error) {
	s.checkActive(nil)
	result, err := s.tx.ExecContext(c, q, a...)
	if err != nil {
		s.statementFailed(err)
	}
	return result, err
}
func (s *Scope) QueryContext(c context.Context, q string, a ...any) (*sql.Rows, error) {
	s.checkActive(nil)
	rows, err := s.tx.QueryContext(c, q, a...)
	if err != nil {
		s.statementFailed(err)
	}
	return rows, err
}
func (s *Scope) QueryRowContext(c context.Context, q string, a ...any) *sql.Row {
	s.checkActive(nil)
	row := s.tx.QueryRowContext(c, q, a...)
	if err := row.Err(); err != nil {
		s.statementFailed(err)
	}
	return row
}
func (s *Scope) AfterCommit(f Hook) { s.hooks = append(s.hooks, f) }

// Nested retains hooks only if the savepoint succeeds. Failed savepoint
// management forces the root to abort even when the caller swallows an error.
func (s *Scope) Nested(c context.Context, fn func(*Scope) error) (err error) {
	return s.nested(c, fn, false)
}

// NestedSQLServer uses named local SQL Server savepoints. Their lifetime ends
// with the outer transaction, with no corresponding RELEASE statement.
func (s *Scope) NestedSQLServer(c context.Context, fn func(*Scope) error) error {
	return s.nested(c, fn, true)
}

func (s *Scope) nested(c context.Context, fn func(*Scope) error, sqlServer bool) (err error) {
	s.checkActive(nil)
	if s.poisoned != nil {
		return s.poisoned
	}
	s.next++
	name := fmt.Sprintf("hf_%d", s.next)
	save, rollback := "SAVEPOINT ", "ROLLBACK TO SAVEPOINT "
	if sqlServer {
		save, rollback = "SAVE TRANSACTION ", "ROLLBACK TRANSACTION "
	}
	if _, err = s.tx.ExecContext(c, save+name); err != nil {
		s.abort(err)
		return
	}
	n := len(s.hooks)
	defer func() {
		pan := recover()
		s.checkActive(err)
		if s.poisoned == nil && (pan != nil || err != nil) {
			s.hooks = s.hooks[:n]
			if _, e := s.tx.ExecContext(c, rollback+name); e != nil {
				err = errors.Join(err, e)
				s.abort(err)
			}
		}
		if !sqlServer && s.poisoned == nil {
			if _, e := s.tx.ExecContext(c, "RELEASE SAVEPOINT "+name); e != nil {
				err = errors.Join(err, e)
				s.abort(err)
			}
		}
		if err == nil && s.poisoned != nil {
			err = s.poisoned
		}
		if pan != nil {
			panic(pan)
		}
	}()
	return fn(s)
}
func fire(c context.Context, f Hook) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("after commit panic: %v", v)
		}
	}()
	return f(c)
}

// Pin the connection to inspect driver transaction state. Conn.BeginTx,
// unlike DB.BeginTx, does not replace stale connections. Retry only BEGIN,
// never the application callback, COMMIT or an uncertain rollback.
func begin(c context.Context, db *sql.DB) (*sql.Conn, *sql.Tx, error) {
	for retries := 0; ; retries++ {
		conn, err := db.Conn(c)
		if err != nil {
			return nil, nil, err
		}
		tx, err := conn.BeginTx(c, nil)
		if err == nil {
			return conn, tx, nil
		}
		conn.Close()
		if retries == 2 || !errors.Is(err, driver.ErrBadConn) {
			return nil, nil, err
		}
	}
}

func Within(c context.Context, db *sql.DB, fn func(*Scope) error) Outcome {
	conn, tx, err := begin(c, db)
	if err != nil {
		return Outcome{NotStarted, err}
	}
	defer conn.Close()
	defer tx.Rollback()
	s := &Scope{tx: tx, probe: conn}
	err = fn(s)
	s.checkActive(err)
	if err != nil || s.poisoned != nil {
		s.abort(err)
		if !errors.Is(err, s.poisoned) {
			err = errors.Join(err, s.poisoned)
		}
		if s.rollbackErr != nil {
			return Outcome{Unknown, errors.Join(err, s.rollbackErr)}
		}
		return Outcome{RolledBack, err}
	}
	// No automatic replay if the server might have committed before a disconnect.
	if e := tx.Commit(); e != nil {
		return Outcome{Unknown, e}
	}
	// An observer may need this very connection in a single-connection pool.
	conn.Close()
	hookCtx, cancel := context.WithTimeout(context.WithoutCancel(c), 3*time.Second)
	defer cancel()
	// A failed observer must not skip later invalidations. The outcome stays
	// committed, and each hook runs once with the shared post-commit budget.
	var failures []error
	for _, f := range s.hooks {
		if e := fire(hookCtx, f); e != nil {
			failures = append(failures, e)
		}
	}
	if len(failures) == 1 {
		return Outcome{Committed, failures[0]}
	}
	return Outcome{Committed, errors.Join(failures...)}
}
