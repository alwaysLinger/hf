package discovery

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestRetryRouting(t *testing.T) {
	a, b, c := Node{"http://a", 5}, Node{"http://b", 2}, Node{"http://c", 1}
	t.Run("weights", func(t *testing.T) {
		for _, random := range []bool{false, true} {
			pool, others := New(), New()
			require(t, pool.Replace([]Node{a, b, c}))
			require(t, others.Replace([]Node{b, c}))
			if random {
				pool.UseWeightedRandom(42)
				others.UseWeightedRandom(42)
			}
			pool.SetPreferDifferentNodeOnRetry(true)
			for range 100 {
				got, done, err := pool.AcquireForRetry(a.URL)
				require(t, err)
				done(nil)
				want, err := others.Next()
				require(t, err)
				if got != want {
					t.Fatalf("random=%v got %v want %v", random, got, want)
				}
			}
			if pool.current[0] != 0 {
				t.Fatal("excluded node accumulated weight")
			}
		}
	})

	t.Run("switch and snapshot", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			p := New()
			require(t, p.Replace([]Node{a, c}))
			get := func(want Node) {
				t.Helper()
				got, done, err := p.AcquireForRetry(a.URL)
				require(t, err)
				done(nil)
				if got != want {
					t.Fatalf("got %v, want %v", got, want)
				}
			}
			get(a) // default off
			p.SetPreferDifferentNodeOnRetry(true)
			get(c)
			p.SetPreferDifferentNodeOnRetry(false)
			get(a)
			get(a)
			get(c) // toggling did not reset the round-robin cursor
			p.SetPreferDifferentNodeOnRetry(true)
			require(t, p.Replace([]Node{a}))
			get(a)
			require(t, p.SetMaxSnapshotAge(time.Second))
			time.Sleep(time.Second)
			if _, done, err := p.AcquireForRetry(a.URL); err != ErrStaleSnapshot || done != nil {
				t.Fatal("stale fallback", err)
			}
			require(t, p.Replace(nil))
			if _, done, err := p.AcquireForRetry(a.URL); err != ErrNoNodes || done != nil {
				t.Fatal("empty fallback", err)
			}
			require(t, p.Replace([]Node{b}))
			get(b)
		})
	})

	t.Run("probe ownership", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			p, err := NewResilient(1, time.Second)
			require(t, err)
			require(t, p.Replace([]Node{a, b}))
			p.SetPreferDifferentNodeOnRetry(true)
			get := func(avoid string, want Node) func(error) {
				t.Helper()
				n, done, err := p.AcquireForRetry(avoid)
				require(t, err)
				if n != want {
					t.Fatalf("avoiding %q got %v want %v", avoid, n, want)
				}
				return done
			}
			get("", a)(ErrResponse)
			// Cooling A cannot displace healthy B, even when B is the last URL.
			get(b.URL, b)(nil)
			time.Sleep(time.Second)
			// A can be probed now. Avoiding A must leave that probe unclaimed.
			get(a.URL, b)(nil)
			probe := get(b.URL, a)
			get(b.URL, b)(ErrResponse)
			if _, done, err := p.AcquireForRetry(a.URL); err != ErrNoNodes || done != nil {
				t.Fatal("probe busy and B cooling", err)
			}
			probe(context.Canceled)
			// Only A can be probed. Even via fallback it must have a single owner.
			var taken atomic.Int32
			var finish func(error)
			var wg sync.WaitGroup
			for range 16 {
				wg.Go(func() {
					n, done, err := p.AcquireForRetry(a.URL)
					if err == ErrNoNodes {
						return
					}
					if err != nil || n != a || done == nil {
						t.Errorf("probe: %v %v", n, err)
						return
					}
					if taken.Add(1) == 1 {
						finish = done
					}
				})
			}
			wg.Wait()
			if taken.Load() != 1 {
				t.Fatalf("got %d probes", taken.Load())
			}
			finish(nil)
			finish(ErrResponse)
			if got, err := p.Next(); err != nil || got != a {
				t.Fatal("healthy fallback lost", got, err)
			}
		})
	})
}
