package dialects

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/hftest"
)

func TestHFTestCountSQLite(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "count.db"))
	check(t, err)
	defer db.Close()
	_, err = db.ExecContext(ctx, "CREATE TABLE teams (id INTEGER PRIMARY KEY, label TEXT)")
	check(t, err)
	teams, err := database.NewRepositoryFor(database.SQLite, database.Model[team]{
		Table: "teams", Key: "id", Columns: []string{"label"},
		Values: func(row team) []any { return []any{row.Label} },
		Dest:   func(row *team) []any { return []any{&row.ID, &row.Label} },
	})
	check(t, err)
	check(t, teams.Insert(ctx, db, 1, team{Label: "other"}))
	peer, err := db.Conn(ctx)
	check(t, err)
	defer peer.Close()
	q := database.Query{}.Where("label", "=", "test")
	write := func(tx *transaction.Scope) error {
		if err := teams.Insert(ctx, tx, 2, team{Label: "test"}); err != nil {
			return err
		}
		hftest.AssertCount(t, tx, teams, q, 1)
		hftest.AssertCount(t, peer, teams, q, 0)
		return nil
	}
	stop := errors.New("roll back this insert")
	out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		if err := write(tx); err != nil {
			return err
		}
		return stop
	})
	if out.State != transaction.RolledBack || !errors.Is(out.Err, stop) {
		t.Fatal(out)
	}
	hftest.AssertCount(t, peer, teams, q, 0)
	if out = transaction.Within(ctx, db, write); out.State != transaction.Committed || out.Err != nil {
		t.Fatal(out)
	}
	hftest.AssertCount(t, peer, teams, q, 1)
}
