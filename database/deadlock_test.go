package database_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
)

// This is not the driver type even though its name, code and text match.
type MySQLError struct{ Number uint16 }

func (e *MySQLError) Error() string { return (&mysql.MySQLError{Number: e.Number}).Error() }

func TestMySQLDeadlockInvalidation(t *testing.T) {
	deadlock := &mysql.MySQLError{Number: 1213}
	wrapped := fmt.Errorf("write: %w", deadlock)
	other := &MySQLError{Number: 1213}
	for _, tc := range []struct {
		name  string
		err   error
		abort bool
	}{
		{"driver", deadlock, true},
		{"single", wrapped, true},
		{"nested", fmt.Errorf("db: %w", wrapped), true},
		{"joined", errors.Join(other, wrapped), true},
		{"joined first", fmt.Errorf("both: %w %w", deadlock, other), true},
		{"duplicate", &mysql.MySQLError{Number: 1062, Message: deadlock.Error()}, false},
		{"same name and code", other, false},
		{"same text", errors.New(deadlock.Error()), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &savepointDriver{failPrefix: "UPDATE", failure: tc.err}
			raw := sql.OpenDB(d)
			defer raw.Close()
			db, err := database.New(raw)
			if err != nil {
				t.Fatal(err)
			}
			hooks := 0
			out := db.Within(t.Context(), func(s *transaction.Scope) error {
				s.AfterCommit(func(context.Context) error { hooks++; return nil })
				if _, err := s.ExecContext(t.Context(), "UPDATE"); err != tc.err {
					t.Fatal("statement error lost", err)
				}
				if tc.abort {
					checkScopeBlocked(t, s, d)
					return nil
				}
				_, err := s.ExecContext(t.Context(), "INSERT")
				return err
			})
			if tc.abort {
				if out.State != transaction.RolledBack || !errors.Is(out.Err, deadlock) || d.commits != 0 || d.rollbacks != 1 || hooks != 0 {
					t.Fatalf("expected one rollback, got %+v hooks=%d", out, hooks)
				}
			} else if out.State != transaction.Committed || out.Err != nil || d.commits != 1 || d.rollbacks != 0 || hooks != 1 {
				t.Fatalf("unexpected abort: %+v hooks=%d", out, hooks)
			}
		})
	}
}
