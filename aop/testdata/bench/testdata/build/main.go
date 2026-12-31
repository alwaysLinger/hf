// The native build must run too, so this fixture deliberately omits Require.
package main

import (
	"context"
	"fmt"

	"github.com/hyperf/hf/aop"
)

func add(n int) int { return n + 1 }

func double(_ context.Context, p aop.Point) error {
	aop.SetArg(p, "n", 2*aop.Arg[int](p, "n"))
	return p.Proceed()
}

var _ = aop.Weave(add, aop.WithAspect(aop.Func(double)))

func main() { fmt.Print(add(20)) }
