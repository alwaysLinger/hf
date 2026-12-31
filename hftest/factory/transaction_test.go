package factory_test

import (
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"slices"
	"testing"

	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/hftest/factory"
)

// txProbe records transaction.Scope's control statements for one test connection.
// The dialect integration suite checks storage behavior separately.
type txProbe struct {
	statements []string
	fail       string
	cause      error
}

func (p *txProbe) Driver() driver.Driver                        { return p }
func (p *txProbe) Connect(context.Context) (driver.Conn, error) { return p, nil }
func (p *txProbe) Open(string) (driver.Conn, error)             { return p, nil }
func (p *txProbe) Close() error                                 { return nil }
func (p *txProbe) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (p *txProbe) Begin() (driver.Tx, error)                    { return p, p.record("BEGIN") }
func (p *txProbe) Commit() error                                { return p.record("COMMIT") }
func (p *txProbe) Rollback() error                              { return p.record("ROLLBACK") }
func (p *txProbe) ExecContext(_ context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
	return driver.RowsAffected(0), p.record(q)
}

func (p *txProbe) record(q string) error {
	p.statements = append(p.statements, q)
	if q == p.fail {
		return p.cause
	}
	return nil
}

func TestCreateManySavepointFailure(t *testing.T) {
	for _, fail := range []string{"SAVEPOINT hf_1", "ROLLBACK TO SAVEPOINT hf_1", "RELEASE SAVEPOINT hf_1"} {
		t.Run(fail, func(t *testing.T) {
			p := &txProbe{fail: fail, cause: errors.New("savepoint control failed")}
			db := sql.OpenDB(p)
			defer db.Close()
			ctx := t.Context()
			rejected := errors.New("rejected row")
			rollback := fail == "ROLLBACK TO SAVEPOINT hf_1"
			out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
				tx.AfterCommit(func(context.Context) error { t.Error("unexpected commit hook"); return nil })
				err := factory.CreateMany(ctx, tx.Nested, []int{1}, func(context.Context, *transaction.Scope, int) error {
					if rollback {
						return rejected
					}
					return nil
				})
				if !errors.Is(err, p.cause) {
					t.Fatalf("lost savepoint error: %v", err)
				}
				var row *factory.RowError
				if errors.As(err, &row) != rollback || (rollback && (row.Row != 1 || !errors.Is(err, rejected))) {
					t.Fatalf("unexpected row attribution: %v", err)
				}
				return nil // The caller cannot swallow a failed savepoint operation.
			})
			if out.State != transaction.RolledBack || !errors.Is(out.Err, p.cause) ||
				!slices.Contains(p.statements, "ROLLBACK") || slices.Contains(p.statements, "COMMIT") {
				t.Fatalf("outcome=%+v statements=%v", out, p.statements)
			}
		})
	}
}

func TestCreateManySQLServer(t *testing.T) {
	p := new(txProbe)
	db := sql.OpenDB(p)
	defer db.Close()
	ctx := t.Context()
	rejected := errors.New("duplicate order")
	var attempts, hooks []int
	create := func(_ context.Context, tx *transaction.Scope, id int) error {
		attempts = append(attempts, id)
		tx.AfterCommit(func(context.Context) error { hooks = append(hooks, id); return nil })
		if id == 103 {
			return rejected
		}
		return nil
	}
	out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		err := factory.CreateMany(ctx, tx.NestedSQLServer, []int{101, 102, 103, 104}, create)
		var row *factory.RowError
		if !errors.As(err, &row) || row.Row != 3 || !errors.Is(err, rejected) {
			t.Fatalf("expected third row error, got %v", err)
		}
		return factory.CreateMany(ctx, tx.NestedSQLServer, []int{201}, create)
	})
	want := []string{"BEGIN", "SAVE TRANSACTION hf_1", "ROLLBACK TRANSACTION hf_1", "SAVE TRANSACTION hf_2", "COMMIT"}
	if out.State != transaction.Committed || out.Err != nil || !slices.Equal(p.statements, want) ||
		!slices.Equal(attempts, []int{101, 102, 103, 201}) || !slices.Equal(hooks, []int{201}) {
		t.Fatalf("outcome=%+v statements=%v attempts=%v hooks=%v", out, p.statements, attempts, hooks)
	}
}

func TestCreateManyCommitOutcome(t *testing.T) {
	for _, tc := range []struct {
		name      string
		commitErr error
		hookErr   error
		state     transaction.State
		hooks     int
	}{
		{"lost reply", driver.ErrBadConn, nil, transaction.Unknown, 0},
		{"observer failed", nil, errors.New("observer failed"), transaction.Committed, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &txProbe{fail: "COMMIT", cause: tc.commitErr}
			db := sql.OpenDB(p)
			defer db.Close()
			ctx := t.Context()
			var attempts, hooks int
			out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
				return factory.CreateMany(ctx, tx.Nested, []int{1, 2}, func(_ context.Context, s *transaction.Scope, id int) error {
					attempts++
					s.AfterCommit(func(context.Context) error {
						hooks++
						if id == 1 {
							return tc.hookErr
						}
						return nil
					})
					return nil
				})
			})
			want := []string{"BEGIN", "SAVEPOINT hf_1", "RELEASE SAVEPOINT hf_1", "COMMIT"}
			if out.State != tc.state || !errors.Is(out.Err, cmp.Or(tc.commitErr, tc.hookErr)) ||
				!slices.Equal(p.statements, want) || attempts != 2 || hooks != tc.hooks {
				t.Fatalf("outcome=%+v statements=%v attempts=%d hooks=%d", out, p.statements, attempts, hooks)
			}
		})
	}
}
