// Package aopbench benchmarks the generated wrappers, not hand-written substitutes.
// Run with hf go test -run '^$' -bench . -benchmem -count=7 ./src/fixtures/aopbench
package aopbench

import (
	"github.com/hyperf/hf/src/aop"
	"testing"
)

type service struct{ pad [128]byte }

var sink int

func direct(n int) int          { return n + 1 }
func before(n int) int          { return n }
func typed(n int) int           { return n + 1 }
func point(n int) int           { return n + 1 }
func (service) Read(n int) int  { return n + 1 }
func (service) Param(n int) int { return n + 1 }

func inc(n *int)               { *n++ }
func wrap(next func() int) int { return next() }
func proceed(p aop.Point)      { _ = p.Proceed() }
func inspect(p aop.Point, label string) {
	if label != "" {
		_, _ = aop.Arg[int](p, "n")
	}
	_ = p.Proceed()
	_, _ = aop.Value[int](p)
}

var _ = aop.Bind(before, aop.Before(inc))
var _ = aop.Bind(typed, aop.Around(wrap))
var _ = aop.Bind(point, aop.Around(proceed))
var _ = aop.Bind(aop.Match("service.Read"), aop.Around(proceed))
var _ = aop.Bind(service.Param, aop.Around(inspect).With("label", "bench"))

func BenchmarkAOP(b *testing.B) {
	if before(0) != 1 {
		b.Fatal("run with hf go test")
	}
	for _, tc := range []struct {
		name string
		fn   func(int) int
	}{
		{"Direct", direct}, {"Before", before}, {"Typed", typed}, {"Point", point}, {"Match", service{}.Read}, {"Options", service{}.Param},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				sink = tc.fn(1)
			}
		})
	}
}
