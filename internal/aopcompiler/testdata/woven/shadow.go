package sample

import (
	"cmp"
	a "github.com/hyperf/hf/aop"
)

var _ = cmp.Compare[int]

func (Box[int]) Copy(v int) int { var x int = v; return x }

func (Named[any]) Echo(v any) any { return v }

func (Store[cmp]) Value(v cmp) cmp {
	var copy cmp = v
	{
		cmp := 1
		_ = cmp
	}
	return copy
}

var _ = a.Weave(Box[int].Copy, a.WithAspect(a.Func(Visit)))
var _ = a.Weave(Named[int].Echo, a.WithAspect(a.Func(Visit)))
var _ = a.Weave(Store[int].Value, a.WithAspect(a.Func(Visit)))
