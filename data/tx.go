// Package data provides explicit, single-goroutine transactions with savepoints.
package data

import (
	"context"
	"database/sql"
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
	tx       *sql.Tx
	hooks    []Hook
	next     uint64
	poisoned error
}

func (s *Scope) ExecContext(c context.Context, q string, a ...any) (sql.Result, error) {
	return s.tx.ExecContext(c, q, a...)
}
func (s *Scope) QueryContext(c context.Context, q string, a ...any) (*sql.Rows, error) {
	return s.tx.QueryContext(c, q, a...)
}
func (s *Scope) QueryRowContext(c context.Context, q string, a ...any) *sql.Row {
	return s.tx.QueryRowContext(c, q, a...)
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
		s.poisoned = err
		return
	}
	n := len(s.hooks)
	defer func() {
		pan := recover()
		if pan != nil || err != nil {
			s.hooks = s.hooks[:n]
			if _, e := s.tx.ExecContext(c, rollback+name); e != nil {
				s.poisoned = e
				err = errors.Join(err, e)
			}
		}
		if !sqlServer {
			if _, e := s.tx.ExecContext(c, "RELEASE SAVEPOINT "+name); e != nil {
				s.poisoned = e
				err = errors.Join(err, e)
			}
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
func Within(c context.Context, db *sql.DB, fn func(*Scope) error) Outcome {
	tx, err := db.BeginTx(c, nil)
	if err != nil {
		return Outcome{NotStarted, err}
	}
	defer tx.Rollback()
	s := &Scope{tx: tx}
	err = fn(s)
	if err != nil || s.poisoned != nil {
		e := tx.Rollback()
		if e != nil {
			return Outcome{Unknown, errors.Join(err, s.poisoned, e)}
		}
		return Outcome{RolledBack, errors.Join(err, s.poisoned)}
	}
	// No automatic replay if the server might have committed before a disconnect.
	if e := tx.Commit(); e != nil {
		return Outcome{Unknown, e}
	}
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
