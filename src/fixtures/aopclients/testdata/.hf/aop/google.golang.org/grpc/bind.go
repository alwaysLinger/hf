//go:build go1.26

package grpc

import (
	"example.org/aopclients/probe"
	"github.com/hyperf/hf/src/aop"
)

var _ = aop.Require(aop.Bind(
	aop.Match("ClientConn.Invoke", "ClientConn.NewStream"),
	aop.Around(probe.Trace),
))
