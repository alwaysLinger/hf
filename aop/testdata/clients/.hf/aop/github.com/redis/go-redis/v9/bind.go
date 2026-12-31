//go:build go1.26

package redis

import (
	"context"

	"example.org/aopclients/probe"
	"github.com/hyperf/hf/aop"
)

func rewriteGet(_ context.Context, p aop.Point) error {
	if aop.Arg[string](p, "key") == "alias" {
		aop.SetArg(p, "key", "key")
	}
	if err := p.Proceed(); err != nil {
		return err
	}
	if cmd, ok := aop.Result[*StringCmd](p); ok && cmd != nil {
		probe.LastGetValue = cmd.Val()
	}
	return nil
}

var _ = aop.Require(aop.Weave(
	aop.Match("cmdable.MGet", "cmdable.Get", "Client.Pipelined"),
	aop.WithAspect(aop.Func(probe.Trace)),
))

var _ = aop.Require(aop.Weave(
	cmdable.Get,
	aop.WithAspect(aop.Func(rewriteGet)),
))
