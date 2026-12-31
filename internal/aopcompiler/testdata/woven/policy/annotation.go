package policy

import (
	"context"

	"github.com/hyperf/hf/aop"
)

type Increment struct{ By int }

func increment(_ context.Context, p aop.Point) error {
	step, ok := aop.Annotation[Increment](p)
	if !ok {
		panic("missing Increment")
	}
	aop.SetArg(p, "n", aop.Arg[int](p, "n")+step.By)
	return p.Proceed()
}

var _ = aop.OnAnnotation[Increment](aop.Func(increment))
