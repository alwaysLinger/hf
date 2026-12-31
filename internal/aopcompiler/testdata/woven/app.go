package sample

import (
	"context"
	"errors"

	"github.com/hyperf/hf/aop"
	"sample/policy"
)

var failure = errors.New("failure")

type user struct{}

func (*user) Name() string { return "user" }

func (*user) ReadA(n int) (int, error) { return n, failure }

func (*user) ReadB(n int) (int, error) { return n, failure }

func (*user) ReadSkip(n int) (int, error) { return n, failure }

type Tag struct{ Name string }

var order string

func mark(s string) Tag { order += s; return Tag{s} }

var limiter *policy.Limit

func limit() *policy.Limit {
	order += "A"
	limiter = new(policy.Limit)
	return limiter
}

var (
	_ = aop.Require(aop.Weave(aop.Match("user.Read*", "user.ReadA").Exclude("user.ReadSkip"),
		aop.WithAspect(limit(), aop.Func(policy.Double[int])), aop.WithAnnotation(mark("B"))))
	_ = mark("C")
)

func fail(_ context.Context, p aop.Point) error { aop.SetResult(p, 0); return failure }

func catch(_ context.Context, p aop.Point) error {
	if p.Proceed() != failure {
		panic("lost error")
	}
	if n, ok := aop.Result[int](p); n != 0 || !ok {
		panic("lost zero")
	}
	aop.SetResult(p, 7)
	return nil
}

func Caught() int { panic("short circuit") }

func Escaped() int { panic("short circuit") }

var _ = aop.Weave(aop.Match("Caught", "Escaped"), aop.WithAspect(aop.Func(fail)))
var _ = aop.Weave(Caught, aop.WithAspect(aop.Func(catch)), aop.WithPriority(5))

type key struct{}

func child() context.Context { return context.WithValue(context.Background(), key{}, 9) }

func Forward(ctx context.Context) int { return ctx.Value(key{}).(int) }

func swap(ctx context.Context, p aop.Point) error {
	aop.SetArg(p, "ctx", child())
	return p.Proceed()
}

var _ = aop.Weave(Forward, aop.WithAspect(aop.Func(swap)), aop.WithRequireContext())

func NoContext(n int, other context.Context) int { return n }

func pass(ctx context.Context, p aop.Point) error {
	if ctx == nil || ctx.Value(key{}) != nil || p.Meta().HasContext {
		panic("wrong default")
	}
	return p.ProceedContext(child())
}

func inner(ctx context.Context, p aop.Point) error {
	if aop.Arg[context.Context](p, "other").Value(key{}) != nil {
		panic("argument was overwritten")
	}
	aop.SetArg(p, "n", ctx.Value(key{}).(int))
	return p.Proceed()
}

var _ = aop.Weave(NoContext, aop.WithAspect(aop.Func(pass), aop.Func(inner)))

var reads int

type Config struct{ ID int }

func read(m aop.Meta) Config {
	if m.Method != "Tagged" {
		panic(m.Method)
	}
	reads++
	return Config{reads}
}

func watch(_ context.Context, p aop.Point) error {
	x, ok := aop.Annotation[Config](p)
	y, _ := aop.Annotation[Config](p)
	if !ok || x != y || x.ID != reads {
		panic("provider evaluated twice")
	}
	return p.Proceed()
}

func twice(_ context.Context, p aop.Point) error {
	if aop.Arg[bool](p, "stop") {
		return nil
	}
	if cfg, ok := aop.Annotation[Config](p); !ok || cfg.ID != reads {
		panic("missing outer annotation")
	}
	_ = p.Proceed()
	return p.Proceed()
}

func Tagged(stop bool) {}

var _ = aop.OnAnnotation[Config](aop.Func(watch))
var _ = aop.Require(aop.Weave(Tagged, aop.WithAnnotation(read)))
var _ = aop.Weave(Tagged, aop.WithAspect(aop.Func(twice)), aop.WithPriority(10))
