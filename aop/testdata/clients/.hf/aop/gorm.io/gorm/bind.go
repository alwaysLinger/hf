//go:build go1.26

package gorm

import (
	"example.org/aopclients/probe"
	"github.com/hyperf/hf/aop"
)

var _ = aop.Require(aop.Weave(
	aop.Match("DB.Where", "DB.Find", "DB.Exec", "DB.Transaction"),
	aop.WithAspect(aop.Func(probe.Trace)),
))
