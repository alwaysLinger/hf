// Package orm adds scoped reads, events and batched associations to explicit
// database mappings. A model contains no connection or per-request state.
package orm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/hyperf/hf/data"
	"github.com/hyperf/hf/database"
)

type Event string

const (
	Retrieved Event = "retrieved"
	Saving    Event = "saving"
	Creating  Event = "creating"
	Created   Event = "created"
	Updating  Event = "updating"
	Updated   Event = "updated"
	Saved     Event = "saved"
	Deleting  Event = "deleting"
	Deleted   Event = "deleted"
	Restoring Event = "restoring"
	Restored  Event = "restored"
)

// Options configures one immutable model. Callbacks must be concurrency safe.
// Configure all three deletion fields together to enable soft deletion.
type Options[T any, K comparable] struct {
	Key       func(T) K
	DeletedAt string
	Deleted   func(T) bool
	Mark      func(*T, *time.Time)
	// On runs synchronously. Return an error to veto a write or reject a read.
	// Only pre-write callbacks should mutate fields. Never change the primary key.
	On func(context.Context, Event, *T) error
	// AfterCommit sees one completion event per operation. It cannot undo a commit.
	AfterCommit func(context.Context, Event, T) error
}

type Model[T any, K comparable] struct {
	repo           database.Repository[T]
	opt            Options[T, K]
	includeDeleted bool
}

func New[T any, K comparable](repo database.Repository[T], opt Options[T, K]) (Model[T, K], error) {
	if opt.Key == nil || repo.Dialect() == "" {
		return Model[T, K]{}, errors.New("orm: mapping and key required")
	}
	if opt.DeletedAt != "" || opt.Deleted != nil || opt.Mark != nil {
		src := repo.Source()
		if !src.HasColumn(opt.DeletedAt) || opt.DeletedAt == src.PrimaryKey() || opt.Deleted == nil || opt.Mark == nil {
			return Model[T, K]{}, errors.New("orm: expected non-key deletion column and both callbacks")
		}
	}
	return Model[T, K]{repo: repo, opt: opt}, nil
}

// WithDeleted changes read visibility on a copy. It never enables writes to a tombstone.
func (m Model[T, K]) WithDeleted() Model[T, K] { m.includeDeleted = true; return m }

func (m Model[T, K]) deleted(v T) bool { return m.opt.Deleted != nil && m.opt.Deleted(v) }

func (m Model[T, K]) fire(ctx context.Context, v *T, events ...Event) error {
	for _, e := range events {
		if err := ctx.Err(); err != nil {
			return err
		}
		if m.opt.On != nil {
			if err := m.opt.On(ctx, e, v); err != nil {
				return fmt.Errorf("orm %s: %w", e, err)
			}
		}
	}
	return ctx.Err()
}

func (m Model[T, K]) Find(ctx context.Context, db database.Executor, id K) (T, error) {
	var zero T
	v, err := m.repo.Find(ctx, db, id)
	if err != nil {
		return zero, err
	}
	if !m.includeDeleted && m.deleted(v) {
		return zero, sql.ErrNoRows
	}
	if err = m.fire(ctx, &v, Retrieved); err != nil {
		return zero, err
	}
	return v, nil
}

func (m Model[T, K]) visible(q database.Query) database.Query {
	if !m.includeDeleted && m.opt.DeletedAt != "" {
		q = q.Where(m.opt.DeletedAt, "=", nil)
	}
	return q
}

// List filters tombstones before ordering and pagination.
func (m Model[T, K]) List(ctx context.Context, db database.Executor, q database.Query) ([]T, error) {
	items, err := m.repo.List(ctx, db, m.visible(q))
	if err != nil {
		return nil, err
	}
	for i := range items {
		if err = m.fire(ctx, &items[i], Retrieved); err != nil {
			return nil, err
		}
	}
	return items, nil
}

func (m Model[T, K]) Create(ctx context.Context, tx *data.Scope, v T) error {
	return m.write(ctx, tx, Created, m.opt.Key(v), v)
}

// Update replaces all mapped non-key columns, including zero values.
func (m Model[T, K]) Update(ctx context.Context, tx *data.Scope, v T) error {
	return m.write(ctx, tx, Updated, m.opt.Key(v), v)
}

// Delete physically removes the row only when soft deletion is disabled.
func (m Model[T, K]) Delete(ctx context.Context, tx *data.Scope, id K) error {
	var v T
	return m.write(ctx, tx, Deleted, id, v)
}

func (m Model[T, K]) Restore(ctx context.Context, tx *data.Scope, id K) error {
	if m.opt.Deleted == nil {
		return errors.New("orm: soft deletion disabled")
	}
	var v T
	return m.write(ctx, tx, Restored, id, v)
}

// Each write owns a savepoint, so an observer failure after SQL cannot leave
// a partial operation even if the caller handles the error and continues.
func (m Model[T, K]) savepoint(ctx context.Context, tx *data.Scope, fn func(*data.Scope) error) error {
	if tx == nil {
		return errors.New("orm: transaction required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	nested := tx.Nested
	if m.repo.Dialect() == database.SQLServer {
		nested = tx.NestedSQLServer
	}
	return nested(ctx, fn)
}

func (m Model[T, K]) rowForWrite(ctx context.Context, tx *data.Scope, id K, restoring bool) (T, error) {
	read := m.repo.FindForUpdate
	if m.repo.Dialect() == database.SQLite {
		// SQLite provides transaction snapshots instead of row-level locks.
		// Surface SQLITE_BUSY if the snapshot cannot be upgraded to a writer.
		read = m.repo.Find
	}
	row, err := read(ctx, tx, id)
	if err == nil && m.deleted(row) != restoring {
		var zero T
		return zero, sql.ErrNoRows
	}
	return row, err
}

func (m Model[T, K]) write(ctx context.Context, tx *data.Scope, op Event, id K, v T) error {
	return m.savepoint(ctx, tx, func(s *data.Scope) error {
		if op != Created {
			row, err := m.rowForWrite(ctx, s, id, op == Restored)
			if err != nil {
				return err
			}
			if op != Updated {
				v = row
			}
		}
		var before, after []Event
		switch op {
		case Created:
			before, after = []Event{Saving, Creating}, []Event{Created, Saved}
		case Updated:
			before, after = []Event{Saving, Updating}, []Event{Updated, Saved}
		case Restored:
			if err := m.fire(ctx, &v, Restoring); err != nil {
				return err
			}
			m.opt.Mark(&v, nil)
			before, after = []Event{Saving, Updating}, []Event{Updated, Saved, Restored}
		case Deleted:
			if err := m.fire(ctx, &v, Deleting); err != nil {
				return err
			}
			if m.opt.Mark != nil {
				now := time.Now().UTC()
				m.opt.Mark(&v, &now)
			}
			after = []Event{Deleted}
		}
		if err := m.fire(ctx, &v, before...); err != nil {
			return err
		}
		if m.opt.Key(v) != id || m.deleted(v) != (op == Deleted && m.opt.Mark != nil) {
			return errors.New("orm: invalid key or deletion state")
		}
		var err error
		var n int64
		switch {
		case op == Created:
			err = m.repo.Insert(ctx, s, id, v)
		case op == Deleted && m.opt.Mark == nil:
			n, err = m.repo.Delete(ctx, s, id)
		default:
			n, err = m.repo.Update(ctx, s, id, v)
		}
		if err != nil {
			return err
		}
		if (op == Deleted || op == Restored) && n != 1 {
			return errors.New("orm: expected one deletion state change")
		}
		return m.complete(ctx, s, op, v, after...)
	})
}

func (m Model[T, K]) complete(ctx context.Context, s *data.Scope, op Event, v T, after ...Event) error {
	persisted := v
	if err := m.fire(ctx, &v, after...); err != nil {
		return err
	}
	if f := m.opt.AfterCommit; f != nil {
		s.AfterCommit(func(c context.Context) error { return f(c, op, persisted) })
	}
	return nil
}
