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

	"github.com/hyperf/hf/database/transaction"
	"github.com/hyperf/hf/orm"
)

func TestDirty(t *testing.T) {
	repo, err := entries("entries")
	if err != nil {
		t.Fatal(err)
	}
	m, err := orm.New(repo, options())
	if err != nil {
		t.Fatal(err)
	}
	first := entry{ID: 1, Parent: 9, Title: "中文", Attr: orm.JSON[[]int]{Data: []int{1}, Valid: true}}
	next := first
	next.Attr.Data = slices.Clone(first.Attr.Data)
	if dirty, err := m.Dirty(first, next); err != nil || len(dirty) != 0 {
		t.Fatal(dirty, err)
	}
	next.Attr.Data[0] = 2
	next.Title = ""
	next.Parent = 0
	if dirty, err := m.Dirty(first, next); err != nil || !slices.Equal(dirty, []string{"attr", "parent_id", "title"}) {
		t.Fatal(dirty, err)
	}
	if err = m.UpdateDirty(t.Context(), nil, first, next); err == nil {
		t.Fatal("missing transaction")
	}
	for _, bad := range []entry{{ID: 2}, {ID: 1, Removed: sql.NullTime{Valid: true}}} {
		if _, err = m.Dirty(first, bad); err == nil {
			t.Fatal("invalid change", bad)
		}
	}
}

func TestLiveDirty(t *testing.T) {
	if os.Getenv("M10_LIVE") != "1" {
		t.Skip("requires disposable MySQL")
	}
	ctx := t.Context()
	opt := options()
	var log []orm.Event
	var commits []entry
	veto := errors.New("veto")
	opt.On = func(_ context.Context, e orm.Event, v *entry) error {
		log = append(log, e)
		if e == orm.Saving && v.Title == "fill" {
			v.Title = "filled"
		}
		if e == orm.Updating {
			switch v.Title {
			case "revert":
				v.Title = "original"
			case "wrong-key":
				v.ID = 2
			case "wrong-delete":
				v.Removed.Valid = true
			case "filled":
				v.Parent = 31
			}
		}
		if e == orm.Updated && v.Title == "reject" {
			return veto
		}
		return nil
	}
	opt.AfterCommit = func(_ context.Context, e orm.Event, v entry) error {
		if e == orm.Updated {
			commits = append(commits, v)
		}
		return nil
	}
	db, m := fixture(t, opt)
	first := entry{ID: 1, Parent: 10, Title: "original"}
	commit := func(fn func(*transaction.Scope) error) {
		t.Helper()
		out := transaction.Within(ctx, db, fn)
		if out.Err != nil || out.State != transaction.Committed {
			t.Fatal(out)
		}
	}
	commit(func(tx *transaction.Scope) error { return m.Create(ctx, tx, first) })
	stale, err := m.Find(ctx, db, 1)
	if err != nil {
		t.Fatal(err)
	}
	other := first
	other.Parent = 20
	commit(func(tx *transaction.Scope) error { return m.Update(ctx, tx, other) })
	log, commits = nil, nil
	commit(func(tx *transaction.Scope) error { return m.UpdateDirty(ctx, tx, stale, stale) })
	if !slices.Equal(log, []orm.Event{orm.Saving, orm.Saved}) || len(commits) != 0 {
		t.Fatal(log, commits)
	}
	log = nil
	commit(func(tx *transaction.Scope) error {
		changed := stale
		changed.Title = "revert"
		return m.UpdateDirty(ctx, tx, stale, changed)
	})
	if !slices.Equal(log, []orm.Event{orm.Saving, orm.Updating, orm.Saved}) || len(commits) != 0 {
		t.Fatal(log, commits)
	}
	commit(func(tx *transaction.Scope) error {
		for _, name := range []string{"wrong-key", "wrong-delete", "reject"} {
			changed := stale
			changed.Title = name
			err := m.UpdateDirty(ctx, tx, stale, changed)
			if err == nil || name == "reject" && !errors.Is(err, veto) {
				return fmt.Errorf("missed veto %s: %v", name, err)
			}
		}
		row, err := m.Find(ctx, tx, 1)
		if err != nil || row.Title != "original" || row.Parent != 20 {
			return fmt.Errorf("rollback: %+v %v", row, err)
		}
		changed := stale
		changed.Title = "new"
		if err = m.UpdateDirty(ctx, tx, stale, changed); err != nil {
			return err
		}
		if len(commits) > 0 {
			return errors.New("premature after-commit")
		}
		return nil
	})
	if len(commits) != 1 || commits[0].Parent != 20 || commits[0].Title != "new" {
		t.Fatal(commits)
	}
	merged, err := m.Find(ctx, db, 1)
	if err != nil || merged.Parent != 20 || merged.Title != "new" {
		t.Fatal(merged, err)
	}
	modified := merged
	modified.Title = "fill"
	commit(func(tx *transaction.Scope) error { return m.UpdateDirty(ctx, tx, merged, modified) })
	if len(commits) != 2 || commits[1].Title != "filled" || commits[1].Parent != 31 {
		t.Fatal(commits)
	}
	commit(func(tx *transaction.Scope) error { return m.Delete(ctx, tx, 1) })
	out := transaction.Within(ctx, db, func(tx *transaction.Scope) error { return m.WithDeleted().UpdateDirty(ctx, tx, merged, modified) })
	if out.State != transaction.RolledBack || !errors.Is(out.Err, sql.ErrNoRows) || len(commits) != 2 {
		t.Fatal(out, commits)
	}
	t.Log("stale snapshot preserved parent=20, clean save skipped UPDATE events, veto rolled back, merged after-commit row and tombstone guard passed")

	// Hold the first transaction's read snapshot while another connection
	// commits its change. The writer must not reapply the stale parent_id.
	first.ID = 2
	commit(func(tx *transaction.Scope) error { return m.Create(ctx, tx, first) })
	commit(func(a *transaction.Scope) error {
		before, err := m.Find(ctx, a, 2)
		if err != nil {
			return err
		}
		moved := before
		moved.Parent = 45
		out := transaction.Within(ctx, db, func(b *transaction.Scope) error { return m.UpdateDirty(ctx, b, before, moved) })
		if out.Err != nil || out.State != transaction.Committed {
			return fmt.Errorf("second writer: %v", out)
		}
		edited := before
		edited.Title = "updated"
		return m.UpdateDirty(ctx, a, before, edited)
	})
	row, err := m.Find(ctx, db, 2)
	if err != nil || row.Parent != 45 || row.Title != "updated" || len(commits) != 4 || commits[3].Parent != 45 {
		t.Fatal(row, err, commits)
	}
	t.Log("overlapping MySQL transactions preserved both changes on independent columns")
}

func TestHyperfDirty(t *testing.T) {
	if os.Getenv("M10_PHP") != "1" {
		t.Skip("requires isolated PHP and MySQL")
	}
	home := os.Getenv("HYPERF_PHP_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("missing absolute PHP runtime")
	}
	ctx := t.Context()
	raw, err := exec.CommandContext(ctx, filepath.Join(home, "bin", "php"), "-d", "swoole.use_shortname=Off", "testdata/dirty.php").CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	var ref struct {
		Dirty  []string
		Log    []orm.Event
		Parent int
		Title  string
	}
	if err = json.Unmarshal(raw, &ref); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	var log []orm.Event
	opt := options()
	opt.On = func(_ context.Context, e orm.Event, _ *entry) error {
		if e != orm.Retrieved {
			log = append(log, e)
		}
		return nil
	}
	db, m := fixture(t, opt)
	first := entry{ID: 1, Parent: 10, Title: "original"}
	other := first
	other.Parent = 20
	next := first
	next.Title = "中文"
	dirty, err := m.Dirty(first, next)
	if err != nil || !slices.Equal(dirty, []string{"title"}) || !slices.Equal(dirty, ref.Dirty) {
		t.Fatal(dirty, err, string(raw))
	}
	out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		if err := m.Create(ctx, tx, first); err != nil {
			return err
		}
		if err := m.Update(ctx, tx, other); err != nil {
			return err
		}
		log = nil
		if err := m.UpdateDirty(ctx, tx, first, first); err != nil {
			return err
		}
		return m.UpdateDirty(ctx, tx, first, next)
	})
	if out.State != transaction.Committed || out.Err != nil {
		t.Fatal(out)
	}
	row, err := m.Find(ctx, db, 1)
	if err != nil || row.Title != "中文" || row.Parent != 20 || row.Parent != ref.Parent || row.Title != ref.Title || len(log) != 6 || !slices.Equal(log, ref.Log) {
		t.Fatal(row, err, log, string(raw))
	}
	t.Logf("Hyperf and Go: dirty title only, 6 clean and changed save events, untouched parent=20; PHP %s", raw)
}
