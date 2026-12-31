package dialects

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/orm"
	"github.com/mattn/go-sqlite3"
)

func TestTransactionConflictSQLite(t *testing.T) {
	repo, err := database.NewRepositoryFor(database.SQLite, database.Model[team]{
		Table: "teams", Key: "id", Columns: []string{"label"},
		Values: func(v team) []any { return []any{v.Label} },
		Dest:   func(v *team) []any { return []any{&v.ID, &v.Label} },
	})
	check(t, err)
	model, err := orm.New(repo, orm.Options[team, int64]{Key: func(v team) int64 { return v.ID }})
	check(t, err)
	stop := errors.New("abort outer operation")
	for _, tc := range []struct {
		name, policy string
		outerErr     error
		state        transaction.State
	}{
		{"recover", "ABORT", nil, transaction.Committed},
		{"abort_outer", "ABORT", stop, transaction.RolledBack},
		{"lost_transaction", "ROLLBACK", stop, transaction.Unknown},
		{"swallowed_error", "ROLLBACK", nil, transaction.Unknown},
	} {
		for _, path := range []string{"model", "exec", "scan", "next"} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				ctx := t.Context()
				db, peer := factorySQLite(t, "CREATE TABLE teams (id INTEGER PRIMARY KEY, label TEXT UNIQUE ON CONFLICT "+tc.policy+")")
				hooks := 0
				out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
					_, err := tx.ExecContext(ctx, "INSERT INTO teams VALUES (1,'before')")
					check(t, err)
					tx.AfterCommit(func(context.Context) error { hooks++; return nil })
					// Both policies report the same unique constraint error. Only
					// ROLLBACK ends the transaction, even without a savepoint.
					const duplicate = "INSERT INTO teams VALUES (2,'before')"
					var conflict error
					switch path {
					case "model":
						conflict = model.Create(ctx, tx, team{2, "before"})
					case "exec":
						_, conflict = tx.ExecContext(ctx, duplicate)
					case "scan":
						row := tx.QueryRowContext(ctx, duplicate+" RETURNING id")
						// SQLite defers the insert until Scan or Next. An intervening
						// statement must not mask a rollback that has not happened yet.
						_, err := tx.ExecContext(ctx, "SELECT 1")
						check(t, err)
						var id int64
						conflict = row.Scan(&id)
					case "next":
						rows, err := tx.QueryContext(ctx, duplicate+" RETURNING id")
						check(t, err)
						_, err = tx.ExecContext(ctx, "SELECT 1")
						check(t, err)
						if rows.Next() {
							rows.Close()
							t.Fatal("duplicate insert returned a row")
						}
						conflict = rows.Err()
					}
					var cause sqlite3.Error
					if !errors.As(conflict, &cause) || cause.ExtendedCode != sqlite3.ErrConstraintUnique {
						t.Fatal("expected duplicate label", conflict)
					}
					_, writeErr := tx.ExecContext(ctx, "INSERT INTO teams VALUES (3,'after')")
					rows, queryErr := tx.QueryContext(ctx, "SELECT id FROM teams")
					if queryErr == nil {
						check(t, rows.Close())
					}
					var count int
					scanErr := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM teams").Scan(&count)
					if tc.policy == "ROLLBACK" {
						if writeErr == nil || queryErr == nil || scanErr == nil {
							t.Errorf("SQL after rollback: exec=%v query=%v scan=%v", writeErr, queryErr, scanErr)
						}
					} else if writeErr != nil || queryErr != nil || scanErr != nil || count != 2 {
						t.Errorf("local recovery: exec=%v query=%v scan=%v count=%d", writeErr, queryErr, scanErr, count)
					}
					// An auto-committed write is visible before Within even returns.
					check(t, peer.QueryRowContext(ctx, "SELECT COUNT(*) FROM teams").Scan(&count))
					if count != 0 || hooks != 0 {
						t.Errorf("before return: visible rows=%d hooks=%d", count, hooks)
					}
					return tc.outerErr
				})
				if out.State != tc.state || (out.Err == nil) != (tc.state == transaction.Committed) {
					t.Errorf("outcome=%v want %s", out, tc.state)
				}
				if tc.outerErr != nil && !errors.Is(out.Err, tc.outerErr) {
					t.Errorf("missing outer error in %v", out.Err)
				}
				got, err := repo.List(ctx, peer, database.Query{}.OrderBy("id", false))
				check(t, err)
				var want []team
				wantHooks := 0
				if tc.state == transaction.Committed {
					want = []team{{1, "before"}, {3, "after"}}
					wantHooks = 1
				}
				if !slices.Equal(got, want) || hooks != wantHooks {
					t.Fatalf("rows=%v hooks=%d want rows=%v hooks=%d", got, hooks, want, wantHooks)
				}
			})
		}
	}
}
