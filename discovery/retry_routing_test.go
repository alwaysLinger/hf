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

func TestRetryHistory(t *testing.T) {
	a, b, c := Node{"http://a", 9}, Node{"http://b", 2}, Node{"http://c", 1}
	t.Run("eligible weights", func(t *testing.T) {
		d := Node{"http://a/other", 3}
		for _, random := range []bool{false, true} {
			p, control := New(), New()
			require(t, p.Replace([]Node{a, b, c, d}))
			require(t, control.Replace([]Node{c, d}))
			if random {
				p.UseWeightedRandom(42)
				control.UseWeightedRandom(42)
			}
			p.SetPreferUntriedNodesOnRetry(true)
			for range 100 {
				got, done, err := p.AcquireWithHistory([]string{a.URL, b.URL})
				require(t, err)
				done(nil)
				want, err := control.Next()
				require(t, err)
				if got != want || p.current[0] != 0 || p.current[1] != 0 {
					t.Fatalf("random=%v got %v want %v currents %v", random, got, want, p.current)
				}
			}
		}
	})
	t.Run("independent settings", func(t *testing.T) {
		p := New()
		require(t, p.Replace([]Node{a, b, c}))
		get := func(want Node) {
			t.Helper()
			n, done, err := p.AcquireWithHistory([]string{b.URL, a.URL})
			require(t, err)
			done(nil)
			if n != want {
				t.Fatalf("got %v want %v", n, want)
			}
		}
		get(a)
		p.SetPreferUntriedNodesOnRetry(true)
		n, done, err := p.AcquireForRetry(a.URL)
		require(t, err)
		done(nil)
		if n != b {
			t.Fatalf("single previous URL got %v want %v", n, b)
		}
		get(c)
		p.SetPreferDifferentNodeOnRetry(true)
		get(c)
		p.SetPreferUntriedNodesOnRetry(false)
		get(b)
		p.SetPreferDifferentNodeOnRetry(false)
		get(a)
	})
	t.Run("fallback and probe", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			p, err := NewResilient(1, time.Second)
			require(t, err)
			require(t, p.Replace([]Node{a, b, c}))
			p.SetPreferUntriedNodesOnRetry(true)
			get := func(want Node, history ...string) func(error) {
				t.Helper()
				n, done, err := p.AcquireWithHistory(history)
				require(t, err)
				if n != want {
					t.Fatalf("history %v got %v want %v", history, n, want)
				}
				return done
			}
			get(a)(ErrResponse)
			time.Sleep(time.Second)
			// A is now probeable, but C has not been tried.
			get(c, a.URL, b.URL)(nil)
			probe := get(a, a.URL, b.URL, c.URL)
			// With A busy and no untried candidate, still prefer C to B.
			get(c, c.URL, b.URL)(nil)
			require(t, p.Replace([]Node{a}))
			history := []string{b.URL, a.URL}
			if _, done, err := p.AcquireWithHistory(history); err != ErrNoNodes || done != nil {
				t.Fatal("busy probe", err)
			}
			probe(context.Canceled)
			get(a, history...)(nil)
			require(t, p.SetMaxSnapshotAge(time.Second))
			time.Sleep(time.Second)
			if _, done, err := p.AcquireWithHistory(history); err != ErrStaleSnapshot || done != nil {
				t.Fatal("expired snapshot", err)
			}
		})
	})
}
