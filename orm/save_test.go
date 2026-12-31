package orm_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/interop/orderstore"
	"github.com/hyperf/hf/orm"
)

func TestM22SaveGuards(t *testing.T) {
	edit, err := trackingModel(t).Track(entry{ID: 1}, cloneEntry)
	if err != nil {
		t.Fatal(err)
	}
	if err := edit.Replace(entry{ID: 1, Title: "local"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := edit.Save(ctx, new(transaction.Scope)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := edit.Save(t.Context(), nil); err == nil {
		t.Fatal("accepted nil transaction")
	}
	for _, keep := range []func(*entry, entry){
		func(dst *entry, src entry) { dst.ID++ },
		func(dst *entry, src entry) { dst.Title = "invented" },
	} {
		if err := edit.SaveExcept(t.Context(), new(transaction.Scope), keep); err == nil {
			t.Fatal("invalid projection")
		}
	}
	if edit.Original().Title != "" || edit.Current().Title != "local" || edit.WasChanged() || !edit.IsDirty("title") {
		t.Fatal(edit.Changes(), edit.Dirty())
	}
}

type editRow struct {
	ID, Parent, Peer int
	Title, Label     string
}

func TestM22SaveMySQL(t *testing.T) {
	if os.Getenv("M22_LIVE") != "1" {
		t.Skip("requires disposable MySQL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, closeDB, err := orderstore.Open()
	check(err)
	defer func() {
		if err := closeDB(); err != nil {
			t.Error(err)
		}
	}()
	table := fmt.Sprintf("hf_edit_%d", time.Now().UnixNano())
	_, err = db.ExecContext(ctx, "CREATE TABLE "+table+" (id INT PRIMARY KEY, parent_id INT NOT NULL, peer INT NOT NULL, "+
		"title VARCHAR(50) NOT NULL, display_name VARCHAR(100) GENERATED ALWAYS AS (CONCAT(title,':',parent_id)) STORED) ENGINE=InnoDB")
	check(err)
	defer func() {
		if _, err := db.ExecContext(t.Context(), "DROP TABLE "+table); err != nil {
			t.Error(err)
		}
	}()
	_, err = db.ExecContext(ctx, "INSERT INTO "+table+" (id,parent_id,peer,title) VALUES (1,9,10,'old')")
	check(err)
	repo, err := database.NewRepository(database.Model[editRow]{
		Table: table, Key: "id", Columns: []string{"parent_id", "peer", "title", "display_name"},
		Values: func(v editRow) []any { return []any{v.Parent, v.Peer, v.Title, v.Label} },
		Dest:   func(v *editRow) []any { return []any{&v.ID, &v.Parent, &v.Peer, &v.Title, &v.Label} },
	})
	check(err)
	abort := errors.New("rollback")
	veto := true
	var committed []editRow
	model, err := orm.New(repo, orm.Options[editRow, int]{
		Key: func(v editRow) int { return v.ID },
		On: func(_ context.Context, event orm.Event, v *editRow) error {
			switch event {
			case orm.Saving:
				v.Title = strings.TrimSpace(v.Title)
			case orm.Updating:
				if v.Title == "new" {
					v.Title = "normalized"
				}
			case orm.Updated:
				if veto {
					return abort
				}
			}
			return nil
		},
		AfterCommit: func(_ context.Context, event orm.Event, v editRow) error {
			committed = append(committed, v)
			return nil
		},
	})
	check(err)
	read := func() editRow {
		t.Helper()
		row, err := model.Find(ctx, db, 1)
		check(err)
		return row
	}
	initial := read()
	edit, err := model.Track(initial, func(row editRow) editRow { return row })
	check(err)
	local := initial
	local.Parent, local.Title = 0, " new "
	check(edit.Replace(local))
	save := func(tx *transaction.Scope) error {
		return edit.SaveExcept(ctx, tx, func(dst *editRow, src editRow) { dst.Parent = src.Parent })
	}
	unchanged := func() {
		t.Helper()
		if read() != initial || edit.Original() != initial || edit.Current() != local ||
			len(edit.Dirty()) != 2 || edit.WasChanged() || len(committed) != 0 {
			t.Fatal("leaked save", edit.Original(), edit.Current(), edit.Changes(), committed)
		}
	}
	out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		if !errors.Is(save(tx), abort) {
			return errors.New("expected Updated veto")
		}
		return nil
	})
	check(out.Err)
	unchanged()
	veto = false
	out = transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		if err := save(tx); err != nil {
			return err
		}
		row, err := model.Find(ctx, tx, 1)
		if err != nil || row.Label != "normalized:9" {
			return fmt.Errorf("unexpected staged row %v: %v", row, err)
		}
		return abort
	})
	if out.State != transaction.RolledBack || !errors.Is(out.Err, abort) {
		t.Fatal(out)
	}
	unchanged()
	out = transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		// Establish a snapshot, then commit a peer edit on a second connection.
		if _, err := model.Find(ctx, tx, 1); err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, "UPDATE "+table+" SET peer=11 WHERE id=1"); err != nil {
			return err
		}
		if err := save(tx); err != nil {
			return err
		}
		if edit.Current() != local || edit.Original() != initial || edit.WasChanged() {
			return errors.New("published before commit")
		}
		return nil
	})
	check(out.Err)
	stored := editRow{1, 9, 11, "normalized", "normalized:9"}
	pending := stored
	pending.Parent = 0
	if out.State != transaction.Committed || read() != stored || edit.Original() != stored || edit.Current() != pending ||
		len(committed) != 1 || committed[0] != stored || !maps.Equal(edit.Dirty(), map[string]any{"parent_id": int64(0)}) ||
		!maps.Equal(edit.Changes(), map[string]any{"title": stored.Title, "display_name": stored.Label}) {
		t.Fatal(out, edit.Original(), edit.Current(), edit.Dirty(), edit.Changes(), committed)
	}
	saveAll := func(tx *transaction.Scope) error { return edit.Save(ctx, tx) }
	out = transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		tx.AfterCommit(func(context.Context) error { return abort })
		return saveAll(tx)
	})
	pending.Label = "normalized:0"
	if out.State != transaction.Committed || !errors.Is(out.Err, abort) || read() != pending || edit.Original() != pending ||
		edit.Current() != pending || edit.IsDirty() || edit.WasChanged("title") || !edit.WasChanged("parent_id") || len(committed) != 2 {
		t.Fatal(out, edit.Changes(), edit.Dirty(), committed)
	}
	_, err = db.ExecContext(ctx, "UPDATE "+table+" SET peer=12 WHERE id=1")
	check(err)
	check(transaction.Within(ctx, db, saveAll).Err)
	if edit.Original().Peer != 12 || edit.WasChanged() || edit.IsDirty() || len(committed) != 2 {
		t.Fatal("unexpected no-op", edit.Original(), edit.Changes(), committed)
	}
	out = transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		if err := saveAll(tx); err != nil {
			return err
		}
		later := edit.Current()
		later.Title = "later"
		return edit.Replace(later)
	})
	if out.State != transaction.Committed || out.Err == nil || edit.Current().Title != "later" || !edit.IsDirty("title") {
		t.Fatal("overwrote later edit", out, edit.Current())
	}
	t.Log("M22 MySQL: veto, rollback, second connection, generated value, partial save, observer error, refresh, late edit")
}
