package sample

import (
	"context"

	a "github.com/hyperf/hf/aop"
	r "github.com/hyperf/hf/aop"
)

func guarded() {}

func guardedPair(n int) int { return n }

type addStep struct{ delta int }

func (s addStep) Process(_ context.Context, p a.Point) error {
	a.SetArg(p, "n", a.Arg[int](p, "n")+s.delta)
	return p.Proceed()
}

type mulStep struct{ factor int }

func (s mulStep) Process(_ context.Context, p a.Point) error {
	a.SetArg(p, "n", a.Arg[int](p, "n")*s.factor)
	return p.Proceed()
}

var _ = r.Require(
	a.Weave(guarded, a.WithAspect(a.Func(Visit))),
	a.Weave(guardedPair, a.WithAspect(addStep{delta: 3}), a.WithPriority(100)),
	a.Weave(guardedPair, a.WithAspect(mulStep{factor: 2}), a.WithPriority(50)),
)
