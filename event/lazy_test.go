package event

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestLazySnapshot(t *testing.T) {
	d, err := NewNamed(map[string][]string{"handled": {"request"}, "terminated": {"request"}})
	if err != nil {
		t.Fatal(err)
	}
	finish, err := d.BeginBinding()
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	payload := new(int)
	makeValue := func() any { calls++; return payload }
	if d.DispatchLazy(t.Context(), "handled", makeValue) == nil || calls != 0 {
		t.Fatal("dispatch during binding")
	}
	finish()
	if err := d.DispatchLazy(t.Context(), "handled", makeValue); err != nil || calls != 0 {
		t.Fatal(err, calls)
	}
	stop := errors.New("stop")
	var seen []int
	for _, p := range []int{1, 2, 3} {
		if err := d.On("request", p, func(_ context.Context, v any) error {
			if v != payload {
				t.Error("not the same payload")
			}
			seen = append(seen, p)
			if p == 2 {
				return stop
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.DispatchLazy(t.Context(), "handled", makeValue); err != nil || calls != 0 {
		t.Fatal("empty snapshot was not frozen", err, calls)
	}
	if err := d.DispatchLazy(t.Context(), "terminated", makeValue); !errors.Is(err, stop) || calls != 1 || !slices.Equal(seen, []int{3, 2}) {
		t.Fatal(err, calls, seen)
	}
}
