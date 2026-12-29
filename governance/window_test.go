package governance

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestWindowBreaker(t *testing.T) {
	if _, err := NewWindowBreaker(1, 0, time.Second); err == nil {
		t.Fatal("empty window")
	}
	synctest.Test(t, func(t *testing.T) {
		b, err := NewWindowBreaker(2, 5*time.Second, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		p := Policy{Attempts: 3, Breaker: b}
		down := errors.New("down")
		call := func(out, want error) {
			t.Helper()
			got := p.Do(t.Context(), true, func(error) bool { return true }, func(context.Context, int) error { return out })
			if got != want {
				t.Fatalf("got %v, want %v", got, want)
			}
		}
		call(down, down)
		call(nil, nil) // Three attempts count only once.
		time.Sleep(5 * time.Second)
		call(down, down)
		call(nil, nil)
		stale, _ := b.begin()
		call(down, down)
		b.end(stale, false, false)
		call(nil, ErrOpen)
		time.Sleep(time.Second)
		probe, err := b.begin()
		if err != nil {
			t.Fatal(err)
		}
		call(nil, ErrOpen)
		b.end(probe, true, false)
		call(nil, ErrOpen)
		time.Sleep(time.Second)
		call(nil, nil)
		call(down, down)
		call(nil, nil)
	})
}

func TestRetrySchedule(t *testing.T) {
	if _, err := ExponentialBackoff(2, 1); err == nil {
		t.Fatal("accepted inverted limits")
	}
	huge, _ := ExponentialBackoff(math.MaxInt64/2+1, math.MaxInt64)
	if huge(99) != math.MaxInt64 {
		t.Fatal("duration overflow")
	}
	synctest.Test(t, func(t *testing.T) {
		p := Policy{Attempts: 5, Backoff: time.Second}
		retry := func(error) bool { return true }
		down := errors.New("offline")
		exponential, _ := ExponentialBackoff(time.Second, 3*time.Second)
		for _, tc := range []struct {
			delay func(int) time.Duration
			want  []int
		}{
			{nil, []int{0, 1, 2, 3, 4}},
			{exponential, []int{0, 1, 3, 6, 9}},
			{func(int) time.Duration { return -1 }, []int{0}},
		} {
			var got []int
			start := time.Now()
			err := p.DoWithBackoff(t.Context(), true, retry, tc.delay, func(context.Context, int) error {
				got = append(got, int(time.Since(start)/time.Second))
				return down
			})
			if err != down || !slices.Equal(got, tc.want) {
				t.Fatal(got, err)
			}
		}
		calls := 0
		fn := func(context.Context, int) error { calls++; return down }
		if err := p.DoWithBackoff(t.Context(), false, retry, exponential, fn); err != down || calls != 1 {
			t.Fatal("write replayed", calls, err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		defer cancel()
		if err := p.DoWithBackoff(ctx, true, retry, exponential, fn); err != context.DeadlineExceeded || calls != 3 {
			t.Fatal("deadline not respected", calls, err)
		}
	})
}

func TestRetryInterruption(t *testing.T) {
	for _, which := range []string{"cancel", "quota"} {
		t.Run(which, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b, _ := NewBreaker(1, time.Minute)
				p := Policy{Attempts: 2, Breaker: b, Backoff: time.Second}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				want := context.Canceled
				if which == "quota" {
					p.Bucket, _ = NewBucket(0.5, 1)
					want = ErrLimited
				} else {
					time.AfterFunc(time.Millisecond, cancel)
				}
				calls := 0
				retry := func(error) bool { return true }
				err := p.Do(ctx, true, retry, func(context.Context, int) error {
					calls++
					return errors.New("temporary")
				})
				if err != want || calls != 1 {
					t.Fatal("interrupted retry", err, calls)
				}
				// Neither local outcome counts the earlier transient failure
				// as the final dependency outcome. One token refills in 2s.
				time.Sleep(2 * time.Second)
				err = p.Do(t.Context(), true, retry, func(context.Context, int) error { calls++; return nil })
				if err != nil || calls != 2 {
					t.Fatal("expected recovery", err, calls)
				}
			})
		})
	}
}
