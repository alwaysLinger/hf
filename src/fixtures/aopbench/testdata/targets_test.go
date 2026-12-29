package catalog

import (
	"context"
	"testing"

	"github.com/hyperf/hf/src/aop"
)

func first(xs ...int) int    { return xs[0] }
func shifted(xs ...int) int  { return xs[0] }
func replaced(xs ...int) int { return xs[0] }

func shift(xs *[]int) { *xs = (*xs)[1:] }

func readSlice(p aop.Point) {
	xs, ok := aop.Arg[[]int](p, "xs")
	if !ok || xs[1] != 2 {
		panic("lost variadic arguments")
	}
	_ = p.Proceed()
}

var replacement = []int{7}

func replaceSlice(p aop.Point) {
	if err := aop.SetArg(p, "xs", replacement); err != nil {
		panic(err)
	}
	_ = p.Proceed()
}

var _ = aop.Require(aop.Bind(first, aop.Around(readSlice)))
var _ = aop.Require(aop.Bind(shifted, aop.Before(shift)))
var _ = aop.Require(aop.Bind(replaced, aop.Around(replaceSlice)))

func echoAdvice[T any](_ context.Context, p aop.Point) {
	if _, ok := aop.Arg[T](p, "x"); !ok {
		panic(aop.ErrBinding)
	}
	_ = p.Proceed()
}

//hyperf:aspect echoAdvice
func echo[T any](x T) T { return x }

type box[T any] struct{ value T }

func boxAdvice[T any](p aop.Point) {
	if _, ok := aop.Receiver[*box[T]](p); !ok {
		panic("missing receiver")
	}
	_ = p.Proceed()
	if _, ok := aop.Result[T](p, 0); !ok {
		panic("missing result")
	}
}

//hyperf:aspect boxAdvice
func (b *box[T]) get() T { return b.value }

// A defined int has the same underlying representation but must miss both bindings.
type otherInt int

func exact[T any](n T) T          { return n }
func exactFirst[T any](xs ...T) T { return xs[0] }

var _ = aop.Require(aop.Bind(exact[int], aop.Before(increment)))
var _ = aop.Require(aop.Bind(exactFirst[int], aop.Before(shift)))

// Each call owns its counter. The final result proves the body ran twice.
func pointAttempt(calls *int) int { *calls += 1; return *calls }

func contextAttempt(ctx context.Context, calls *int) int {
	return checkAttempt(ctx, calls, context.Background())
}

func changedAttempt(request context.Context, calls *int) int {
	return checkAttempt(request, calls, context.TODO())
}

func checkAttempt(ctx context.Context, calls *int, want context.Context) int {
	*calls++
	if *calls == 1 {
		want = child
	}
	if ctx != want {
		panic("context leaked between attempts")
	}
	return *calls
}

func twicePoint(p aop.Point) {
	for range 2 {
		if err := p.Proceed(); err != nil {
			panic(err)
		}
	}
}

func twiceContext(_ context.Context, p aop.Point) {
	if err := p.ProceedContext(child); err != nil {
		panic(err)
	}
	if err := p.Proceed(); err != nil {
		panic(err)
	}
}

func changeDefault(p aop.Point) {
	if err := aop.SetArg(p, "request", context.TODO()); err != nil {
		panic(err)
	}
	if err := p.ProceedContext(child); err != nil {
		panic(err)
	}
	if err := p.Proceed(); err != nil {
		panic(err)
	}
}

func changedRequest(request context.Context) int {
	if request != child {
		panic("missing context from Before")
	}
	return 1
}

func changeRequest(p aop.BeforePoint) {
	if err := aop.SetArg(p, "request", child); err != nil {
		panic(err)
	}
}

var _ = aop.Require(aop.Bind(pointAttempt, aop.Around(twicePoint)))
var _ = aop.Require(aop.Bind(contextAttempt, aop.Around(twiceContext)))
var _ = aop.Require(aop.Bind(changedAttempt, aop.Around(changeDefault)))
var _ = aop.Require(aop.Bind(changedRequest, aop.Before(changeRequest)))

func withoutContext(n int) int { return n }

func checkChild(ctx context.Context, p aop.BeforePoint) {
	if ctx != child {
		panic(aop.ErrBinding)
	}
	aop.SetArg(p, "n", 2)
}

var _ = aop.Require(aop.Bind(withoutContext, aop.Around(steps.Around), aop.Before(checkChild)))

// Returning a subslice must not allocate a new invocation or result frame.
func page(items []int) ([]int, int64, error) { return items, int64(len(items)), nil }

func trimPage(p aop.AfterPoint) {
	items, ok := aop.Result[[]int](p, 0)
	count, found := aop.Result[int64](p, 1)
	if !ok || !found || aop.Error(p) != nil {
		panic("missing page")
	}
	aop.SetResult(p, 0, items[1:])
	aop.SetResult(p, 1, count-1)
}

var _ = aop.Require(aop.Bind(page, aop.After(trimPage)))

func BenchmarkTargets(b *testing.B) {
	buf := []int{1, 2}
	value := box[int]{3}
	for _, tc := range []struct {
		name string
		fn   func() int
		want int
	}{
		{"Literal", func() int { return first(1, 2) }, 1},
		{"Spread", func() int { return first(buf...) }, 1},
		{"ResliceSpread", func() int { return window(buf...) }, 2},
		{"Replace", func() int { return replaced(1, 2) }, 7},
		{"Shift", func() int { return shifted(1, 2) }, 2},
		{"Generic", func() int { return echo(2) }, 2},
		{"Receiver", value.get, 3},
		{"ExactHit", func() int { return exact(1) }, 2},
		{"ExactMiss", func() int { return int(exact[otherInt](1)) }, 1},
		{"ExactLiteralHit", func() int { return exactFirst(1, 2) }, 2},
		{"ExactLiteralMiss", func() int { return int(exactFirst[otherInt](1, 2)) }, 1},
		{"RepeatPoint", func() int { return pointAttempt(new(int)) }, 2},
		{"RepeatContext", func() int { return contextAttempt(context.Background(), new(int)) }, 2},
		{"AroundSetContext", func() int { return changedAttempt(context.Background(), new(int)) }, 2},
		{"BeforeSetContext", func() int { return changedRequest(context.Background()) }, 1},
		{"ForwardContext", func() int { return withoutContext(1) }, 2},
		{"MultipleResults", func() int {
			items, n, err := page(buf)
			if err != nil || n != 1 || len(items) != 1 {
				panic("incorrect page")
			}
			return items[0]
		}, 2},
	} {
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				if v := tc.fn(); v != tc.want {
					b.Fatalf("got %d, want %d", v, tc.want)
				}
			}
		})
	}
}

// Keep this separate from the zero-allocation controls. The literal's
// backing array can escape when a slice derived from it is written back.
func window(xs ...int) int { return xs[0] }

func reslice(p aop.Point) {
	xs, ok := aop.Arg[[]int](p, "xs")
	if !ok {
		panic("missing slice")
	}
	if err := aop.SetArg(p, "xs", xs[1:]); err != nil {
		panic(err)
	}
	_ = p.Proceed()
}

var _ = aop.Require(aop.Bind(window, aop.Around(reslice)))

func BenchmarkReslice(b *testing.B) {
	for b.Loop() {
		if window(1, 2) != 2 {
			b.Fatal("lost subslice")
		}
	}
}
