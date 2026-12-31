//go:build !go1.27

package sample

import "github.com/hyperf/hf/aop"

func (Box[T]) First(values []T) T { return values[0] }

var _ = aop.Weave(Box[int].First, aop.WithAspect(aop.Func(offsetFirst)),
	aop.WithAnnotation(offset{Config: Config{ID: 2}}))
