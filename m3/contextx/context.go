// Package contextx provides explicitly scoped Hyperf-style request values.
package contextx

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"sync"
)

// ErrNoScope indicates a write to a context that has no scope created by New.
var ErrNoScope = errors.New("contextx: missing scope; create one with contextx.New")

type scopeKey struct{}

type scope struct {
	mu     sync.RWMutex
	values map[string]any
}

// New creates an empty scope. Cancellation, deadlines and ordinary Go context
// values still propagate from parent. Pass the same context to share a scope.
func New(parent context.Context) context.Context {
	return context.WithValue(parent, scopeKey{}, &scope{values: make(map[string]any)})
}

func lookup(ctx context.Context) *scope {
	s, _ := ctx.Value(scopeKey{}).(*scope)
	return s
}

// Treat typed nils like PHP null, but preserve false, zero and empty strings.
func isNull(value any) bool {
	switch v := reflect.ValueOf(value); v.Kind() {
	case reflect.Invalid:
		return true
	case reflect.Chan, reflect.Func, reflect.Map, reflect.Pointer, reflect.Slice, reflect.UnsafePointer:
		return v.IsNil()
	}
	return false
}

// Set stores a value in the current scope. Null values are invisible to Get and Has.
func Set(ctx context.Context, key string, value any) error {
	s := lookup(ctx)
	if s == nil {
		return ErrNoScope
	}
	if isNull(value) {
		value = nil
	}
	s.mu.Lock()
	s.values[key] = value
	s.mu.Unlock()
	return nil
}

// Get returns fallback when the key is absent, null or outside a scope.
func Get(ctx context.Context, key string, fallback any) any {
	if s := lookup(ctx); s != nil {
		s.mu.RLock()
		v := s.values[key]
		s.mu.RUnlock()
		if v != nil {
			return v
		}
	}
	return fallback
}

// Has reports whether a non-null value exists in the current scope.
func Has(ctx context.Context, key string) bool {
	return Get(ctx, key, nil) != nil
}

// Destroy removes a single key. Removing a missing key is a no-op.
func Destroy(ctx context.Context, key string) {
	if s := lookup(ctx); s != nil {
		s.mu.Lock()
		delete(s.values, key)
		s.mu.Unlock()
	}
}

func snapshot(values map[string]any, keys []string) map[string]any {
	if len(keys) == 0 {
		return maps.Clone(values)
	}
	result := make(map[string]any, len(keys))
	for _, k := range keys {
		if v, ok := values[k]; ok {
			result[k] = v
		}
	}
	return result
}

// Copy replaces the destination scope with a shallow snapshot of src. With
// no keys, all entries are copied. An absent source scope leaves dst intact.
func Copy(dst, src context.Context, keys ...string) error {
	from := lookup(src)
	if from == nil {
		return nil
	}
	to := lookup(dst)
	if to == nil {
		return ErrNoScope
	}
	if from == to {
		if len(keys) > 0 {
			to.mu.Lock()
			to.values = snapshot(to.values, keys)
			to.mu.Unlock()
		}
		return nil
	}
	// Never hold two locks, even when callers copy in opposite directions.
	from.mu.RLock()
	next := snapshot(from.values, keys)
	from.mu.RUnlock()
	to.mu.Lock()
	to.values = next
	to.mu.Unlock()
	return nil
}
