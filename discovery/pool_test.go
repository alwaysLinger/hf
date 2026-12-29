package discovery

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestPool(t *testing.T) {
	p := New()
	if _, e := p.Next(); !errors.Is(e, ErrNoNodes) || p.Len() != 0 {
		t.Fatal(e)
	}
	a := Node{"http://a/rpc", 3}
	b := Node{"https://b/rpc", 1}
	nodes := []Node{a, b}
	require(t, p.Replace(nodes))
	nodes[0].URL = "mutated"
	var order string
	for range 8 {
		n, e := p.Next()
		require(t, e)
		switch n {
		case a:
			order += "A"
		case b:
			order += "B"
		default:
			t.Fatal(n)
		}
		require(t, p.Replace([]Node{a, b}))
		if p.Len() != 2 {
			t.Fatal(p.Len())
		}
	}
	if order != "AABAAABA" {
		t.Fatal(order)
	}
	a.Weight = 0
	p2 := New()
	for _, pool := range []*Pool{p, p2} {
		require(t, pool.Replace([]Node{a, b}))
		for _, node := range []Node{a, b, a, b} {
			got, e := pool.Next()
			require(t, e)
			if got.URL != node.URL {
				t.Fatal(got)
			}
		}
	}
	t.Log("Go round robin two instances=AA, smooth 3:1=" + order)
	for _, bad := range [][]Node{{a, a}, {{a.URL, -1}}, {{"ftp://b", 1}}, {{"http://user@b", 1}}, {{"http://b:0", 1}}, {{"http://b:70000", 1}}, {{"http://b/a?x=b", 1}}} {
		if !errors.Is(p.Replace(bad), ErrInvalid) {
			t.Fatal("accepted invalid snapshot")
		}
	}
	if n, e := p.Next(); e != nil || n.URL != a.URL {
		t.Fatal("lost previous snapshot")
	}
	require(t, p.Replace(nil))
	if _, e := p.Next(); !errors.Is(e, ErrNoNodes) || p.Len() != 0 {
		t.Fatal(e)
	}
}

func TestPoolConcurrent(t *testing.T) {
	p := New()
	nodes := []Node{{"http://a", 3}, {"http://b", 1}}
	require(t, p.Replace(nodes))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 100 {
				if err := p.Replace(nodes); err != nil {
					t.Error(err)
					return
				}
				if _, err := p.Next(); err != nil || p.Len() != len(nodes) {
					t.Error(err, p.Len())
					return
				}
			}
		})
	}
	wg.Wait()
}

type fakeRegistry struct {
	resolves int
	beats    int
	clean    bool
	broken   bool
}

func (f *fakeRegistry) Register(context.Context, Instance) error { return nil }
func (f *fakeRegistry) Heartbeat(context.Context, Instance) error {
	f.beats++
	if f.broken {
		return ErrResponse
	}
	return nil
}
func (f *fakeRegistry) Deregister(c context.Context, _ Instance) error {
	f.clean = c.Err() == nil
	return c.Err()
}
func (f *fakeRegistry) Resolve(c context.Context, s string) ([]Node, error) {
	f.resolves++
	switch f.resolves {
	case 1:
		return []Node{{"http://localhost/rpc", 1}}, nil
	case 2:
		return nil, ErrResponse
	default:
		return nil, nil
	}
}

func TestPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := New()
		r := new(fakeRegistry)
		if e := p.Watch(t.Context(), r, "orders", time.Second); !errors.Is(e, ErrResponse) {
			t.Fatal(e)
		}
		if _, err := p.Next(); err != nil {
			t.Fatal("lost snapshot")
		}
		require(t, p.Refresh(t.Context(), r, "orders"))
		if _, e := p.Next(); !errors.Is(e, ErrNoNodes) || p.Len() != 0 {
			t.Fatal("stale node retained after successful empty snapshot")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		defer cancel()
		if e := p.Watch(ctx, r, "orders", time.Second); !errors.Is(e, context.DeadlineExceeded) {
			t.Fatal(e)
		}
	})
}

func TestLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 11*time.Second)
		defer cancel()
		r := new(fakeRegistry)
		if e := Serve(ctx, r, Instance{}); !errors.Is(e, context.DeadlineExceeded) || !r.clean || r.beats != 2 {
			t.Fatal(e, *r)
		}
		r = &fakeRegistry{broken: true}
		if e := Serve(t.Context(), r, Instance{}); !errors.Is(e, ErrResponse) || !r.clean || r.beats != 1 {
			t.Fatal(e, *r)
		}
	})
}

type delayed struct{ started, release chan struct{} }

func (d delayed) Resolve(ctx context.Context, name string) ([]Node, error) {
	if name == "first" {
		close(d.started)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-d.release:
			return []Node{{"http://old", 1}}, nil
		}
	}
	return nil, nil
}

func TestLateRefreshCannotRestoreDrainedPool(t *testing.T) {
	d := delayed{make(chan struct{}), make(chan struct{})}
	p := New()
	require(t, p.Replace([]Node{{"http://old", 1}}))
	done := make(chan error, 1)
	go func() { done <- p.Refresh(t.Context(), d, "first") }()
	<-d.started
	require(t, p.Refresh(t.Context(), d, "second"))
	close(d.release)
	require(t, <-done)
	if _, e := p.Next(); !errors.Is(e, ErrNoNodes) || p.Len() != 0 {
		t.Fatal("late response restored a removed instance")
	}
}
