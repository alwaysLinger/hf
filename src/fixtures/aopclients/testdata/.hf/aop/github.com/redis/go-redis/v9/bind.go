//go:build go1.26

package redis

import (
	"example.org/aopclients/probe"
	"github.com/hyperf/hf/src/aop"
)

var _ = aop.Require(aop.Bind(
	aop.Match("cmdable.MGet", "cmdable.Get", "Client.Pipelined"),
	aop.Around(probe.Trace),
))
