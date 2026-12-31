package orm

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/hyperf/hf/database/transaction"
)

// Tracked holds the local edit history of one row. Use Model.Track to create
// one per editor. It is not safe for concurrent use and must stay unchanged until Save commits.
type Tracked[T any] struct {
	clone             func(T) T
	diff              func(T, T) (map[string]any, error)
	write             func(context.Context, *transaction.Scope, T, T, func(*transaction.Scope, T, T) error) error
	version           uint64
	original, current T
	dirty, changes    map[string]any
}

// Track starts with a clean snapshot. clone must produce an independent copy
// of every mutable field. For value-only structs it can return its input.
func (m Model[T, K]) Track(original T, clone func(T) T) (*Tracked[T], error) {
	if clone == nil || m.opt.Key == nil {
		return nil, errors.New("orm: tracking requires a model and clone function")
	}
	row := clone(original)
	if _, err := m.changes(row, row); err != nil {
		return nil, err
	}
	return &Tracked[T]{
		clone: clone, diff: m.changes, write: m.updateDirty, original: row, current: row,
		dirty: map[string]any{}, changes: map[string]any{},
	}, nil
}

// Original returns a copy of the last synchronized row.
func (r *Tracked[T]) Original() T { return r.clone(r.original) }

// Current returns an editable copy. Use Replace to apply edits.
func (r *Tracked[T]) Current() T { return r.clone(r.current) }

// Replace validates and stages a whole row. A failed comparison leaves the
// current row, its baseline and previously synchronized changes untouched.
func (r *Tracked[T]) Replace(next T) error {
	row := r.clone(next)
	dirty, err := r.diff(r.original, row)
	if err != nil {
		return err
	}
	if err := validateSnapshot(dirty); err != nil {
		return err
	}
	r.current, r.dirty = row, dirty
	r.version++
	return nil
}

func validateSnapshot(dirty map[string]any) error {
	// Custom decimal driver values can retain pointers to mutable storage.
	// Reject them before publishing the row unless the mapper first converts
	// them to a scalar or []byte that we can detach.
	for column, value := range dirty {
		switch value.(type) {
		case nil, int64, uint64, float64, bool, string, time.Time, []byte:
		default:
			return fmt.Errorf("orm: column %q requires a snapshot-safe SQL value", column)
		}
	}
	return nil
}

// Dirty returns the current differences as detached SQL column values.
func (r *Tracked[T]) Dirty() map[string]any { return copyColumns(r.dirty) }

// Changes returns detached SQL column values captured by SyncChanges or a committed save.
func (r *Tracked[T]) Changes() map[string]any { return copyColumns(r.changes) }

func copyColumns(values map[string]any) map[string]any {
	out := maps.Clone(values)
	for key, v := range out {
		if b, ok := v.([]byte); ok {
			out[key] = slices.Clone(b)
		}
	}
	return out
}

func hasChanges(values map[string]any, columns []string) bool {
	if len(columns) == 0 {
		return len(values) > 0
	}
	for _, name := range columns {
		if _, ok := values[name]; ok {
			return true
		}
	}
	return false
}

// IsDirty reports whether any named column differs, or any column if omitted.
func (r *Tracked[T]) IsDirty(columns ...string) bool { return hasChanges(r.dirty, columns) }

// IsClean is the inverse of IsDirty.
func (r *Tracked[T]) IsClean(columns ...string) bool { return !r.IsDirty(columns...) }

// WasChanged tests the last Changes snapshot with the same rules as IsDirty.
func (r *Tracked[T]) WasChanged(columns ...string) bool { return hasChanges(r.changes, columns) }

// SyncChanges records dirty values without advancing Original. No arguments
// select all changes. Expanding a non-nil empty slice selects none.
func (r *Tracked[T]) SyncChanges(columns ...string) {
	r.version++
	if columns == nil {
		r.changes = r.dirty
		return
	}
	r.changes = make(map[string]any)
	for _, name := range columns {
		if v, ok := r.dirty[name]; ok {
			r.changes[name] = v
		}
	}
}

// SyncOriginal makes Current the new baseline and preserves Changes.
func (r *Tracked[T]) SyncOriginal() {
	r.version++
	r.original, r.dirty = r.current, map[string]any{}
}

// DiscardChanges restores the baseline and clears both change sets.
func (r *Tracked[T]) DiscardChanges() {
	r.version++
	r.current, r.dirty, r.changes = r.original, map[string]any{}, map[string]any{}
}
