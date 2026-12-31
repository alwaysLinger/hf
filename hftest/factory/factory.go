// Package factory builds reproducible test rows and writes them in an existing
// transaction. The caller controls sequence numbers, clocks and persistence.
package factory

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/hyperf/hf/database/transaction"
)

// Factory is an immutable recipe. Its callbacks must be safe for the way the
// factory is shared. Use New to provide the builder.
type Factory[T any] struct {
	build  func(uint64) T
	states []func(*T)
}

// New creates a recipe. The builder should allocate fresh maps, slices and
// pointers for each row. Factory does not deep-copy their contents.
func New[T any](build func(seq uint64) T) Factory[T] {
	return Factory[T]{build: build}
}

// State adds a change after the existing changes, leaving f untouched.
func (f Factory[T]) State(change func(*T)) Factory[T] {
	f.states = append(slices.Clip(f.states), change)
	return f
}

// Make builds one row without writing it.
func (f Factory[T]) Make(seq uint64) T {
	row := f.build(seq)
	for _, change := range f.states {
		change(&row)
	}
	return row
}

// MakeMany builds n consecutive rows starting at first. Invalid ranges fail
// before any builder or state callback runs.
func (f Factory[T]) MakeMany(first uint64, n int) ([]T, error) {
	if n < 0 {
		return nil, errors.New("factory: negative row count")
	}
	if n > 0 && uint64(n-1) > math.MaxUint64-first {
		return nil, errors.New("factory: sequence overflow")
	}
	rows := make([]T, n)
	for i := range rows {
		rows[i] = f.Make(first + uint64(i))
	}
	return rows, nil
}

// Savepoint is a bound transaction.Scope.Nested or transaction.Scope.NestedSQLServer method.
type Savepoint func(context.Context, func(*transaction.Scope) error) error

// RowError identifies the one-based batch position where CreateMany stopped.
// Err is the writer's error or cancellation detected before writing that row.
type RowError struct {
	Row int
	Err error
}

func (e *RowError) Error() string { return fmt.Sprintf("factory: row %d: %v", e.Row, e.Err) }
func (e *RowError) Unwrap() error { return e.Err }

// CreateMany writes rows in order under a single batch savepoint. Use errors.As
// with *RowError for row failures. Savepoint errors and cancellation outside
// the row loop have no row number. The caller owns the outer transaction and
// must inspect its outcome. No writes are retried.
func CreateMany[T any](ctx context.Context, save Savepoint, rows []T,
	create func(context.Context, *transaction.Scope, T) error) error {
	if len(rows) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if save == nil || create == nil {
		return errors.New("factory: savepoint and writer required")
	}
	return save(ctx, func(tx *transaction.Scope) error {
		for i, row := range rows {
			err := ctx.Err()
			if err == nil {
				err = create(ctx, tx, row)
			}
			if err != nil {
				return &RowError{Row: i + 1, Err: err}
			}
		}
		return ctx.Err()
	})
}
