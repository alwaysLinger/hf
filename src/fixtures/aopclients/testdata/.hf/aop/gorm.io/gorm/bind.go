//go:build go1.26

package gorm

import (
	"example.org/aopclients/probe"
	"github.com/hyperf/hf/src/aop"
)

var _ = aop.Require(aop.Bind(
	aop.Match("DB.Where", "DB.Find", "DB.Exec", "DB.Transaction"),
	aop.Around(probe.Trace),
))
