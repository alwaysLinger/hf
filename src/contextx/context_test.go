package contextx_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/huangdijia/hyperf-go/src/contextx"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestLookup(t *testing.T) {
	ctx := contextx.New(t.Context())
	for _, value := range []any{false, 0, "", "text", 42} {
		check(t, contextx.Set(ctx, "key", value))
		if !contextx.Has(ctx, "key") || contextx.Get(ctx, "key", nil) != value {
			t.Fatalf("lost value %#v", value)
		}
	}
	for _, value := range []any{nil, (*int)(nil), []byte(nil), map[int]int(nil)} {
		check(t, contextx.Set(ctx, "key", value))
		if contextx.Has(ctx, "key") || contextx.Get(ctx, "key", "default") != "default" {
			t.Fatalf("expected null semantics for %#v", value)
		}
	}
	check(t, contextx.Set(ctx, "key", 3))
	contextx.Destroy(ctx, "key")
	contextx.Destroy(ctx, "key")
	if contextx.Has(ctx, "key") || contextx.Get(ctx, "key", nil) != nil {
		t.Fatal("key survived destroy")
	}
}

func TestUnscoped(t *testing.T) {
	empty := t.Context()
	ctx := contextx.New(empty)
	check(t, contextx.Set(ctx, "key", 42))
	if !errors.Is(contextx.Set(empty, "key", 0), contextx.ErrNoScope) ||
		!errors.Is(contextx.Copy(empty, ctx), contextx.ErrNoScope) {
		t.Fatal("missing destination must fail")
	}
	contextx.Destroy(empty, "key")
	check(t, contextx.Copy(ctx, empty))
	if contextx.Has(empty, "key") || contextx.Get(empty, "key", -1) != -1 ||
		contextx.Get(ctx, "key", nil) != 42 {
		t.Fatal("unscoped context leaked values or cleared another scope")
	}
}

func TestIsolationAndCancellation(t *testing.T) {
	type key struct{}
	parent := contextx.New(context.WithValue(t.Context(), key{}, "go value"))
	derived, cancel := context.WithCancel(parent)
	defer cancel()
	check(t, contextx.Set(derived, "trace", "parent"))
	child := contextx.New(derived)
	if contextx.Has(child, "trace") || child.Value(key{}) != "go value" {
		t.Fatal("child must isolate only contextx values")
	}
	check(t, contextx.Set(child, "trace", "child"))
	if contextx.Get(parent, "trace", nil) != "parent" {
		t.Fatal("ordinary context derivation must share the original scope")
	}
	cancel()
	if !errors.Is(child.Err(), context.Canceled) {
		t.Fatal("lost parent cancellation")
	}
}

func TestCopyReplaces(t *testing.T) {
	parent := contextx.New(t.Context())
	child := contextx.New(parent)
	obj := new(int)
	check(t, contextx.Set(parent, "obj", obj))
	check(t, contextx.Set(parent, "count", 1))
	check(t, contextx.Set(child, "old", "discard"))
	check(t, contextx.Copy(child, parent, "count", "missing", "count"))
	if contextx.Has(child, "old") || contextx.Has(child, "obj") || contextx.Get(child, "count", nil) != 1 {
		t.Fatal("selected copy should replace the entire destination")
	}
	check(t, contextx.Copy(child, parent))
	check(t, contextx.Set(parent, "count", 2))
	if contextx.Get(child, "count", nil) != 1 || contextx.Get(child, "obj", nil) != obj {
		t.Fatal("copy must snapshot keys but preserve references")
	}
	check(t, contextx.Copy(child, child, "obj"))
	if contextx.Has(child, "count") || !contextx.Has(child, "obj") {
		t.Fatal("self-copy did not filter")
	}
	check(t, contextx.Copy(child, parent, "missing"))
	if contextx.Has(child, "obj") || !contextx.Has(parent, "obj") {
		t.Fatal("no matching keys should clear only the destination")
	}
}

func TestConcurrentAccess(t *testing.T) {
	a := contextx.New(t.Context())
	b := contextx.New(a)
	for _, ctx := range []context.Context{a, b} {
		check(t, contextx.Set(ctx, "fixed", "ok"))
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			dst, src := a, b
			if i%2 == 1 {
				dst, src = src, dst
			}
			for j := range 300 {
				if err := contextx.Set(dst, "changing", j); err != nil {
					t.Error(err)
					return
				}
				if err := contextx.Copy(dst, src); err != nil {
					t.Error(err)
					return
				}
				contextx.Destroy(dst, "changing")
				if contextx.Get(dst, "fixed", nil) != "ok" {
					t.Error("reader observed partial replacement")
					return
				}
			}
		})
	}
	wg.Wait()
}
