package fake_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/hyperf/hf/hftest/fake"
	"github.com/hyperf/hf/kernel"
)

type paid struct{ stopped bool }

func (p *paid) IsPropagationStopped() bool { return p.stopped }

func TestEventsCounts(t *testing.T) {
	for _, names := range [][]string{nil, {"paid", ""}, {"paid", "paid"}} {
		if _, err := fake.NewEvents(names...); err == nil {
			t.Fatal("accepted invalid event names", names)
		}
	}
	key := reflect.TypeFor[paid]().PkgPath() + ".paid"
	e, err := fake.NewEvents(key, "paid")
	if err != nil {
		t.Fatal(err)
	}
	other, err := fake.NewEvents(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := kernel.Publish(t.Context(), e.Bus(), new(paid)); err != nil {
		t.Fatal(err)
	}
	if err := e.Bus().Dispatch(t.Context(), "Paid", nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		events *fake.Events
		name   string
		count  int
		known  bool
	}{
		{e, key, 1, true}, {e, "paid", 0, true}, {e, "Paid", 0, false}, {other, key, 0, true},
	} {
		if count, known := tc.events.Count(tc.name); count != tc.count || known != tc.known {
			t.Errorf("Count(%q) = %d, %t, want %d, %t", tc.name, count, known, tc.count, tc.known)
		}
	}
}

func TestEventsPropagation(t *testing.T) {
	failure := errors.New("listener failed")
	for _, tc := range []struct {
		name     string
		priority int
		err      error
		want     int
	}{
		{"stop", 1, nil, 0},
		{"early-error", 1, failure, 0},
		{"same-priority-error", 0, failure, 1},
	} {
		e, err := fake.NewEvents(tc.name)
		if err != nil {
			t.Fatal(err)
		}
		err = e.Bus().On(tc.name, tc.priority, func(_ context.Context, payload any) error {
			payload.(*paid).stopped = true
			return tc.err
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.Bus().Dispatch(t.Context(), tc.name, new(paid)); err != tc.err {
			t.Fatalf("%s returned %v, want %v", tc.name, err, tc.err)
		}
		if n, ok := e.Count(tc.name); !ok || n != tc.want {
			t.Fatalf("%s reached listener %d times, want %d", tc.name, n, tc.want)
		}
	}
}

func TestEventsConcurrent(t *testing.T) {
	e, err := fake.NewEvents("paid")
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			if err := e.Bus().Dispatch(t.Context(), "paid", nil); err != nil {
				t.Error(err)
			}
			if n, ok := e.Count("paid"); !ok || n < 1 {
				t.Error("missing dispatch")
			}
		})
	}
	group.Wait()
	if n, ok := e.Count("paid"); !ok || n != 16 {
		t.Fatalf("Count = %d, %t", n, ok)
	}
}
