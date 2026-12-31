package policy

import (
	"context"

	"github.com/hyperf/hf/aop"
)

type Named interface{ Name() string }
type Limit struct {
	aop.RequireError
	Count int
}

func (l *Limit) Process(_ context.Context, p aop.Point) error {
	l.Count++
	if aop.Receiver[Named](p).Name() != "user" {
		panic("receiver")
	}
	aop.SetArg(p, "n", l.Count)
	return p.Proceed()
}

func Double[T ~int](_ context.Context, p aop.Point) error {
	err := p.Proceed()
	n, ok := aop.Result[T](p)
	if !ok || err == nil {
		panic("partial result")
	}
	aop.SetResult(p, 2*n)
	return nil
}
