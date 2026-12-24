package invocation_test

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/contextx"
	"github.com/huangdijia/hyperf-go/src/di"
	"github.com/huangdijia/hyperf-go/src/invocation"
)

func TestM20Parallel(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	parent, scope := invocation.Begin(ctx, invocation.HTTP, "GET")
	defer scope.Close()
	_ = contextx.Set(parent, "tenant", "shop")
	_ = contextx.Set(parent, "private", "never")
	var open, next, closed atomic.Int32
	factory := di.NewScoped(func(context.Context) (*int32, func() error, error) {
		id := next.Add(1)
		if open.Add(1) > 3 {
			t.Error("too many resources")
		}
		return &id, func() error { open.Add(-1); closed.Add(1); return nil }, nil
	})
	root, err := factory.Get(parent)
	if err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	var entered atomic.Int32
	var tasks []func(context.Context) (int, error)
	ids := make([]int32, 8)
	for i := range ids {
		tasks = append(tasks, func(c context.Context) (int, error) {
			a, e := factory.Get(c)
			if e != nil {
				return 0, e
			}
			b, e := factory.Get(c)
			info, ok := invocation.Current(c)
			if e != nil || a != b || a == root || !ok || info.Kind != invocation.HTTP || info.Name != "GET" ||
				contextx.Get(c, "tenant", nil) != "shop" || contextx.Has(c, "private") {
				return 0, fmt.Errorf("bad child %d", i)
			}
			ids[i] = *a
			_ = contextx.Set(c, "tenant", i)
			if entered.Add(1) == 2 {
				_ = contextx.Set(parent, "tenant", "new")
				close(gate)
			}
			select {
			case <-gate:
			case <-c.Done():
				return 0, c.Err()
			}
			return i, nil
		})
	}
	values, err := invocation.Parallel(parent, 2, []string{"tenant"}, tasks...)
	slices.Sort(ids)
	if err != nil || !slices.Equal(values, []int{0, 1, 2, 3, 4, 5, 6, 7}) || !slices.Equal(ids, []int32{2, 3, 4, 5, 6, 7, 8, 9}) ||
		open.Load() != 1 || closed.Load() != 8 || parent.Err() != nil || contextx.Get(parent, "tenant", nil) != "new" {
		t.Fatal(values, ids, err, open.Load(), closed.Load())
	}
	if err = scope.Close(); err != nil || closed.Load() != 9 {
		t.Fatal(err, closed.Load())
	}
	t.Log("M20 parallel: 8 tasks, limit 2, private scopes, ordered results and 9 releases")
}

func TestM20ParallelAbort(t *testing.T) {
	work, release := errors.New("work"), errors.New("release")
	for _, mode := range []string{"error", "panic", "exit", "cleanup", "parent"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var count atomic.Int32
			f := di.NewScoped(func(context.Context) (int, func() error, error) {
				return 1, func() error { count.Add(1); return release }, nil
			})
			started := make(chan struct{})
			fail := func(c context.Context) (int, error) {
				if _, err := f.Get(c); err != nil {
					return 0, err
				}
				select {
				case <-started:
				case <-c.Done():
					return 0, c.Err()
				}
				switch mode {
				case "panic":
					panic("password")
				case "exit":
					runtime.Goexit()
				case "error":
					return 0, work
				case "parent":
					cancel()
				}
				return 1, nil
			}
			wait := func(c context.Context) (int, error) {
				if _, err := f.Get(c); err != nil {
					return 0, err
				}
				close(started)
				<-c.Done()
				return 0, c.Err()
			}
			got, err := invocation.Parallel(ctx, 2, nil, fail, wait, func(context.Context) (int, error) { t.Error("late task"); return 3, nil })
			if got != nil || !errors.Is(err, release) || !errors.Is(err, context.Canceled) || count.Load() != 2 ||
				strings.Contains(err.Error(), "password") || mode == "error" && !errors.Is(err, work) ||
				mode == "panic" && !strings.Contains(err.Error(), "panicked") || mode == "exit" && !strings.Contains(err.Error(), "exited") ||
				mode != "parent" && ctx.Err() != nil {
				t.Fatal(got, err, count.Load())
			}
		})
	}
	t.Log("M20 parallel: error, panic, Goexit, cleanup and parent cancellation drained siblings")
}

func TestM20ParallelPreflight(t *testing.T) {
	late := func(context.Context) (int, error) { t.Error("should not run"); return 1, nil }
	if _, err := invocation.Parallel(t.Context(), 1, nil, late, nil); err == nil {
		t.Fatal("nil task")
	}
	if _, err := invocation.Parallel(t.Context(), 0, nil, late); err == nil {
		t.Fatal("no workers")
	}
	if _, err := invocation.Parallel(nil, 1, nil, late); err == nil {
		t.Fatal("nil parent")
	}
	c, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := invocation.Parallel(c, 1, nil, late); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if res, err := invocation.Parallel[int](t.Context(), 4, nil); err != nil || len(res) != 0 {
		t.Fatal(res, err)
	}
}
