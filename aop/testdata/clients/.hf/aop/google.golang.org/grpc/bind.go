//go:build go1.26

package grpc

import (
	"example.org/aopclients/probe"
	"github.com/hyperf/hf/aop"
)

var _ = aop.Require(aop.Weave(
	aop.Match("ClientConn.Invoke", "ClientConn.NewStream"),
	aop.WithAspect(aop.Func(probe.Trace)),
))
