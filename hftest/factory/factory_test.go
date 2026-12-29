package factory_test

import (
	"context"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hyperf/hf/data"
	"github.com/hyperf/hf/hftest/factory"
)

func TestFactoryStates(t *testing.T) {
	type order struct {
		id    uint64
		steps []string
	}
	base := factory.New(func(seq uint64) order {
		return order{seq, []string{"new"}}
	})
	step := func(s string) func(*order) {
		return func(o *order) { o.steps = append(o.steps, s) }
	}
	// Derive siblings from a long enough chain to expose shared spare capacity.
	paid := base.State(step("saved")).State(step("sent")).State(step("paid"))
	left := paid.State(step("refund"))
	right := paid.State(step("ship"))
	for _, tc := range []struct {
		factory factory.Factory[order]
		want    string
	}{
		{base, "new"}, {paid, "new saved sent paid"},
		{left, "new saved sent paid refund"}, {right, "new saved sent paid ship"},
	} {
		if got := tc.factory.Make(0); got.id != 0 || strings.Join(got.steps, " ") != tc.want {
			t.Fatalf("Make(0) = %+v, want %s", got, tc.want)
		}
	}
	first, err := left.MakeMany(101, 3)
	if err != nil || len(first) != 3 {
		t.Fatal(first, err)
	}
	again, err := left.MakeMany(101, 3)
	if err != nil || !reflect.DeepEqual(first, again) {
		t.Fatalf("second batch = %v, %v, first = %v", again, err, first)
	}
	first[0].steps[0] = "changed"
	for i, o := range again {
		if o.id != uint64(101+i) || o.steps[0] != "new" || first[1].steps[0] != "new" {
			t.Fatalf("non-independent orders: %v, %v", first, again)
		}
	}
}

func TestFactoryRange(t *testing.T) {
	calls := 0
	f := factory.New(func(n uint64) uint64 { calls++; return n })
	if rows, err := f.MakeMany(math.MaxUint64, 0); err != nil || rows == nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	for _, n := range []int{-1, 2, math.MaxInt} {
		if _, err := f.MakeMany(math.MaxUint64, n); err == nil {
			t.Fatalf("accepted invalid count %d at MaxUint64", n)
		}
	}
	if calls != 0 {
		t.Fatalf("unexpected builds: %d", calls)
	}
	got, err := f.MakeMany(math.MaxUint64-1, 2)
	if err != nil || !slices.Equal(got, []uint64{math.MaxUint64 - 1, math.MaxUint64}) {
		t.Fatal(got, err)
	}
}

func TestCreateMany(t *testing.T) {
	ctx := t.Context()
	scope := new(data.Scope)
	saves := 0
	save := func(c context.Context, fn func(*data.Scope) error) error {
		saves++
		if c != ctx {
			t.Fatal("savepoint lost context")
		}
		return fn(scope)
	}
	rejected := errors.New("rejected")
	var seen []int
	write := func(c context.Context, tx *data.Scope, n int) error {
		if c != ctx || tx != scope {
			t.Fatal("writer received a different context or scope")
		}
		seen = append(seen, n)
		if n == 103 {
			return rejected
		}
		return nil
	}
	if err := factory.CreateMany(ctx, save, nil, write); err != nil || saves != 0 || len(seen) != 0 {
		t.Fatal(saves, seen, err)
	}
	if factory.CreateMany(ctx, nil, []int{1}, write) == nil ||
		factory.CreateMany(ctx, save, []int{1}, nil) == nil || saves != 0 || len(seen) != 0 {
		t.Fatal("expected incomplete callbacks to fail before opening a savepoint")
	}
	err := factory.CreateMany(ctx, save, []int{101, 102, 103, 104}, write)
	if !errors.Is(err, rejected) || !strings.Contains(err.Error(), "row 3") ||
		saves != 1 || !slices.Equal(seen, []int{101, 102, 103}) {
		t.Fatal(saves, seen, err)
	}
}

func TestCreateManyCancellation(t *testing.T) {
	for _, stop := range []int{0, 1, 2} {
		ctx, cancel := context.WithCancel(t.Context())
		if stop == 0 {
			cancel()
		}
		saves, writes := 0, 0
		save := func(_ context.Context, fn func(*data.Scope) error) error {
			saves++
			return fn(new(data.Scope))
		}
		err := factory.CreateMany(ctx, save, []int{1, 2}, func(context.Context, *data.Scope, int) error {
			writes++
			if writes == stop {
				cancel()
			}
			return nil
		})
		cancel()
		if !errors.Is(err, context.Canceled) || writes != stop || saves != min(1, stop) {
			t.Fatalf("cancel after %d: saves=%d writes=%d err=%v", stop, saves, writes, err)
		}
	}
}
