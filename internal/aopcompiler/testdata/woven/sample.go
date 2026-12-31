package sample

import (
	"context"

	a "github.com/hyperf/hf/aop"
)

var calls, ends int

type LoadConfig struct{ Name string }

//hyperf:annotation LoadConfig Name="load one"
func (s *Store[T]) Load(keys ...T) (value T, count int, err error) {
	defer func() { ends++; count++ }()
	calls++
	return keys[0], len(keys), nil
}

func Outer(_ context.Context, p a.Point) error {
	if cfg, ok := a.Annotation[LoadConfig](p); !ok || cfg.Name != "load one" {
		panic("annotation")
	}
	if p.Meta().Receiver != "*Store[int]" {
		panic(p.Meta().Receiver)
	}
	a.SetResult(p, 8)
	if err := p.Proceed(); err != nil {
		panic(err)
	}
	if x, ok := a.Result[int](p); !ok || x != 4 {
		panic("first attempt")
	}
	if n, ok := a.Result[int](p, 1); !ok || n != 2 {
		panic("defer")
	}
	if a.Arg[[]int](p, "keys")[0] != 1 {
		panic("argument leaked")
	}
	a.SetArg(p, "keys", []int{2})
	if err := p.Proceed(); err != nil {
		panic(err)
	}
	if x, ok := a.Result[int](p); ok || x != 0 {
		panic("stale result")
	}
	if n, ok := a.Result[int](p, 1); !ok || n != 0 {
		panic("missing zero")
	}
	return nil
}

type Inner struct{}

func (Inner) Process(_ context.Context, p a.Point) error {
	if a.Arg[[]int](p, "keys")[0] == 2 {
		a.SetResult(p, 0, 1)
		return nil
	}
	a.SetArg(p, "keys", []int{4})
	return p.Proceed()
}

var _ = a.Require(a.Weave((*Store[int]).Load, a.WithAspect(a.Func(Outer), Inner{})))

type T int

func Echo[T any](v T) T { return v }

var checks, visits int

func Visit(_ context.Context, p a.Point) error { visits++; return p.Proceed() }

var _ = a.Weave(a.Match("Echo"), a.WithAspect(a.Func(Visit)))
var _ = a.Weave(Echo[T], a.WithAspect(a.Func(Check[T])))

func Check[T any](_ context.Context, p a.Point) error {
	checks++
	if p.Meta().HasError || p.Meta().HasContext {
		panic("instance changed roles")
	}
	err := p.Proceed()
	if _, ok := a.Result[T](p); !ok {
		panic("missing result")
	}
	return err
}

var _ = a.Weave(Echo[error], a.WithAspect(a.Func(Check[error])))
var _ = a.Weave(Echo[context.Context], a.WithAspect(a.Func(Check[context.Context])))

func (*Store[_]) Count() int { return 0 }

var _ = a.Weave((*Store[int]).Count, a.WithAspect(a.Func(Visit)))

type scopeKey struct{}

func scope(n int) context.Context { return context.WithValue(context.Background(), scopeKey{}, n) }

var finalized int

func Read(ctx context.Context) (res int) {
	defer func() {
		finalized++
		if res == 5 {
			res = 50
		}
	}()
	if ctx == nil {
		panic("nil context")
	}
	v := ctx.Value(scopeKey{})
	if v == nil {
		return 99 // ProceedContext(nil) normalized to context.Background()
	}
	n := v.(int)
	if n == 3 {
		panic("retry")
	}
	return n
}

func Retry(ctx context.Context, p a.Point) error {
	if err := p.Proceed(); err != nil {
		panic(err)
	}
	a.SetArg(p, "ctx", scope(2))
	// Scope 3 panics in the target; scope 4 panics in the inner aspect after writing a result;
	// scope 5 reads the business defer-modified result in an inner defer and then panics.
	for _, n := range []int{3, 4, 5} {
		func() {
			defer func() {
				if recover() != "retry" {
					panic("wrong panic")
				}
			}()
			_ = p.ProceedContext(scope(n))
		}()
		if x, ok := a.Result[int](p); ok || x != 0 {
			panic("panic leaked results")
		}
		if ctx.Value(scopeKey{}) != 1 || a.Arg[context.Context](p, "ctx").Value(scopeKey{}) != 2 {
			panic("context leaked")
		}
	}
	// ProceedContext(nil) uses context.Background() for that round only.
	if err := p.ProceedContext(nil); err != nil {
		panic(err)
	}
	if x, ok := a.Result[int](p); !ok || x != 99 {
		panic("nil ProceedContext did not use Background")
	}
	return p.Proceed()
}

func BeforePanic(ctx context.Context, p a.Point) error {
	a.SetResult(p, 8)
	if ctx.Value(scopeKey{}) == 4 {
		panic("retry")
	}
	if ctx.Value(scopeKey{}) == 5 {
		defer func() {
			if got, ok := a.Result[int](p); !ok || got != 50 {
				panic("inner defer missed target defer result")
			}
			panic("retry")
		}()
	}
	return p.Proceed()
}

var _ = a.Weave(Read, a.WithAspect(a.Func(Retry), a.Func(BeforePanic)))

// Regression for SetResult(p, value, index...) order on two integer results.
func PairInts(writeSecond bool) (int, int, error) { return 40, 50, nil }

func editPair(_ context.Context, p a.Point) error {
	if err := p.Proceed(); err != nil {
		return err
	}
	if a.Arg[bool](p, "writeSecond") {
		a.SetResult(p, 0, 1) // writes 0 into index 1 -> (40, 0)
	} else {
		a.SetResult(p, 1) // writes 1 into default index 0 -> (1, 50)
	}
	return nil
}

var _ = a.Require(a.Weave(PairInts, a.WithAspect(a.Func(editPair))))

var loadContext = scope(10)

func Load(ctx context.Context, vals ...int) int {
	return ctx.Value(scopeKey{}).(int) + vals[0]
}

func reuse(_ context.Context, p a.Point) error {
	a.SetArg(p, "vals", a.Arg[[]int](p, "vals")[1:])
	return p.ProceedContext(loadContext)
}

var _ = a.Require(a.Weave(Load, a.WithAspect(a.Func(reuse))))

type offset struct{ Config }

func offsetFirst(_ context.Context, p a.Point) error {
	_ = a.Receiver[Box[int]](p)
	cfg, ok := a.Annotation[offset](p)
	if !ok || p.Meta().Receiver != "Box[int]" {
		panic("wrong receiver or annotation")
	}
	if err := p.Proceed(); err != nil {
		return err
	}
	n, _ := a.Result[int](p)
	a.SetResult(p, n+cfg.ID)
	return nil
}
