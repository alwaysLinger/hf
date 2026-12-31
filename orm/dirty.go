package orm

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/hyperf/hf/database/transaction"
)

// Dirty returns the sorted column names modified since original. Keep the
// original intact, including any slice, map and pointer fields.
func (m Model[T, K]) Dirty(original, current T) ([]string, error) {
	changes, err := m.changes(original, current)
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(changes)), nil
}

func (m Model[T, K]) changes(original, current T) (map[string]any, error) {
	if m.opt.Key(original) != m.opt.Key(current) || m.deleted(original) || m.deleted(current) {
		return nil, errors.New("orm: invalid key or deletion state")
	}
	changes, err := m.repo.Diff(original, current)
	if err != nil {
		return nil, err
	}
	if _, bad := changes[m.opt.DeletedAt]; bad {
		return nil, errors.New("orm: use Delete or Restore to change deletion state")
	}
	return changes, nil
}

// UpdateDirty compares the edited model with the caller's original snapshot,
// not with the latest database row. Concurrent edits to untouched fields
// survive. For overlapping fields the last writer wins.
func (m Model[T, K]) UpdateDirty(ctx context.Context, tx *transaction.Scope, original, current T) error {
	return m.updateDirty(ctx, tx, original, current, nil)
}

func (m Model[T, K]) updateDirty(ctx context.Context, tx *transaction.Scope, original, current T, capture func(*transaction.Scope, T, T) error) error {
	id := m.opt.Key(original)
	if m.opt.Key(current) != id {
		return errors.New("orm: changed primary key")
	}
	return m.savepoint(ctx, tx, id, func(s *transaction.Scope, key any) error {
		locked, err := m.rowForWrite(ctx, s, key, false)
		if err != nil {
			return err
		}
		if err := m.fire(ctx, &current, Saving); err != nil {
			return err
		}
		changes, err := m.changes(original, current)
		if err != nil {
			return err
		}
		if len(changes) > 0 && m.opt.On != nil {
			// The updating event can add or revert changes.
			if err = m.fire(ctx, &current, Updating); err != nil {
				return err
			}
			changes, err = m.changes(original, current)
			if err != nil {
				return err
			}
		}
		if len(changes) == 0 {
			if capture != nil {
				if err := capture(s, locked, locked); err != nil {
					return err
				}
			}
			return m.fire(ctx, &current, Saved)
		}
		if _, err = m.repo.UpdateColumns(ctx, s, key, changes); err != nil {
			return err
		}
		// Callbacks must observe the merged row, including concurrent edits.
		row, err := m.rowForWrite(ctx, s, key, false)
		if err != nil {
			return err
		}
		if capture != nil {
			if err := capture(s, locked, row); err != nil {
				return err
			}
		}
		return m.complete(ctx, s, Updated, row, Updated, Saved)
	})
}
