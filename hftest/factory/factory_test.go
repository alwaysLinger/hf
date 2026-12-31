package factory_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hyperf/hf/database/transaction"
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
	scope := new(transaction.Scope)
	saves := 0
	save := func(c context.Context, fn func(*transaction.Scope) error) error {
		saves++
		if c != ctx {
			t.Fatal("savepoint lost context")
		}
		return fn(scope)
	}
	rejected := errors.New("rejected")
	var seen []int
	write := func(c context.Context, tx *transaction.Scope, n int) error {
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
	var row *factory.RowError
	if !errors.As(err, &row) || row.Row != 3 || !errors.Is(err, rejected) ||
		saves != 1 || !slices.Equal(seen, []int{101, 102, 103}) {
		t.Fatal(saves, seen, err)
	}
}

func TestCreateManyRowError(t *testing.T) {
	save := func(_ context.Context, fn func(*transaction.Scope) error) error {
		return fn(new(transaction.Scope))
	}
	cause := errors.New("duplicate")
	for _, reject := range []int{3, 30} {
		calls := 0
		err := factory.CreateMany(t.Context(), save, make([]int, 31), func(context.Context, *transaction.Scope, int) error {
			calls++
			if calls == reject {
				return cause
			}
			return nil
		})
		wrapped := fmt.Errorf("import: %w", err)
		var row *factory.RowError
		if calls != reject || !errors.As(wrapped, &row) || row.Row != reject || row.Err != cause || !errors.Is(wrapped, cause) {
			t.Fatalf("expected row %d after %d calls, got %v", reject, calls, wrapped)
		}
		if err.Error() != fmt.Sprintf("factory: row %d: duplicate", reject) {
			t.Fatal("changed error text", err)
		}
	}
}

func TestCreateManyCancellation(t *testing.T) {
	for _, stop := range []int{0, 1, 2} {
		ctx, cancel := context.WithCancel(t.Context())
		if stop == 0 {
			cancel()
		}
		saves, writes := 0, 0
		save := func(_ context.Context, fn func(*transaction.Scope) error) error {
			saves++
			return fn(new(transaction.Scope))
		}
		err := factory.CreateMany(ctx, save, []int{1, 2}, func(context.Context, *transaction.Scope, int) error {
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
		// Only cancellation observed between two writes identifies a next row.
		var row *factory.RowError
		if errors.As(err, &row) != (stop == 1) || (row != nil && row.Row != 2) {
			t.Fatalf("cancel after %d: unexpected row attribution %v", stop, err)
		}
	}
}
