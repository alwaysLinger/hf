//go:build go1.27

package sample

import (
	"context"

	"github.com/hyperf/hf/aop"
)

type picker struct{}

// The method parameter can shadow the receiver type after extraction.
func (picker) At[picker any, S ~[]picker](values S, index int) picker { return values[index] }

// The receiver type argument does not occur in the method's parameters or results.
func (*Store[T]) At[V any](values []V, index int) V { return values[index] }

func (*Store[T]) AtSlice[S ~[]T](values S, index int) T { return values[index] }

func nextIndex(_ context.Context, p aop.Point) error {
	aop.SetArg(p, "index", aop.Arg[int](p, "index")+1)
	return p.Proceed()
}

func skipFirst[V any](_ context.Context, p aop.Point) error {
	aop.SetArg(p, "values", aop.Arg[[]V](p, "values")[1:])
	return p.Proceed()
}

var _ = aop.Weave(aop.Match("picker.At*", "Store.At*"), aop.WithAspect(aop.Func(nextIndex)))
var _ = aop.Weave(picker.At[int, []int], aop.WithAspect(aop.Func(skipFirst[int])))
var _ = aop.Weave((*Store[int]).At[string], aop.WithAspect(aop.Func(skipFirst[string])))
var _ = aop.Weave((*Store[int]).AtSlice[[]int], aop.WithAspect(aop.Func(skipFirst[int])))

// Both lists start at index zero and shadow predeclared names. Selecting
// the method through *Box must still expose its declared value receiver.
func (Box[int]) First[string ~[]int](values string) int { return values[0] }

var _ = aop.Weave((*Box[int]).First[[]int], aop.WithAspect(aop.Func(offsetFirst)),
	aop.WithAnnotation(offset{ID: 2}))

// A generic Process cannot implement aop.Aspect, even with this signature.
func (picker) Process[_ any](context.Context, aop.Point) error { return nil }

var _ = aop.Weave(aop.Match("picker.Process"), aop.WithAspect(aop.Func(Visit)))
