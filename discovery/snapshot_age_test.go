package discovery

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestSnapshotAge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := New()
		a, b := Node{"http://a", 1}, Node{"http://b", 1}
		nodes := []Node{a, b}
		next := func(want Node, failure error) {
			t.Helper()
			if got, err := p.Next(); got != want || !errors.Is(err, failure) {
				t.Fatalf("Next = %v, %v; want %v, %v", got, err, want, failure)
			}
		}
		require(t, p.Replace(nodes))
		time.Sleep(24 * time.Hour)
		next(a, nil) // No age limit by default.
		require(t, p.SetMaxSnapshotAge(time.Second))
		next(Node{}, ErrStaleSnapshot) // Enabling the policy cannot renew old addresses.
		require(t, p.SetMaxSnapshotAge(0))
		next(b, nil)
		require(t, p.SetMaxSnapshotAge(2*time.Second))
		require(t, p.Replace(nodes))
		time.Sleep(time.Second - time.Nanosecond)
		require(t, p.SetMaxSnapshotAge(time.Second))
		if err := p.SetMaxSnapshotAge(-1); !errors.Is(err, ErrInvalid) {
			t.Fatalf("negative age: %v", err)
		}
		next(a, nil)
		time.Sleep(time.Nanosecond)
		next(Node{}, ErrStaleSnapshot)
		if p.Len() != 2 {
			t.Fatal("expiry discarded the last snapshot")
		}
		require(t, p.Replace(nodes))
		next(b, nil) // Equal snapshots renew without resetting the cursor.
		require(t, p.Replace(nil))
		time.Sleep(time.Second)
		next(Node{}, ErrNoNodes)
	})
}

type snapshotLookup func() ([]Node, error)

func (r snapshotLookup) Resolve(context.Context, string) ([]Node, error) { return r() }

func TestSnapshotRefreshAge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, err := NewResilient(1, time.Second)
		require(t, err)
		require(t, p.SetMaxSnapshotAge(time.Second))
		d := delayed{make(chan struct{}), make(chan struct{})}
		done := make(chan error, 1)
		go func() { done <- p.Refresh(t.Context(), d, "first") }()
		<-d.started
		a := Node{"http://a", 1}
		live := snapshotLookup(func() ([]Node, error) { return []Node{a}, nil })
		require(t, p.Refresh(t.Context(), live, "orders"))
		_, report, err := p.Acquire()
		require(t, err)
		report(ErrResponse)
		time.Sleep(time.Second / 2)
		// None of these outcomes confirms that the current list is fresh.
		close(d.release)
		require(t, <-done)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		canceled := snapshotLookup(func() ([]Node, error) {
			cancel()
			return live()
		})
		if err := p.Refresh(ctx, canceled, "orders"); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		failed := snapshotLookup(func() ([]Node, error) { return nil, ErrResponse })
		if err := p.Refresh(t.Context(), failed, "orders"); !errors.Is(err, ErrResponse) {
			t.Fatal(err)
		}
		if err := p.Replace([]Node{a, a}); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
		time.Sleep(time.Second / 2)
		// The cooldown has elapsed, but an expired snapshot cannot own a probe.
		if n, finish, err := p.Acquire(); !errors.Is(err, ErrStaleSnapshot) || n != (Node{}) || finish != nil {
			t.Fatalf("expired probe: %v, %v", n, err)
		}
		require(t, p.Refresh(t.Context(), live, "orders"))
		if _, err := p.Next(); !errors.Is(err, ErrNoNodes) {
			t.Fatal("refresh forgot ejection", err)
		}
		n, report, err := p.Acquire()
		require(t, err)
		if n != a {
			t.Fatal(n)
		}
		// A probe started while fresh can still report after expiry.
		time.Sleep(time.Second)
		report(nil)
		if _, err := p.Next(); !errors.Is(err, ErrStaleSnapshot) {
			t.Fatal("probe renewed the snapshot", err)
		}
		require(t, p.Refresh(t.Context(), live, "orders"))
		if n, err := p.Next(); err != nil || n != a {
			t.Fatal("lost in-flight probe result", n, err)
		}
	})

	// Race policy changes and fresh snapshots against both selection paths.
	p := New()
	nodes := []Node{{"http://orders", 1}}
	require(t, p.Replace(nodes))
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for i := range 50 {
				if err := p.SetMaxSnapshotAge(time.Duration(i%2) * time.Hour); err != nil {
					t.Error(err)
				}
				if err := p.Replace(nodes); err != nil {
					t.Error(err)
				}
				if n, err := p.Next(); err != nil || n != nodes[0] {
					t.Error(n, err)
				}
				n, finish, err := p.Acquire()
				if err != nil || n != nodes[0] {
					t.Error(n, err)
					return
				}
				finish(nil)
			}
		})
	}
	wg.Wait()
}
