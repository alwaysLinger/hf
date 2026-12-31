package dialects

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/hftest/factory"
	"github.com/hyperf/hf/orm"
)

func factorySQLite(t *testing.T, ddl string) (*sql.DB, *sql.Conn) {
	t.Helper()
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "factory.db"))
	check(t, err)
	t.Cleanup(func() { db.Close() })
	_, err = db.ExecContext(t.Context(), ddl)
	check(t, err)
	// Hold this connection out of the pool so it cannot become the writer.
	peer, err := db.Conn(t.Context())
	check(t, err)
	t.Cleanup(func() { peer.Close() })
	return db, peer
}

func TestFactorySQLite(t *testing.T) {
	veto := errors.New("rejected after insert")
	hookFailure := errors.New("notification failed")
	for _, tc := range []struct {
		name    string
		veto    bool
		hookErr error
	}{
		{"success", false, nil},
		{"observer_veto", true, nil},
		{"after_commit_error", false, hookFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, peer := factorySQLite(t, "CREATE TABLE teams (id INTEGER PRIMARY KEY, label TEXT NOT NULL)")
			repo, err := database.NewRepositoryFor(database.SQLite, database.Model[team]{
				Table: "teams", Key: "id", Columns: []string{"label"},
				Values: func(v team) []any { return []any{v.Label} },
				Dest:   func(v *team) []any { return []any{&v.ID, &v.Label} },
			})
			check(t, err)
			var inserted, hooks []team
			model, err := orm.New(repo, orm.Options[team, int64]{
				Key: func(v team) int64 { return v.ID },
				On: func(_ context.Context, event orm.Event, v *team) error {
					if event == orm.Created {
						inserted = append(inserted, *v)
						if tc.veto && v.ID == 103 {
							return veto
						}
					}
					return nil
				},
				AfterCommit: func(_ context.Context, _ orm.Event, v team) error {
					hooks = append(hooks, v)
					if v.ID == 102 {
						return tc.hookErr
					}
					return nil
				},
			})
			check(t, err)
			base := factory.New(func(id uint64) team { return team{int64(id), "control"} })
			rows, err := base.State(func(v *team) { v.Label = "batch" }).MakeMany(101, 3)
			check(t, err)
			out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
				if err := model.Create(ctx, tx, base.Make(1)); err != nil {
					return err
				}
				err := factory.CreateMany(ctx, tx.Nested, rows, model.Create)
				if len(hooks) != 0 {
					t.Fatal("hooks ran before commit", hooks)
				}
				if !tc.veto {
					return err
				}
				var row *factory.RowError
				if !errors.As(err, &row) || row.Row != 3 || !errors.Is(err, veto) {
					t.Fatal("expected row 3 observer failure", err)
				}
				return nil // Commit the earlier write despite the rejected batch.
			})
			if out.State != transaction.Committed || !errors.Is(out.Err, tc.hookErr) {
				t.Fatal(out)
			}
			want := []team{{1, "control"}, {101, "batch"}, {102, "batch"}, {103, "batch"}}
			if !slices.Equal(inserted, want) {
				t.Fatal("insert attempts", inserted)
			}
			if tc.veto {
				want = want[:1]
			}
			got, err := repo.List(ctx, peer, database.Query{}.OrderBy("id", false))
			check(t, err)
			if !slices.Equal(got, want) || !slices.Equal(hooks, want) {
				t.Fatalf("rows=%v hooks=%v want=%v", got, hooks, want)
			}
		})
	}
}

func TestFactoryCompositeKeySQLite(t *testing.T) {
	ctx := t.Context()
	db, peer := factorySQLite(t, "CREATE TABLE ledger (kind TEXT, event_id TEXT, PRIMARY KEY(kind,event_id))")
	type entry struct{ kind, id string }
	var insertErr error
	create := func(ctx context.Context, tx *transaction.Scope, e entry) error {
		_, insertErr = tx.ExecContext(ctx, "INSERT INTO ledger VALUES (?,?)", e.kind, e.id)
		return insertErr
	}
	rows := []entry{{"payment", "a"}, {"refund", "a"}, {"payment", "a"}}
	out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		if err := create(ctx, tx, entry{"payment", "control"}); err != nil {
			return err
		}
		err := factory.CreateMany(ctx, tx.Nested, rows, create)
		var row *factory.RowError
		if insertErr == nil || !errors.As(err, &row) || row.Row != 3 || !errors.Is(err, insertErr) {
			t.Fatal("expected duplicate on row 3", err)
		}
		return nil
	})
	if out.State != transaction.Committed || out.Err != nil {
		t.Fatal(out)
	}
	var count int
	var id string
	check(t, peer.QueryRowContext(ctx, "SELECT COUNT(*), MIN(event_id) FROM ledger").Scan(&count, &id))
	if count != 1 || id != "control" {
		t.Fatal("ledger after batch conflict", count, id)
	}
}
