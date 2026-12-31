// Package policy exercises receiver access across an actual package boundary.
package policy

import (
	"context"

	"github.com/hyperf/hf/aop"
)

type source interface{ Step() int }

func Increment(_ context.Context, p aop.Point) error {
	step := aop.Receiver[source](p).Step()
	aop.SetArg(p, "n", aop.Arg[int](p, "n")+step)
	return p.Proceed()
}
