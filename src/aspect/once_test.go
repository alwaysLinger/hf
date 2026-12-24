package aspect_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/huangdijia/hyperf-go/src/aspect"
)

func TestM15InvokeOnce(t *testing.T) {
	fail := errors.New("downstream")
	calls := 0
	body := func(ctx context.Context, in int) (int, error) {
		calls++
		return in, fail
	}
	inner := 0
	double := func(name string, next intMethod) intMethod {
		return func(ctx context.Context, in int) (int, error) {
			inner++
			v, err := next(ctx, in)
			if x, e := next(ctx, in+1); x != 0 || e != aspect.ErrNextCalled {
				t.Fatalf("second call: %d, %v", x, e)
			}
			return v, err
		}
	}
	for i := 1; i <= 2; i++ {
		v, err := aspect.InvokeOnce(t.Context(), "pay", i, body, double, double)
		if err != fail || v != i || calls != i || inner != 2*i {
			t.Fatalf("call %d: %d %v calls=%d advice=%d", i, v, err, calls, inner)
		}
	}
	if v, err := aspect.InvokeOnce(t.Context(), "pay", 1, body, nil); err == nil || v != 0 || calls != 2 {
		t.Fatalf("nil advice: %d %v body=%d", v, err, calls)
	}
	// Legacy chains may retry intentionally.
	retry := func(_ string, next intMethod) intMethod {
		return func(ctx context.Context, in int) (int, error) {
			_, _ = next(ctx, in)
			return next(ctx, in+1)
		}
	}
	fn, err := aspect.Bind("pay", body, retry)
	if err != nil {
		t.Fatal(err)
	}
	if v, e := fn(t.Context(), 4); e != fail || v != 5 || calls != 4 {
		t.Fatalf("legacy retry: %d %v body=%d", v, e, calls)
	}
	t.Log("per-call, per-layer next guard; original result and error retained; Bind still permits retries")
}

func TestM15ConcurrentNext(t *testing.T) {
	const n = 32
	var runs, rejected atomic.Int32
	body := func(ctx context.Context, in int) (int, error) {
		runs.Add(1)
		return in, nil
	}
	race := func(_ string, next intMethod) intMethod {
		return func(ctx context.Context, in int) (int, error) {
			var group sync.WaitGroup
			for range n {
				group.Go(func() {
					v, err := next(ctx, in)
					switch {
					case v == in && err == nil:
					case v == 0 && err == aspect.ErrNextCalled:
						rejected.Add(1)
					default:
						t.Errorf("unexpected result: %d %v", v, err)
					}
				})
			}
			group.Wait()
			return in, nil
		}
	}
	if _, err := aspect.InvokeOnce(t.Context(), "pay", 42, body, race); err != nil || runs.Load() != 1 || rejected.Load() != n-1 {
		t.Fatalf("calls=%d rejected=%d err=%v", runs.Load(), rejected.Load(), err)
	}
	t.Log("32 concurrent delegates, 1 body entry, 31 rejections")
}
