// Copied into the standalone Reader application by scripts/bench-aop.py.
package catalog

import (
	"context"
	"testing"

	"example.org/reader/modules/catalog/policy"
	"github.com/hyperf/hf/src/aop"
)

func double(n int) (int, error) { return n * 2, nil }

func adjust(p aop.Point) error {
	v, ok := aop.Arg[int](p, "n")
	if !ok {
		return aop.ErrBinding
	}
	if err := aop.SetArg(p, "n", v+1); err != nil {
		return err
	}
	if err := p.Proceed(); err != nil {
		return err
	}
	r, ok := aop.Value[int](p)
	if !ok {
		return aop.ErrBinding
	}
	return aop.SetValue(p, r+1)
}

var _ = aop.Require(aop.Bind(double, aop.Around(adjust)))

func BenchmarkSlots(b *testing.B) {
	for b.Loop() {
		if v, err := double(1); v != 5 || err != nil {
			b.Fatal(v, err)
		}
	}
}

// The business result is allocation-free. All cases use the same signature,
// including the context argument used by the Reader example.
func direct(_ context.Context, n int) (int, error)       { return n * 2, nil }
func before(_ context.Context, n int) (int, error)       { return n * 2, nil }
func after(_ context.Context, n int) (int, error)        { return n * 2, nil }
func passContext(_ context.Context, n int) (int, error)  { return n * 2, nil }
func aroundResult(_ context.Context, n int) (int, error) { return n * 2, nil }
func point(_ context.Context, n int) (int, error)        { return n * 2, nil }
func meta(_ context.Context, n int) (int, error)         { return n * 2, nil }
func tagged(_ context.Context, n int) (int, error)       { return n * 2, nil }

func pointBefore(_ context.Context, n int) (int, error)  { return n * 2, nil }
func pointAfter(_ context.Context, n int) (int, error)   { return n * 2, nil }
func aroundBefore(_ context.Context, n int) (int, error) { return n * 2, nil }
func allPoints(_ context.Context, n int) (int, error)    { return n * 2, nil }
func methodBefore(_ context.Context, n int) (int, error) { return n * 2, nil }
func methodGroup(ctx context.Context, n int) (int, error) {
	if ctx != child {
		return 0, aop.ErrBinding
	}
	return n * 2, nil
}

type offset struct{ amount int }

// Construct the child once, so the benchmark measures only context propagation.
var child = context.WithValue(context.Background(), struct{}{}, 1)
var steps = &offset{amount: 2}

func (s *offset) Before(_ context.Context, p aop.BeforePoint) {
	n, ok := aop.Arg[int](p, "n")
	if !ok {
		panic(aop.ErrBinding)
	}
	aop.SetArg(p, "n", n+s.amount)
}

func (*offset) Around(ctx context.Context, p aop.Point) {
	if ctx == nil {
		panic(aop.ErrBinding)
	}
	if err := p.ProceedContext(child); err != nil {
		panic(err)
	}
}

func (s *offset) After(_ context.Context, p aop.AfterPoint) {
	v, ok := aop.Value[int](p)
	if !ok {
		panic(aop.ErrBinding)
	}
	aop.SetValue(p, v+s.amount)
}

var _ = aop.Require(aop.Bind(methodBefore, aop.Before(steps.Before)))
var _ = aop.Require(aop.Bind(methodGroup, aop.Use(steps)))

var observedArgument int
var observedMethod string

func observe(n int)                                  { observedArgument = n }
func increment(n *int)                               { *n += 1 }
func forward(ctx context.Context, p aop.Point) error { return p.ProceedContext(ctx) }
func proceed(_ context.Context, p aop.Point) error   { return p.Proceed() }

func incrementInput(p aop.BeforePoint) {
	n, ok := aop.Arg[int](p, "n")
	if !ok {
		panic(aop.ErrBinding)
	}
	aop.SetArg(p, "n", n+1)
}

func incrementOutput(p aop.AfterPoint) {
	v, ok := aop.Value[int](p)
	if !ok {
		panic(aop.ErrBinding)
	}
	aop.SetValue(p, v+1)
}

func addResult(_ context.Context, p aop.Point) error {
	if err := p.Proceed(); err != nil {
		return err
	}
	v, ok := aop.Value[int](p)
	if !ok {
		return aop.ErrBinding
	}
	return aop.SetValue(p, v+1)
}

func inspect(_ context.Context, p aop.Point) error {
	name := p.Meta().Method
	defer func() { observedMethod = name }()
	return p.Proceed()
}

type rule struct{ Name string }

func readTag(_ context.Context, p aop.Point) error {
	cfg, ok := aop.Annotation[rule](p)
	if !ok || cfg.Name != "read" {
		return aop.ErrBinding
	}
	return p.Proceed()
}

func (r *Reader) full(ctx context.Context, n int) (int, error) {
	if ctx == nil || r == nil {
		return 0, aop.ErrBinding
	}
	return n * 2, nil
}

func fullAdvice(ctx context.Context, p aop.Point) error {
	r, ok := aop.Receiver[*Reader](p)
	if !ok || r == nil {
		return aop.ErrBinding
	}
	n, ok := aop.Arg[int](p, "n")
	if !ok {
		return aop.ErrBinding
	}
	if err := aop.SetArg(p, "n", n+1); err != nil {
		return err
	}
	if err := p.ProceedContext(ctx); err != nil {
		return err
	}
	if err := aop.Error(p); err != nil {
		return err
	}
	v, ok := aop.Value[int](p)
	if !ok {
		return aop.ErrBinding
	}
	return aop.SetValue(p, v+1)
}

func nested(_ context.Context, n int) (int, error) { return n * 2, nil }

func imported(_ context.Context, n int) (int, error) { return n * 2, nil }

var _ = aop.Require(aop.Bind(imported, policy.Check.With("read")))
var auditPolicy = aop.Annotate[rule](aop.Around(readTag))
var _ = aop.Require(aop.Bind(nested, aop.Around(inspect, 10), auditPolicy.With(rule{Name: "read"})))
var _ = aop.Require(aop.Bind((*Reader).full, aop.Around(fullAdvice)))
var _ = aop.Require(aop.Bind(before, aop.Before(increment)))
var _ = aop.Require(aop.Bind(after, aop.After(observe)))
var _ = aop.Require(aop.Bind(passContext, aop.Around(forward)))
var _ = aop.Require(aop.Bind(aroundResult, aop.Around(addResult)))
var _ = aop.Require(aop.Bind(point, aop.Around(proceed)))
var _ = aop.Require(aop.Bind(pointBefore, aop.Before(incrementInput)))
var _ = aop.Require(aop.Bind(pointAfter, aop.After(incrementOutput)))

// This combination has no deferred After to inhibit closure inlining.
var _ = aop.Require(aop.Bind(aroundBefore, aop.Around(adjust, 10), aop.Before(incrementInput)))
var _ = aop.Require(aop.Bind(allPoints,
	aop.Around(adjust, 10),
	aop.Before(incrementInput),
	aop.After(incrementOutput),
))
var _ = aop.Require(aop.Bind(meta, aop.Around(inspect)))
var _ = aop.Bind(tagged, aop.Tag(rule{Name: "read"}))
var _ = aop.Require(aop.Bind(tagged, aop.Around(readTag)))

func BenchmarkCost(b *testing.B) {
	for _, tc := range []struct {
		name string
		fn   func(context.Context, int) (int, error)
		want int
	}{
		{"Direct", direct, 2},
		{"Before", before, 4},
		{"After", after, 2},
		{"PassContext", passContext, 2},
		{"AroundResult", aroundResult, 3},
		{"Point", point, 2},
		{"BeforePoint", pointBefore, 4},
		{"AfterPoint", pointAfter, 3},
		{"AroundBefore", aroundBefore, 7},
		{"AllPoints", allPoints, 8},
		{"MethodBefore", methodBefore, 6},
		{"MethodGroup", methodGroup, 8},
		{"Meta", meta, 2},
		{"Tag", tagged, 2},
		{"Nested", nested, 2},
		{"Imported", imported, 2},
		{"Full", NewReader().full, 5},
	} {
		b.Run(tc.name, func(b *testing.B) {
			ctx := b.Context()
			observedArgument, observedMethod, policy.Observed = 0, "", ""
			for b.Loop() {
				if v, err := tc.fn(ctx, 1); v != tc.want || err != nil {
					b.Fatal(v, err)
				}
			}
			if tc.name == "After" && observedArgument != 1 {
				b.Fatalf("after observed %d", observedArgument)
			}
			if tc.name == "Imported" && policy.Observed != "read" {
				b.Fatal("private advice did not run")
			}
			if tc.name == "Nested" && observedMethod != "nested" {
				b.Fatal("outer advice did not run")
			}
			if tc.name == "Meta" && observedMethod != "meta" {
				b.Fatalf("defer observed %q", observedMethod)
			}
		})
	}
}
