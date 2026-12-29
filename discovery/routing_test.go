package discovery

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestNodeRecovery(t *testing.T) {
	if _, err := NewResilient(0, time.Second); err != ErrInvalid {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		p, err := NewResilient(2, time.Second)
		require(t, err)
		nodes := []Node{{"http://a", 1}}
		require(t, p.Replace(nodes))
		get := func() func(error) {
			t.Helper()
			_, finish, err := p.Acquire()
			require(t, err)
			return finish
		}
		blocked := func() {
			t.Helper()
			if _, err := p.Next(); err != ErrNoNodes {
				t.Fatal("Next selected an isolated node")
			}
			if _, _, err := p.Acquire(); err != ErrNoNodes {
				t.Fatal("expected ejection", err)
			}
		}
		stale := get()
		first := get()
		first(ErrResponse)
		first(ErrResponse)
		get()(nil)
		get()(ErrResponse)
		get()(ErrResponse)
		stale(nil)
		nodes[0].Weight++
		require(t, p.Replace(nodes))
		blocked()
		time.Sleep(time.Second)
		var probes atomic.Int32
		var finish func(error)
		var wg sync.WaitGroup
		for range 32 {
			wg.Go(func() {
				if _, done, err := p.Acquire(); err == nil {
					if probes.Add(1) == 1 {
						finish = done
					}
				} else if err != ErrNoNodes {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if probes.Load() != 1 {
			t.Fatal(probes.Load())
		}
		blocked()
		finish(context.Canceled)
		get()(ErrResponse)
		blocked()
		time.Sleep(time.Second)
		get()(nil)
		stale = get()
		require(t, p.Replace(nil))
		require(t, p.Replace(nodes))
		stale(ErrResponse)
		get()(ErrResponse)
		get()(nil)
	})
}

func TestWeightedRandom(t *testing.T) {
	a, b := New(), New()
	for _, p := range []*Pool{a, b} {
		p.UseWeightedRandom(42)
		require(t, p.Replace([]Node{{"http://a", 3}, {"http://b", 0}}))
	}
	count := 0
	for range 10000 {
		x, err := a.Next()
		require(t, err)
		y, err := b.Next()
		require(t, err)
		if x != y {
			t.Fatal("seeded choices differ")
		}
		if x.URL == "http://a" {
			count++
		}
	}
	if count < 7200 || count > 7800 {
		t.Fatal(count)
	}
}

type groupRegistry struct {
	Resolver
	failAt, beatAt string
	events         []string
}

func (r *groupRegistry) Register(_ context.Context, v Instance) error {
	r.events = append(r.events, "+"+v.ID)
	if v.ID == r.failAt {
		return ErrResponse
	}
	return nil
}

func (r *groupRegistry) Deregister(ctx context.Context, v Instance) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.events = append(r.events, "-"+v.ID)
	if v.ID == "b" {
		return ErrMissing
	}
	return nil
}

func (r *groupRegistry) Heartbeat(ctx context.Context, v Instance) error {
	if v.ID == r.beatAt {
		return ErrResponse
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestGroupRollback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := Node{"http://localhost:8010", 1}
		instances := []Instance{{"one", "a", node}, {"two", "b", node}, {"three", "c", node}}
		r := &groupRegistry{failAt: "c"}
		if _, err := RegisterGroup(t.Context(), r, []Instance{instances[0], instances[0]}); err != ErrInvalid || len(r.events) != 0 {
			t.Fatal(err, r.events)
		}
		_, err := RegisterGroup(t.Context(), r, instances)
		if !errors.Is(err, ErrResponse) || !errors.Is(err, ErrMissing) || !slices.Equal(r.events, []string{"+a", "+b", "+c", "-b", "-a"}) {
			t.Fatal(err, r.events)
		}
		for _, beat := range []string{"b", ""} {
			ctx, cancel := context.WithCancel(t.Context())
			r := &groupRegistry{beatAt: beat}
			reg, err := RegisterGroup(ctx, r, instances)
			require(t, err)
			if beat == "" {
				cancel()
			}
			<-reg.Done()
			cancel()
			for range 2 {
				err := reg.Close()
				if errors.Is(err, ErrResponse) != (beat != "") || !errors.Is(err, ErrMissing) {
					t.Fatal(err)
				}
			}
			if !slices.Equal(r.events, []string{"+a", "+b", "+c", "-c", "-b", "-a"}) {
				t.Fatal(r.events)
			}
		}
	})
}
