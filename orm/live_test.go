package orm_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hyperf/hf/database"
	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/interop/orderstore"
	"github.com/hyperf/hf/orm"
)

type entry struct {
	ID, Parent int
	Title      string
	Attr       orm.JSON[[]int]
	Removed    sql.NullTime
}

func entryID(v entry) int  { return v.ID }
func parentID(v entry) int { return v.Parent }

func entries(name string) (database.Repository[entry], error) {
	return database.NewRepository(database.Model[entry]{
		Table: name, Key: "id", Columns: []string{"parent_id", "title", "attr", "deleted_at"},
		Values: func(v entry) []any { return []any{v.Parent, v.Title, v.Attr, v.Removed} },
		Dest:   func(v *entry) []any { return []any{&v.ID, &v.Parent, &v.Title, &v.Attr, &v.Removed} },
	})
}

func options() orm.Options[entry, int] {
	return orm.Options[entry, int]{
		Key: entryID, DeletedAt: "deleted_at", Deleted: func(v entry) bool { return v.Removed.Valid },
		Mark: func(v *entry, at *time.Time) {
			v.Removed = sql.NullTime{}
			if at != nil {
				v.Removed = sql.NullTime{Valid: true, Time: *at}
			}
		},
	}
}

func fixture(t *testing.T, opt orm.Options[entry, int]) (*sql.DB, orm.Model[entry, int]) {
	t.Helper()
	db, closeDB, err := orderstore.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := closeDB(); err != nil {
			t.Error(err)
		}
	})
	table := fmt.Sprintf("hf_orm_%d", time.Now().UnixNano())
	if _, err = db.ExecContext(t.Context(), "CREATE TABLE "+table+" (id INT PRIMARY KEY,parent_id INT NOT NULL,title VARCHAR(40),attr JSON,deleted_at DATETIME(6) NULL) ENGINE=InnoDB"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := db.ExecContext(ctx, "DROP TABLE "+table); err != nil {
			t.Error(err)
		}
	})
	repo, err := entries(table)
	if err != nil {
		t.Fatal(err)
	}
	m, err := orm.New(repo, opt)
	if err != nil {
		t.Fatal(err)
	}
	return db, m
}

func TestHyperfModel(t *testing.T) {
	if os.Getenv("M9_PHP") != "1" {
		t.Skip("requires isolated PHP and MySQL")
	}
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("missing absolute Hyperf runtime path")
	}
	ctx := t.Context()
	raw, err := exec.CommandContext(ctx, filepath.Join(home, "bin", "php"), "-d", "swoole.use_shortname=Off", "testdata/reference.php").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	var ref struct {
		Log             []orm.Event
		Hidden, Visible bool
	}
	if err = json.Unmarshal(raw, &ref); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	var events []orm.Event
	opt := options()
	opt.On = func(_ context.Context, e orm.Event, _ *entry) error { events = append(events, e); return nil }
	db, m := fixture(t, opt)
	var hidden, visible bool
	out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		if err := m.Create(ctx, tx, entry{ID: 1, Title: "original"}); err != nil {
			return err
		}
		if err := m.Update(ctx, tx, entry{ID: 1, Title: "updated"}); err != nil {
			return err
		}
		if err := m.Delete(ctx, tx, 1); err != nil {
			return err
		}
		rows, err := m.List(ctx, tx, database.Query{})
		if err != nil {
			return err
		}
		hidden = len(rows) == 0
		return m.Restore(ctx, tx, 1)
	})
	if out.Err != nil || out.State != transaction.Committed {
		t.Fatal(out)
	}
	if len(events) != 16 || !slices.Equal(events, ref.Log) {
		t.Fatalf("Go %v PHP %s", events, raw)
	}
	rows, err := m.List(ctx, db, database.Query{})
	visible = len(rows) == 1 && rows[0].Title == "updated"
	if err != nil || !visible || !hidden || !ref.Visible || !ref.Hidden {
		t.Fatal(rows, err, string(raw))
	}
	t.Logf("Hyperf and Go: 16 write events, tombstone hidden then restored; PHP %s", raw)
}

type counted struct {
	*sql.DB
	n int
}

func (c *counted) QueryContext(ctx context.Context, q string, a ...any) (*sql.Rows, error) {
	c.n++
	return c.DB.QueryContext(ctx, q, a...)
}

func TestLiveORM(t *testing.T) {
	if os.Getenv("M9_LIVE") != "1" {
		t.Skip("requires disposable MySQL")
	}
	ctx := t.Context()
	refused := errors.New("veto")
	var committed []orm.Event
	opt := options()
	opt.On = func(_ context.Context, e orm.Event, v *entry) error {
		if e == orm.Creating && v.ID == 7 || e == orm.Created && v.ID == 8 {
			return refused
		}
		if e == orm.Saving && v.Title == "" {
			v.Title = "default"
		}
		return nil
	}
	opt.AfterCommit = func(_ context.Context, e orm.Event, v entry) error {
		committed = append(committed, e)
		if v.ID == 9 {
			return refused
		}
		return nil
	}
	db, m := fixture(t, opt)
	first := entry{ID: 1, Parent: 10, Attr: orm.JSON[[]int]{Data: []int{1, 2}, Valid: true}}
	out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		if err := m.Create(ctx, tx, first); err != nil {
			return err
		}
		return refused
	})
	if !errors.Is(out.Err, refused) || out.State != transaction.RolledBack || len(committed) != 0 {
		t.Fatal(out, committed)
	}
	out = transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		for _, id := range []int{7, 8} {
			if err := m.Create(ctx, tx, entry{ID: id}); !errors.Is(err, refused) {
				return fmt.Errorf("veto result: %v", err)
			}
		}
		for _, v := range []entry{first, {ID: 2, Parent: 10}, {ID: 3, Parent: 11}, {ID: 4, Parent: 12}} {
			if err := m.Create(ctx, tx, v); err != nil {
				return err
			}
		}
		if len(committed) != 0 {
			return errors.New("premature after commit")
		}
		return m.Delete(ctx, tx, 1)
	})
	if out.Err != nil || !slices.Equal(committed, []orm.Event{orm.Created, orm.Created, orm.Created, orm.Created, orm.Deleted}) {
		t.Fatal(out, committed)
	}
	if _, err := m.Find(ctx, db, 1); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	row, err := m.WithDeleted().Find(ctx, db, 1)
	if err != nil || !row.Removed.Valid || row.Title != "default" || !row.Attr.Valid || !slices.Equal(row.Attr.Data, []int{1, 2}) {
		t.Fatal(row, err)
	}
	rows, err := m.List(ctx, db, database.Query{}.Page(1, 0))
	if err != nil || len(rows) != 1 || rows[0].ID != 2 {
		t.Fatal(rows, err)
	}
	rows, err = m.WithDeleted().List(ctx, db, database.Query{})
	if err != nil || len(rows) != 4 {
		t.Fatal("veto leaked", rows, err)
	}
	out = transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		if err := m.Update(ctx, tx, first); !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("updated deleted row: %v", err)
		}
		return m.Restore(ctx, tx, 1)
	})
	if out.Err != nil || committed[len(committed)-1] != orm.Restored {
		t.Fatal(out)
	}
	t.Log("pre/post SQL veto, savepoints, rollback, post-commit events, JSON column, soft delete scope and restore passed")

	c := &counted{DB: db}
	ids := []int{10, 11, 12, 13, 10}
	owner := orm.Batch[int](c, m, "parent_id")
	byID := orm.Batch[int](c, m, "id")
	one, err := orm.HasOne(ctx, []int{11, 12, 13}, owner, parentID)
	if err != nil || c.n != 1 || len(one) != 2 || one[11].ID != 3 {
		t.Fatal(c.n, one, err)
	}
	many, err := orm.HasMany(ctx, ids, owner, parentID)
	if err != nil || c.n != 2 || len(many[10]) != 2 || many[13] == nil || len(many[13]) != 0 {
		t.Fatal(c.n, many, err)
	}
	// Owners 10 and 11 share target 2. The tombstone for target 4
	// is filtered by the target model, not by the pivot loader.
	out = transaction.Within(ctx, db, func(tx *transaction.Scope) error { return m.Delete(ctx, tx, 4) })
	if out.Err != nil {
		t.Fatal(out)
	}
	table := fmt.Sprintf("hf_links_%d", time.Now().UnixNano())
	if _, err = db.ExecContext(ctx, "CREATE TABLE "+table+" (id INT PRIMARY KEY,owner_id INT NOT NULL,target_id INT NOT NULL) ENGINE=InnoDB"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := db.ExecContext(cleanup, "DROP TABLE "+table); err != nil {
			t.Error(err)
		}
	})
	if _, err = db.ExecContext(ctx, "INSERT INTO "+table+" VALUES (1,10,1),(2,10,2),(3,11,2),(4,11,4)"); err != nil {
		t.Fatal(err)
	}
	type link struct{ ID, Owner, Target int }
	links, err := database.NewRepository(database.Model[link]{
		Table: table, Key: "id", Columns: []string{"owner_id", "target_id"},
		Values: func(v link) []any { return []any{v.Owner, v.Target} },
		Dest:   func(v *link) []any { return []any{&v.ID, &v.Owner, &v.Target} },
	})
	if err != nil {
		t.Fatal(err)
	}
	tags, err := orm.ManyToMany(ctx, ids, orm.Batch[int](c, links, "owner_id"), func(v link) (int, int) { return v.Owner, v.Target }, byID, entryID)
	if err != nil || c.n != 4 || len(tags[10]) != 2 || tags[10][0].ID != 1 || tags[10][1].ID != 2 || len(tags[11]) != 1 || tags[11][0].ID != 2 || len(tags[12]) != 0 {
		t.Fatal(c.n, tags, err)
	}
	t.Log("association queries: hasOne=1 hasMany=1 manyToMany=2 for multiple owners")
	out = transaction.Within(ctx, db, func(tx *transaction.Scope) error { return m.Create(ctx, tx, entry{ID: 9}) })
	if out.State != transaction.Committed || !errors.Is(out.Err, refused) {
		t.Fatal(out)
	}
	if _, err = m.Find(ctx, db, 9); err != nil {
		t.Fatal(err)
	}
	t.Log("after-commit error preserved committed row")
}
