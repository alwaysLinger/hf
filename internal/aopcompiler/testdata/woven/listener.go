package sample

import (
	"github.com/hyperf/hf/aop"
	"sample/policy"
)

//hyperf:annotation policy.Increment By=2
func increased[T any](n int) int { return n }

var _ = aop.Require(aop.Weave(increased[int], aop.WithAnnotation(policy.Increment{By: 5})))
