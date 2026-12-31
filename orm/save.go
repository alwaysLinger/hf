package orm

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/hyperf/hf/database/transaction"
)

// Save writes dirty columns through the model's events. The locked row after
// the operation becomes Original only after the outer transaction commits.
// Use one save per editor per transaction. Do not edit until Within returns.
func (r *Tracked[T]) Save(ctx context.Context, tx *transaction.Scope) error {
	return r.SaveExcept(ctx, tx, nil)
}

// SaveExcept defers selected edits. keep must only copy those dirty fields
// from its second argument to its first. It runs twice on detached values:
// first to exclude edits from the write, then to restore them over the result.
// Pre-write events still run and can set their own values.
func (r *Tracked[T]) SaveExcept(ctx context.Context, tx *transaction.Scope, keep func(*T, T)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	version := r.version
	current := r.Current()
	submitted := r.clone(current)
	var deferred map[string]any
	if keep != nil {
		keep(&submitted, r.Original())
		sent, err := r.diff(r.original, submitted)
		if err != nil {
			return err
		}
		if err := subsetOfEdits(sent, r.dirty); err != nil {
			return err
		}
		deferred, err = r.diff(submitted, current)
		if err != nil {
			return err
		}
	}
	return r.write(ctx, tx, r.Original(), submitted, func(s *transaction.Scope, before, stored T) error {
		original, next := r.clone(stored), r.clone(stored)
		if keep != nil {
			keep(&next, current)
		}
		dirty, err := r.diff(original, next)
		if err != nil {
			return err
		}
		if err := subsetOfEdits(dirty, deferred); err != nil {
			return err
		}
		changes, err := r.diff(before, original)
		if err != nil {
			return err
		}
		if err := validateSnapshot(changes); err != nil {
			return err
		}
		// Nested drops this hook on veto or rollback. Publish before the
		// model's AfterCommit observer, even if an earlier observer failed.
		s.AfterCommit(func(context.Context) error {
			if version != r.version {
				return errors.New("orm: editor changed before commit, reload before saving again")
			}
			r.original, r.current = original, next
			r.dirty, r.changes = dirty, changes
			r.version++
			return nil
		})
		return nil
	})
}

func subsetOfEdits(values, edits map[string]any) error {
	for name, value := range values {
		if edit, ok := edits[name]; !ok || !reflect.DeepEqual(value, edit) {
			return fmt.Errorf("orm: unexpected edit to %q in SaveExcept", name)
		}
	}
	return nil
}
