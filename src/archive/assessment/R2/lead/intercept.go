package lead

import (
	"context"
	"sync"
)

// Cache keys are structured so a tenant or ID containing a delimiter cannot
// collide with another tenant. Empty ID denotes the tenant's list.
type cacheKey struct{ tenant, id string }

type MemoryCache struct {
	mu     sync.Mutex
	values map[cacheKey]string
}

func (m *MemoryCache) Put(tenant, id, value string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.values == nil {
		m.values = make(map[cacheKey]string)
	}
	m.values[cacheKey{tenant, id}] = value
}
func (m *MemoryCache) Get(tenant, id string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.values[cacheKey{tenant, id}]
	return v, ok
}
func (m *MemoryCache) Evict(ctx context.Context, tenant, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.values, cacheKey{tenant, id})
	return nil
}

type Cache interface {
	Evict(context.Context, string, string) error
}
type cacheContextKey struct{}
type observerKey struct{}

func WithCache(ctx context.Context, c Cache) context.Context {
	return context.WithValue(ctx, cacheContextKey{}, c)
}

// WithObserver is synchronous. The callback belongs to the caller and must be
// concurrency-safe if a context is reused across goroutines.
func WithObserver(ctx context.Context, f func(string)) context.Context {
	return context.WithValue(ctx, observerKey{}, f)
}
func observe(ctx context.Context, event string) {
	if f, _ := ctx.Value(observerKey{}).(func(string)); f != nil {
		f(event)
	}
}

// Intercept mirrors pre-call eviction. A failed second eviction prevents the
// operation, but does not undo the first eviction. It runs before the service opens its own transaction.
func Intercept(ctx context.Context, in Input, next func(context.Context, Input) (Output, error)) (out Output, err error) {
	observe(ctx, "intercept")
	defer func() {
		if v := recover(); v != nil {
			observe(ctx, "panic")
			panic(v)
		}
		if err != nil {
			observe(ctx, "error")
		} else {
			observe(ctx, "return")
		}
	}()
	if err = ctx.Err(); err != nil {
		return Output{}, err
	}
	if !in.valid() {
		return Output{}, ErrInvalid
	}
	if c, _ := ctx.Value(cacheContextKey{}).(Cache); c != nil {
		if err = c.Evict(ctx, in.Tenant, in.ID); err != nil {
			return Output{}, err
		}
		observe(ctx, "evict.item")
		if err = c.Evict(ctx, in.Tenant, ""); err != nil {
			return Output{}, err
		}
		observe(ctx, "evict.list")
	}
	return next(ctx, in)
}
