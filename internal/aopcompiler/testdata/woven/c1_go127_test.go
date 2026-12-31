//go:build go1.27

package sample

import (
	"context"
	"testing"

	a "github.com/hyperf/hf/aop"
	"sample/exthelper"
)

type DynGenStore[K comparable] struct{ mult int }

func (s *DynGenStore[K]) Scale() int { return s.mult }

func (s *DynGenStore[K]) Transform[V ~int](n V) V { return n }

func dynGenMethodHelper(_ context.Context, p a.Point) error {
	return exthelper.InspectAndScale(p, "n", 0)
}

var _ = a.Require(a.Weave(
	(*DynGenStore[string]).Transform[int],
	a.WithAspect(a.Func(dynGenMethodHelper)),
	a.WithAnnotation(makeUsedAnn, makeUnusedAnn),
))

func TestC1DynamicGo127GenericMethod(t *testing.T) {
	usedAnnCalls.Store(0)
	unusedAnnCalls.Store(0)
	s := &DynGenStore[string]{mult: 4}
	// n=3 + 5 (UsedAnn.Factor) = 8 -> *4 (Scale) = 32.
	if got := s.Transform(3); got != 32 {
		t.Fatalf("DynGenStore.Transform(3) = %d, want 32", got)
	}
	if usedAnnCalls.Load() != 1 || unusedAnnCalls.Load() != 0 {
		t.Fatalf("go1.27 generic method lazy annotations: used=%d unused=%d", usedAnnCalls.Load(), unusedAnnCalls.Load())
	}
	// Unmatched type arg passes through untouched.
	type alt int
	if got := s.Transform(alt(3)); got != 3 {
		t.Fatalf("DynGenStore.Transform(alt(3)) = %d, want 3", got)
	}
}
