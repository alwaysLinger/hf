package orm_test

import (
	"errors"
	"os"
	"testing"

	"github.com/hyperf/hf/database/transaction"
)

// Tracked only records the editor's state. An outer rollback must not
// advance the editor's baseline, even after a successful UpdateDirty.
func TestLiveM19TrackedCommit(t *testing.T) {
	if os.Getenv("M19_LIVE") != "1" {
		t.Skip("requires isolated MySQL")
	}
	ctx := t.Context()
	db, model := fixture(t, options())
	row := entry{ID: 1, Parent: 8, Title: "before"}
	commit := func(fn func(*transaction.Scope) error) {
		t.Helper()
		if out := transaction.Within(ctx, db, fn); out.Err != nil || out.State != transaction.Committed {
			t.Fatal(out)
		}
	}
	commit(func(tx *transaction.Scope) error { return model.Create(ctx, tx, row) })
	tracked, err := model.Track(row, cloneEntry)
	if err != nil {
		t.Fatal(err)
	}
	next := tracked.Current()
	next.Title = "after"
	if err = tracked.Replace(next); err != nil {
		t.Fatal(err)
	}
	change := func(tx *transaction.Scope) error {
		return model.UpdateDirty(ctx, tx, tracked.Original(), tracked.Current())
	}
	veto := errors.New("abort outer transaction")
	out := transaction.Within(ctx, db, func(tx *transaction.Scope) error {
		if err := change(tx); err != nil {
			return err
		}
		saved, err := model.Find(ctx, tx, 1)
		if err != nil || saved.Title != next.Title {
			return errors.New("staged title not visible")
		}
		return veto
	})
	got, err := model.Find(ctx, db, 1)
	if err != nil || out.State != transaction.RolledBack || !errors.Is(out.Err, veto) || got.Title != row.Title ||
		!tracked.IsDirty("title") || tracked.WasChanged() {
		t.Fatal(out, err, got, tracked.Dirty())
	}
	// Another writer edits a different column before the retry.
	row.Parent = 9
	commit(func(tx *transaction.Scope) error { return model.Update(ctx, tx, row) })
	commit(change)
	tracked.SyncChanges()
	tracked.SyncOriginal()
	got, err = model.Find(ctx, db, 1)
	if err != nil || got.Title != next.Title || got.Parent != 9 || !tracked.IsClean() ||
		!tracked.WasChanged("title") || tracked.WasChanged("parent_id") {
		t.Fatal(err, got, tracked.Changes())
	}
	t.Log("tracked MySQL: rollback retained edits, retry preserved peer column, explicit sync passed")
}
