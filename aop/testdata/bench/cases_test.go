package aopbench

import (
	"context"
	"errors"

	"github.com/hyperf/hf/aop"
	"github.com/hyperf/hf/aop/testdata/bench/policy"
)

func readArg(_ context.Context, p aop.Point) error {
	observe()
	if aop.Arg[int](p, "n") != 1 {
		panic("wrong argument")
	}
	return p.Proceed()
}

func read(n int) int    { return n + 1 }
func layered(n int) int { return n }

var _ = aop.Weave(read, aop.WithAspect(aop.Func(readArg)))
var _ = aop.Weave(layered, aop.WithAspect(aop.Func(inc), aop.Func(bumpDefault)))

// Keep the two slot-zero paths identical except for the optional index.
func bumpDefault(_ context.Context, p aop.Point) error {
	observe()
	if err := p.Proceed(); err != nil {
		return err
	}
	v, ok := aop.Result[int](p)
	if !ok {
		panic("missing first result")
	}
	aop.SetResult(p, v+1)
	return nil
}

func bumpFirst(_ context.Context, p aop.Point) error {
	observe()
	if err := p.Proceed(); err != nil {
		return err
	}
	v, ok := aop.Result[int](p, 0)
	if !ok {
		panic("missing first result")
	}
	aop.SetResult(p, v+1, 0)
	return nil
}

func bumpSecond(_ context.Context, p aop.Point) error {
	observe()
	if err := p.Proceed(); err != nil {
		return err
	}
	v, ok := aop.Result[int](p, 1)
	if !ok {
		panic("missing second result")
	}
	aop.SetResult(p, v+1, 1)
	return nil
}

func pairDefault(n int) (int, int) { return n, n + 2 }
func pairFirst(n int) (int, int)   { return n, n + 2 }
func pairSecond(n int) (int, int)  { return n, n + 2 }
func pair(a, b int) int            { return 10*a + b }

var _ = aop.Weave(pairDefault, aop.WithAspect(aop.Func(bumpDefault)))
var _ = aop.Weave(pairFirst, aop.WithAspect(aop.Func(bumpFirst)))
var _ = aop.Weave(pairSecond, aop.WithAspect(aop.Func(bumpSecond)))

type scopeKey struct{}

// Create the contexts outside the loop. Only the choice of context is timed.
var parent = context.WithValue(context.Background(), scopeKey{}, 1)
var child = context.WithValue(parent, scopeKey{}, 2)

func current(ctx context.Context) int  { return ctx.Value(scopeKey{}).(int) }
func override(ctx context.Context) int { return ctx.Value(scopeKey{}).(int) }

func forward(ctx context.Context, p aop.Point) error {
	observe()
	if ctx != parent || aop.Arg[context.Context](p, "ctx") != parent {
		panic("wrong initial context")
	}
	return p.Proceed()
}

func replace(ctx context.Context, p aop.Point) error {
	observe()
	if err := p.ProceedContext(child); err != nil {
		return err
	}
	if ctx != parent || aop.Arg[context.Context](p, "ctx") != parent {
		panic("override leaked")
	}
	return nil
}

var _ = aop.Weave(current, aop.WithAspect(aop.Func(forward)))
var _ = aop.Weave(override, aop.WithAspect(aop.Func(replace)))

type counter struct{ step int }

func (c *counter) Step() int {
	observe()
	return c.step
}

func (*counter) Count(n int) int { return n }

var _ = aop.Weave((*counter).Count, aop.WithAspect(aop.Func(policy.Increment)))

type config struct {
	Name string
	Step int
}

func provide(m aop.Meta) config {
	observe()
	return config{Name: m.Method, Step: 1}
}

func dynamic(n int) int { return n }

func configure(_ context.Context, p aop.Point) error {
	cfg, ok := aop.Annotation[config](p)
	if !ok || cfg.Name != "dynamic" || cfg.Step != 1 {
		panic("invalid dynamic annotation")
	}
	aop.SetArg(p, "n", aop.Arg[int](p, "n")+cfg.Step)
	return p.Proceed()
}

var _ = aop.Weave(dynamic, aop.WithAspect(aop.Func(configure)), aop.WithAnnotation(provide))

func variadic(values ...int) int { return values[0] }

func reslice(_ context.Context, p aop.Point) error {
	observe()
	aop.SetArg(p, "values", aop.Arg[[]int](p, "values")[1:])
	return p.Proceed()
}

var _ = aop.Weave(variadic, aop.WithAspect(aop.Func(reslice)))

type number int

func generic[T ~int](n T) T { return n + 1 }
func exact[T ~int](n T) T   { return n }

var _ = aop.Weave(aop.Match("generic"), aop.WithAspect(aop.Func(proceed)))
var _ = aop.Weave(exact[int], aop.WithAspect(aop.Func(inc)))

var retryable = errors.New("retry")

func attempt(n int) (int, error) {
	if n == 1 {
		return n, retryable
	}
	return n, nil
}

func retry(_ context.Context, p aop.Point) error {
	observe()
	if p.Proceed() != retryable {
		panic("expected retryable error")
	}
	aop.SetArg(p, "n", aop.Arg[int](p, "n")+1)
	return p.Proceed()
}

var _ = aop.Weave(attempt, aop.WithAspect(aop.Func(retry)))

// Generic aspects with an explicit aop.Point parameter remain zero-allocation
// (unlike abstracting Point behind a type parameter P).
func genericAspectFn[T ~int](_ context.Context, p aop.Point) error {
	observe()
	aop.SetArg(p, "n", aop.Arg[T](p, "n")+1)
	return p.Proceed()
}

type genericAspectType[T ~int] struct{}

func (genericAspectType[T]) Process(_ context.Context, p aop.Point) error {
	observe()
	aop.SetArg(p, "n", aop.Arg[T](p, "n")+1)
	return p.Proceed()
}

func viaGenericFunc(n int) int   { return n }
func viaGenericStruct(n int) int { return n }

var _ = aop.Weave(viaGenericFunc, aop.WithAspect(aop.Func(genericAspectFn[int])))
var _ = aop.Weave(viaGenericStruct, aop.WithAspect(genericAspectType[int]{}))

// Same-package helpers and aspect methods keep Point on the stack via escape
// analysis (even when a helper exceeds the inline budget) and stay zero-allocation.
type helperAspect struct{}

func (a helperAspect) Process(_ context.Context, p aop.Point) error {
	observe()
	a.bump(p)
	return proceedHelper(p)
}

func (helperAspect) bump(p aop.Point) {
	aop.SetArg(p, "n", aop.Arg[int](p, "n")+1)
}

func proceedHelper(p aop.Point) error {
	return p.Proceed()
}

func viaSamePkgHelper(n int) int { return n }

var _ = aop.Weave(viaSamePkgHelper, aop.WithAspect(helperAspect{}))
