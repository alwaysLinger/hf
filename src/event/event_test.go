package event_test

import (
	"context"
	"errors"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/huangdijia/hyperf-go/src/event"
)

func on(t *testing.T, d *event.Dispatcher, name string, priority int, fn event.Listener) {
	t.Helper()
	if err := d.On(name, priority, fn); err != nil {
		t.Fatal(err)
	}
}

func TestOrderAndDuplicates(t *testing.T) {
	d := event.New()
	record := func(id string) event.Listener {
		return func(_ context.Context, payload any) error {
			trace := payload.(*[]string)
			*trace = append(*trace, id)
			return nil
		}
	}
	a := record("A")
	on(t, d, "change", math.MinInt, record("low"))
	on(t, d, "change", 0, a)
	on(t, d, "other", 0, record("other"))
	on(t, d, "change", math.MaxInt, record("high"))
	on(t, d, "change", 0, record("B"))
	on(t, d, "change", 0, a)
	for range 2 {
		var got []string
		if err := d.Dispatch(t.Context(), "change", &got); err != nil {
			t.Fatal(err)
		}
		if want := []string{"high", "A", "B", "A", "low"}; !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

type message struct {
	stopped bool
	checks  int
	value   string
}

func (m *message) IsPropagationStopped() bool {
	m.checks++
	return m.stopped
}

func TestPropagation(t *testing.T) {
	failure := errors.New("failed")
	for _, tc := range []struct {
		name          string
		before, after bool
		failure       error
		want          string
		checks        int
	}{
		{"stop", false, true, nil, "A", 1},
		{"pre_stopped", true, true, nil, "A", 1},
		{"resume", true, false, nil, "AB", 2},
		{"failure_before_stop", false, true, failure, "A", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := event.New()
			m := &message{stopped: tc.before}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			on(t, d, "e", 0, func(c context.Context, p any) error {
				if c != ctx || p != m {
					t.Fatal("context or payload replaced")
				}
				p.(*message).value = "A"
				m.stopped = tc.after
				return tc.failure
			})
			on(t, d, "e", 0, func(_ context.Context, p any) error {
				p.(*message).value += "B"
				return nil
			})
			if err := d.Dispatch(ctx, "e", m); err != tc.failure {
				t.Fatalf("got error %v, want original %v", err, tc.failure)
			}
			if m.value != tc.want || m.checks != tc.checks {
				t.Fatalf("got %+v, want %q and %d checks", m, tc.want, tc.checks)
			}
		})
	}
}

func TestNamedCacheAndReentrancy(t *testing.T) {
	var d event.Dispatcher
	ctx := t.Context()
	if err := d.Dispatch(ctx, "empty", nil); err != nil {
		t.Fatal(err)
	}
	unexpected := func(context.Context, any) error { return errors.New("late registration was visible") }
	on(t, &d, "empty", 0, unexpected)
	if err := d.Dispatch(ctx, "empty", nil); err != nil {
		t.Fatal(err)
	}
	var calls int
	on(t, &d, "outer", 0, func(ctx context.Context, p any) error {
		on(t, &d, "outer", 1, unexpected)
		on(t, &d, "inner", 0, func(context.Context, any) error { calls++; return nil })
		return d.Dispatch(ctx, "inner", p)
	})
	for range 2 {
		if err := d.Dispatch(ctx, "outer", nil); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatalf("got %d inner calls, want 2", calls)
	}
}

func TestConcurrentAccess(t *testing.T) {
	d := event.New()
	var hits atomic.Int64
	fn := func(context.Context, any) error { hits.Add(1); return nil }
	var wg sync.WaitGroup
	ctx := t.Context()
	for range 24 {
		wg.Go(func() {
			if err := d.On("e", 0, fn); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for range 24 {
		wg.Go(func() {
			if err := d.Dispatch(ctx, "e", nil); err != nil {
				t.Error(err)
			}
			if err := d.On("e", 1, fn); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := hits.Load(); got != 24*24 {
		t.Fatalf("got %d calls", got)
	}
}

func TestInvalidArguments(t *testing.T) {
	d := event.New()
	if d.On("", 0, func(context.Context, any) error { return nil }) == nil || d.On("e", 0, nil) == nil || d.Dispatch(t.Context(), "", nil) == nil {
		t.Fatal("invalid argument accepted")
	}
}
