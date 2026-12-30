package data_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"

	"github.com/hyperf/hf/data"
)

// Fail one savepoint operation, then accept writes again, as a connection
// outside the original transaction might. Record reads even if they fail.
type savepointDriver struct {
	outcomeDriver
	failPrefix string
	failure    error
	statements []string
}

func (d *savepointDriver) Connect(context.Context) (driver.Conn, error) { return d, nil }

func (d *savepointDriver) ExecContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
	d.statements = append(d.statements, q)
	if d.failPrefix != "" && strings.HasPrefix(strings.ToUpper(q), d.failPrefix) {
		d.failPrefix = ""
		return nil, d.failure
	}
	return driver.RowsAffected(1), nil
}

func (d *savepointDriver) QueryContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Rows, error) {
	d.statements = append(d.statements, q)
	return nil, errors.New("unexpected read reached driver")
}

func checkScopeBlocked(t *testing.T, tx *data.Scope, d *savepointDriver) {
	t.Helper()
	ctx := t.Context()
	before := len(d.statements)
	if _, err := tx.ExecContext(ctx, "INSERT INTO audit VALUES (1)"); err == nil {
		t.Error("ExecContext succeeded after savepoint failure")
	}
	rows, err := tx.QueryContext(ctx, "SELECT 1")
	if rows != nil {
		rows.Close()
	}
	if err == nil {
		t.Error("QueryContext succeeded after savepoint failure")
	}
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT 2").Scan(&n); err == nil {
		t.Error("QueryRowContext.Scan succeeded after savepoint failure")
	}
	unreachable := func(*data.Scope) error {
		t.Error("nested callback executed after savepoint failure")
		return nil
	}
	if tx.Nested(ctx, unreachable) == nil {
		t.Error("Nested accepted after savepoint failure")
	}
	if tx.NestedSQLServer(ctx, unreachable) == nil {
		t.Error("NestedSQLServer accepted after savepoint failure")
	}
	if sent := d.statements[before:]; len(sent) != 0 {
		t.Errorf("SQL reached driver after savepoint failure: %q", sent)
	}
}

func TestSavepointFailureStopsScope(t *testing.T) {
	rejected := errors.New("business failure")
	for _, tc := range []struct {
		name, operation string
		sqlServer       bool
		bodyErr         error
		panics          bool
		rollbackErr     error
	}{
		{name: "create", operation: "SAVEPOINT "},
		{name: "rollback", operation: "ROLLBACK TO ", bodyErr: rejected},
		{name: "release", operation: "RELEASE "},
		{name: "release after rollback", operation: "RELEASE ", bodyErr: rejected},
		{name: "panic during callback", operation: "ROLLBACK TO ", panics: true},
		{name: "root rollback lost", operation: "RELEASE ", rollbackErr: driver.ErrBadConn},
		{name: "SQL Server create", operation: "SAVE TRANSACTION ", sqlServer: true},
		{name: "SQL Server rollback", operation: "ROLLBACK TRANSACTION ", sqlServer: true, bodyErr: rejected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			d := &savepointDriver{failure: errors.New("savepoint operation failed")}
			d.rollbackErr = tc.rollbackErr
			db := sql.OpenDB(d)
			defer db.Close()
			nest := (*data.Scope).Nested
			if tc.sqlServer {
				nest = (*data.Scope).NestedSQLServer
			}
			calls, hooks := 0, 0
			hook := func(context.Context) error { hooks++; return nil }
			body := func(child *data.Scope) error {
				if strings.HasPrefix(tc.operation, "SAVE") {
					t.Error("child callback executed despite failed savepoint creation")
				}
				child.AfterCommit(hook)
				if tc.panics {
					panic(rejected)
				}
				return tc.bodyErr
			}
			runChild := func(parent *data.Scope) (err error, caught any) {
				defer func() { caught = recover() }()
				d.failPrefix = tc.operation
				return nest(parent, ctx, body), nil
			}
			out := data.Within(ctx, db, func(root *data.Scope) error {
				calls++
				root.AfterCommit(hook)
				// Both callers deliberately swallow errors. Neither may regain
				// the ability to issue SQL by unwinding one more level.
				_ = nest(root, ctx, func(parent *data.Scope) error {
					innerErr, caught := runChild(parent)
					if tc.panics {
						if caught != rejected {
							t.Errorf("callback panic changed: %v", caught)
						}
					} else if caught != nil || !errors.Is(innerErr, d.failure) {
						t.Errorf("inner error=%v panic=%v", innerErr, caught)
					}
					checkScopeBlocked(t, parent, d)
					return nil
				})
				checkScopeBlocked(t, root, d)
				return nil
			})
			want := data.RolledBack
			if tc.rollbackErr != nil {
				want = data.Unknown
			}
			if out.State != want || calls != 1 || d.commits != 0 || d.rollbacks != 1 || hooks != 0 {
				t.Errorf("outcome=%+v calls=%d commits=%d rollbacks=%d hooks=%d", out, calls, d.commits, d.rollbacks, hooks)
			}
			for _, cause := range []error{d.failure, tc.bodyErr, tc.rollbackErr} {
				if cause != nil && !errors.Is(out.Err, cause) {
					t.Errorf("missing %v in %v", cause, out.Err)
				}
			}
			if tc.sqlServer {
				for _, q := range d.statements {
					if strings.HasPrefix(strings.ToUpper(q), "RELEASE ") {
						t.Errorf("unexpected SQL Server release: %s", q)
					}
				}
			}
		})
	}
}

type beginFailureDriver struct {
	outcomeDriver
	attempted, alwaysFail bool
}

func (d *beginFailureDriver) Connect(context.Context) (driver.Conn, error) { return d, nil }

func (d *beginFailureDriver) Begin() (driver.Tx, error) {
	if !d.attempted || d.alwaysFail {
		d.attempted = true
		return nil, driver.ErrBadConn
	}
	return d.outcomeDriver.Begin()
}

func TestBeginBadConnection(t *testing.T) {
	for _, tc := range []struct {
		name       string
		alwaysFail bool
		state      data.State
		wantErr    error
		calls      int
	}{
		{"first begin fails", false, data.Committed, nil, 1},
		{"every begin fails", true, data.NotStarted, driver.ErrBadConn, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &beginFailureDriver{alwaysFail: tc.alwaysFail}
			db := sql.OpenDB(d)
			defer db.Close()
			db.SetMaxOpenConns(1)
			calls, hooks := 0, 0
			out := data.Within(t.Context(), db, func(tx *data.Scope) error {
				calls++
				tx.AfterCommit(func(ctx context.Context) error {
					conn, err := db.Conn(ctx)
					if err != nil {
						return err
					}
					hooks++
					return conn.Close()
				})
				return nil
			})
			if out.State != tc.state || !errors.Is(out.Err, tc.wantErr) {
				t.Errorf("outcome=%+v want %s, %v", out, tc.state, tc.wantErr)
			}
			if calls != tc.calls || hooks != tc.calls || d.commits != tc.calls || d.rollbacks != 0 || db.Stats().InUse != 0 {
				t.Errorf("calls=%d hooks=%d commits=%d rollbacks=%d in use=%d", calls, hooks, d.commits, d.rollbacks, db.Stats().InUse)
			}
		})
	}
}
