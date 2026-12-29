package database

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
)

func TestTransactionalPlan(t *testing.T) {
	plan := []Migration{
		{1, "CREATE TABLE t (id BIGINT PRIMARY KEY);", "DROP TABLE t"},
		{3, "ALTER TABLE t ADD COLUMN title TEXT", ""},
		{math.MaxInt64, "create UNIQUE index idx ON t (title)", "drop index idx"},
	}
	for _, dialect := range []Dialect{PostgreSQL, SQLite} {
		if err := transactionalPlan(dialect, "history", plan); err != nil {
			t.Fatal(err)
		}
		for _, statement := range []string{
			"BEGIN", "EnD", "COMMIT;", "ROLLBACK", "SAVEPOINT foo", "RELEASE foo",
			"-- x\nCOMMIT", "/* ddl */ COMMIT", "CREATE TABLE foo (id int); COMMIT",
			"CREATE TABLE foo (id int);;", "DROP INDEX idx; BEGIN;", "drop table t\x00;",
			"ALTER SYSTEM RESET ALL", "ATTACH DATABASE 'tmp' AS foo", "INSERT INTO t VALUES (1)",
		} {
			for _, m := range []Migration{{1, statement, ""}, {1, plan[0].Up, statement}} {
				if err := transactionalPlan(dialect, "history", []Migration{m}); err == nil {
					t.Fatalf("%s accepted %q", dialect, statement)
				}
			}
		}
		for _, invalid := range [][]Migration{
			{{0, plan[0].Up, ""}}, {plan[1], plan[0]}, {plan[0], plan[0]}, {{math.MaxInt64 + 1, plan[0].Up, ""}},
		} {
			if transactionalPlan(dialect, "history", invalid) == nil {
				t.Fatal("invalid versions accepted", invalid)
			}
		}
	}
	if transactionalPlan(PostgreSQL, strings.Repeat("a", 64), plan) == nil || transactionalPlan(SQLite, "db.history", nil) == nil {
		t.Fatal("unsafe or truncated name")
	}
	db := &Database{}
	for _, call := range []func(context.Context, Dialect, string, []Migration) error{db.MigrateFor, db.RollbackFor} {
		for _, dialect := range []Dialect{SQLServer, Dialect("unknown")} {
			if call(t.Context(), dialect, "history", plan) == nil {
				t.Fatal("unsupported dialect")
			}
		}
		if err := call(t.Context(), MySQL, "invalid.name", plan); err == nil || err.Error() != "database: invalid history table" {
			t.Fatal("MySQL error", err)
		}
	}
	busy := errors.New("database is locked")
	if err := migrationLockError(SQLite, busy); !errors.Is(err, ErrMigrationBusy) || !errors.Is(err, busy) {
		t.Fatal(err)
	}
	t.Log("signed versions, ordered plans, dialect guard and single-statement DDL validation passed")
}
