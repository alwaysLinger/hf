package contextx_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/huangdijia/hyperf-go/src/contextx"
)

func TestM20Fork(t *testing.T) {
	type meta struct{}
	parent, cancel := context.WithCancel(contextx.New(context.WithValue(t.Context(), meta{}, 7)))
	defer cancel()
	check(t, contextx.Set(parent, "tenant", "a"))
	check(t, contextx.Set(parent, "secret", "private"))
	child := contextx.Fork(parent, "tenant", "missing")
	check(t, contextx.Set(parent, "tenant", "b"))
	if child.Value(meta{}) != 7 || contextx.Get(child, "tenant", nil) != "a" || contextx.Has(child, "secret") || contextx.Has(contextx.Fork(parent), "tenant") {
		t.Fatal("wrong propagation")
	}
	get := func(create func() any) any {
		v, err := contextx.GetOrSet(child, "field", create)
		check(t, err)
		return v
	}
	if get(func() any { return (*int)(nil) }) != nil || contextx.Has(child, "field") {
		t.Fatal("typed nil")
	}
	if get(func() any { return false }) != false || get(func() any { panic("not lazy") }) != false {
		t.Fatal("lost false")
	}
	if _, err := contextx.GetOrSet(t.Context(), "key", nil); !errors.Is(err, contextx.ErrNoScope) {
		t.Fatal(err)
	}
	if _, err := contextx.GetOrSet(child, "new", nil); err == nil {
		t.Fatal("accepted nil supplier")
	}
	_, err := contextx.GetOrSet(child, "new", func() any { cancel(); return 1 })
	if !errors.Is(err, context.Canceled) || child.Err() == nil || contextx.Has(child, "new") {
		t.Fatal(err)
	}
	t.Log("M20 context: allowlist, snapshot, typed null, false and cancellation passed")
}

func TestM20ConcurrentPublish(t *testing.T) {
	ctx := contextx.New(t.Context())
	var wg sync.WaitGroup
	values := make([]any, 32)
	for i := range values {
		wg.Go(func() {
			v, err := contextx.GetOrSet(ctx, "k", func() any {
				// Access to other keys must be possible inside the callback.
				_ = contextx.Set(ctx, "attempt", i)
				return i
			})
			if err != nil {
				t.Error(err)
			}
			values[i] = v
		})
	}
	wg.Wait()
	want := contextx.Get(ctx, "k", nil)
	for _, v := range values {
		if want == nil || v != want {
			t.Fatalf("multiple values %v", values)
		}
	}
}
