package contextx

import (
	"context"
	"errors"
)

// Fork takes a shallow snapshot of only the selected keys into a new store.
// With no keys, the store is empty. Deadlines, cancellation and ordinary Go
// values (including a DI scope) are still inherited. Use invocation.Parallel
// for independently owned DI resources.
func Fork(parent context.Context, keys ...string) context.Context {
	child := New(parent)
	if len(keys) > 0 {
		_ = Copy(child, parent, keys...)
	}
	return child
}

// GetOrSet returns a non-null entry or publishes the first non-null result.
// The supplier runs without locks and may run concurrently more than once.
// Use a scoped DI factory for resources that require one acquisition or cleanup.
func GetOrSet(ctx context.Context, key string, create func() any) (any, error) {
	if ctx == nil {
		return nil, ErrNoScope
	}
	s := lookup(ctx)
	if s == nil {
		return nil, ErrNoScope
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if v := Get(ctx, key, nil); v != nil {
		return v, nil
	}
	if create == nil {
		return nil, errors.New("contextx: missing supplier")
	}
	value := create()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if v := s.values[key]; v != nil {
		return v, nil
	}
	if isNull(value) {
		return nil, nil
	}
	s.values[key] = value
	return value, nil
}
