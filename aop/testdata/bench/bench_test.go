// Package aopbench benchmarks the generated wrappers against a direct call.
// bench-aop.py copies this fixture into a standalone consumer module.
// Run with hf go test -run '^$' -bench . -benchmem -count=7 ./aop/testdata/bench
package aopbench

import (
	"context"
	"testing"

	"github.com/hyperf/hf/aop"
)

type service struct{ pad [128]byte }

var sink int

// Only the untimed probe writes this flag. A correct business result alone
// cannot distinguish a pass-through aspect from a missing wrapper.
var observed bool

func observe() {
	if !observed {
		observed = true
	}
}

func direct(n int) int          { return n + 1 }
func increment(n int) int       { return n }
func method(n int) int          { return n + 1 }
func point(n int) int           { return n + 1 }
func (service) Read(n int) int  { return n + 1 }
func (service) Param(n int) int { return n + 1 }

type passthrough struct{}

func (passthrough) Process(_ context.Context, p aop.Point) error {
	observe()
	return p.Proceed()
}

func proceed(_ context.Context, p aop.Point) error {
	observe()
	return p.Proceed()
}

func inc(_ context.Context, p aop.Point) error {
	observe()
	aop.SetArg(p, "n", aop.Arg[int](p, "n")+1)
	return p.Proceed()
}

type label struct{ Name string }

func inspect(_ context.Context, p aop.Point) error {
	observe()
	cfg, ok := aop.Annotation[label](p)
	if !ok || cfg.Name != "bench" {
		panic("missing benchmark annotation")
	}
	n := aop.Arg[int](p, "n")
	if err := p.Proceed(); err != nil {
		return err
	}
	if got, ok := aop.Result[int](p); !ok || got != n+1 {
		panic("invalid benchmark result")
	}
	return nil
}

var _ = aop.Weave(increment, aop.WithAspect(aop.Func(inc)))
var _ = aop.Weave(method, aop.WithAspect(passthrough{}))
var _ = aop.Weave(point, aop.WithAspect(aop.Func(proceed)))
var _ = aop.Weave(aop.Match("service.Read"), aop.WithAspect(aop.Func(proceed)))
var _ = aop.Weave(service.Param, aop.WithAspect(aop.Func(inspect)), aop.WithAnnotation(label{Name: "bench"}))

type scenario struct {
	name  string
	fn    func(int) int
	want  int
	woven bool
}

func BenchmarkAOP(b *testing.B) {
	c := &counter{step: 1}
	values := []int{1, 2}
	run(b, []scenario{
		{"Direct", direct, 2, false},
		{"SetArg", increment, 2, true},
		{"Aspect", method, 2, true},
		{"Func", point, 2, true},
		{"Match", service{}.Read, 2, true},
		{"Annotation", service{}.Param, 2, true},
		{"MultiLayer", layered, 3, true},
		{"Arg", read, 2, true},
		{"ResultDefault", func(n int) int { return pair(pairDefault(n)) }, 23, true},
		{"Result0", func(n int) int { return pair(pairFirst(n)) }, 23, true},
		{"Result1", func(n int) int { return pair(pairSecond(n)) }, 14, true},
		{"Context", func(int) int { return current(parent) }, 1, true},
		{"ProceedContext", func(int) int { return override(parent) }, 2, true},
		{"ReceiverInterface", c.Count, 2, true},
		{"DynamicAnnotation", dynamic, 2, true},
		{"Variadic", func(int) int { return variadic(values...) }, 2, true},
		{"Generic", generic[int], 2, true},
		{"GenericHit", exact[int], 2, true},
		{"GenericMiss", func(n int) int { return int(exact(number(n))) }, 1, false},
		{"Retry", func(n int) int {
			v, err := attempt(n)
			if err != nil {
				panic(err)
			}
			return v
		}, 2, true},
		{"GenericAspectFunc", viaGenericFunc, 2, true},
		{"GenericAspectStruct", viaGenericStruct, 2, true},
		{"SamePackageHelper", viaSamePkgHelper, 2, true},
	})
}

func run(b *testing.B, cases []scenario) {
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			observed = false
			if got := tc.fn(1); got != tc.want || observed != tc.woven {
				b.Fatalf("got %d, woven=%t; want %d, woven=%t (run with hf go test)", got, observed, tc.want, tc.woven)
			}
			b.ReportAllocs()
			for b.Loop() {
				sink = tc.fn(1)
			}
		})
	}
}
