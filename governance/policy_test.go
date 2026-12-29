package governance

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _ := NewBucket(2, 2)
		calls := 0
		offline := errors.New("offline")
		p := Policy{Attempts: 3, Backoff: 10 * time.Millisecond, Bucket: b}
		call := func(ctx context.Context, i int) error { calls++; return offline }
		transient := func(err error) bool { return errors.Is(err, offline) }
		if !errors.Is(p.Do(t.Context(), false, transient, call), offline) || calls != 1 {
			t.Fatal("non-idempotent retry")
		}
		if !errors.Is(p.Do(t.Context(), true, transient, call), ErrLimited) || calls != 2 {
			t.Fatal("quota bypass")
		}
		time.Sleep(time.Second)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Millisecond)
		defer cancel()
		if !errors.Is(p.Do(ctx, true, transient, call), context.DeadlineExceeded) || calls != 3 {
			t.Fatal("retry beyond budget")
		}
	})
}
func TestBreaker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _ := NewBreaker(1, time.Second)
		p := Policy{Breaker: b, Attempts: 2}
		fn := func(context.Context, int) error { return errors.New("down") }
		transient := func(error) bool { return true }
		first, _ := b.begin()
		if p.Do(t.Context(), true, transient, fn) == nil {
			t.Fatal()
		}
		b.end(first, false, false)
		if p.Do(t.Context(), true, transient, fn) != ErrOpen {
			t.Fatal("stale completion closed breaker")
		}
		time.Sleep(time.Second)
		ch := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- p.Do(t.Context(), true, transient, func(context.Context, int) error { <-ch; return nil })
		}()
		synctest.Wait()
		if p.Do(t.Context(), false, transient, fn) != ErrOpen {
			t.Fatal("second probe")
		}
		close(ch)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if p.Do(t.Context(), false, transient, fn) == ErrOpen {
			t.Fatal("not closed")
		}
	})
}
func TestDeadlineOpensCircuit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _ := NewBreaker(1, time.Second)
		p := Policy{Breaker: b, Attempts: 2}
		fn := func(ctx context.Context, _ int) error { <-ctx.Done(); return ctx.Err() }
		transient := func(error) bool { return false }
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()
		if e := p.Do(ctx, true, transient, fn); e != context.DeadlineExceeded {
			t.Fatal(e)
		}
		if e := p.Do(t.Context(), true, transient, func(context.Context, int) error { return nil }); e != ErrOpen {
			t.Fatal("missed slow dependency", e)
		}
	})
}
