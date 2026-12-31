package aoptest_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hyperf/hf/aop"
	"github.com/hyperf/hf/aop/aoptest"
)

func TestRunDefaults(t *testing.T) {
	want := aop.Meta{Method: "TestTarget", HasContext: true, HasError: true}
	out := 42
	var saved aop.Point
	opts := []aoptest.Option{aoptest.WithResult(0, &out)}
	aspect := aop.Func(func(ctx context.Context, p aop.Point) error {
		saved = p
		if ctx != context.Background() || p.Meta() != want {
			t.Fatalf("defaults = %v, %+v", ctx, p.Meta())
		}
		if v, ok := aop.Result[int](p); ok || v != 0 || out != 0 {
			t.Fatalf("initial result = %d, %t, out = %d", v, ok, out)
		}
		aop.SetResult(p, 7)
		if err := p.Proceed(); err != nil {
			return err
		}
		if v, ok := aop.Result[int](p); !ok || v != 0 {
			t.Fatalf("default callback result = %d, %t", v, ok)
		}
		aop.SetResult(p, 9)
		return nil
	})
	for range 2 {
		if err := aoptest.Run(nil, aspect, opts...); err != nil || out != 9 {
			t.Fatalf("Run = %v, out = %d", err, out)
		}
		if catchPanic(func() { saved.Meta() }) == nil {
			t.Fatal("point still usable after Run")
		}
	}
}

func TestLastOptionWins(t *testing.T) {
	meta := aop.Meta{Method: "Final"}
	recv := new(int)
	err := aoptest.Run(t.Context(), aop.Func(func(ctx context.Context, p aop.Point) error {
		if p.Meta() != meta || aop.Receiver[*int](p) != recv {
			t.Fatal("target options not replaced")
		}
		return p.Proceed()
	}), aoptest.WithMeta(aop.Meta{}), aoptest.WithMeta(meta),
		aoptest.WithReceiver(new(int)), aoptest.WithReceiver(recv),
		aoptest.WithProceed(func(context.Context) error { return errors.New("old callback") }),
		aoptest.WithProceed(nil))
	if err != nil {
		t.Fatal(err)
	}
}

func TestShortCircuit(t *testing.T) {
	type service struct{}
	type policy struct{ Blocked string }
	meta := aop.Meta{Receiver: "service", Method: "Read"}
	recv := &service{}
	key := "private"
	first, second := 1, 2
	denied := errors.New("denied")
	err := aoptest.Run(t.Context(), aop.Func(func(ctx context.Context, p aop.Point) error {
		if p.Meta() != meta || aop.Receiver[*service](p) != recv {
			t.Fatal("missing target information")
		}
		if rule, ok := aop.Annotation[policy](p); !ok || rule.Blocked != aop.Arg[string](p, "key") {
			t.Fatal("missing policy or key")
		}
		aop.SetResult(p, 3, 1)
		return denied
	}), aoptest.WithMeta(meta), aoptest.WithReceiver(recv),
		aoptest.WithArg("key", &key), aoptest.WithAnnotation(policy{Blocked: key}),
		aoptest.WithResult(0, &first), aoptest.WithResult(1, &second),
		aoptest.WithProceed(func(context.Context) error {
			t.Fatal("short circuit reached downstream")
			return nil
		}))
	if err != denied || first != 0 || second != 3 {
		t.Fatalf("Run = %v, results = %d, %d", err, first, second)
	}
}

func TestRetry(t *testing.T) {
	parent := t.Context()
	child, cancel := context.WithCancel(parent)
	defer cancel()
	request := context.Background()
	key := "one"
	var out string
	var ptr *int
	calls := 0
	fail := errors.New("failed")
	next := func(ctx context.Context) error {
		calls++
		if out != "" || ptr != nil {
			t.Fatalf("stale outputs on attempt %d", calls)
		}
		switch calls {
		case 1:
			if ctx != child || key != "one" {
				t.Fatal("lost context override or initial argument")
			}
			defer func() { out = "partial" }()
			return fail
		case 2:
			out, ptr = "discard", new(int)
			panic(fail)
		default:
			if ctx != parent || key != "three" {
				t.Fatal("named context changed the default or argument was not updated")
			}
			out = key
			return nil
		}
	}
	err := aoptest.Run(parent, aop.Func(func(ctx context.Context, p aop.Point) error {
		aop.SetArg[context.Context](p, "ctx", child)
		if ctx != parent || aop.Arg[context.Context](p, "ctx") != child {
			t.Fatal("named context and Run context must be independent")
		}
		if err := p.ProceedContext(child); err != fail {
			t.Fatalf("first attempt = %v", err)
		}
		if v, ok := aop.Result[string](p); !ok || v != "partial" {
			t.Fatalf("partial result = %q, %t", v, ok)
		}
		if v, ok := aop.Result[*int](p, 1); !ok || v != nil {
			t.Fatalf("nil result = %v, %t", v, ok)
		}
		if got := catchPanic(func() { p.ProceedContext(child) }); got != fail {
			t.Fatalf("panic = %v", got)
		}
		if v, ok := aop.Result[string](p); ok || v != "" || out != "" {
			t.Fatalf("result after panic = %q, %t, out = %q", v, ok, out)
		}
		if v, ok := aop.Result[*int](p, 1); ok || v != nil || ptr != nil {
			t.Fatalf("result after panic = %v, %t, ptr = %v", v, ok, ptr)
		}
		aop.SetArg(p, "key", "three")
		return p.Proceed()
	}), aoptest.WithArg("ctx", &request), aoptest.WithArg("key", &key),
		aoptest.WithResult(0, &out), aoptest.WithResult(1, &ptr), aoptest.WithProceed(next))
	if err != nil || calls != 3 || out != "three" || request != child {
		t.Fatalf("Run = %v, calls = %d, out = %q, request = %v", err, calls, out, request)
	}
}

func TestRunClosesFrameOnPanic(t *testing.T) {
	var saved aop.Point
	fail := errors.New("panic")
	got := catchPanic(func() {
		aoptest.Run(t.Context(), aop.Func(func(ctx context.Context, p aop.Point) error {
			saved = p
			return p.Proceed()
		}), aoptest.WithProceed(func(context.Context) error { panic(fail) }))
	})
	if got != fail || catchPanic(func() { saved.Meta() }) == nil {
		t.Fatalf("panic = %v or point still usable", got)
	}
}

func TestInvalidBindings(t *testing.T) {
	type policy struct{ Blocked []string }
	for name, opts := range map[string][]aoptest.Option{
		"empty name":           {aoptest.WithArg("", new(int))},
		"blank name":           {aoptest.WithArg("_", new(int))},
		"duplicate input":      {aoptest.WithArg("key", new(int)), aoptest.WithArg("key", new(string))},
		"duplicate annotation": {aoptest.WithAnnotation(policy{}), aoptest.WithAnnotation(policy{})},
		"nil input":            {aoptest.WithArg[int]("key", nil)},
		"nil output":           {aoptest.WithResult[int](0, nil)},
		"negative":             {aoptest.WithResult(-1, new(int))},
		"gap":                  {aoptest.WithResult(0, new(int)), aoptest.WithResult(2, new(int))},
		"duplicate output":     {aoptest.WithResult(0, new(int)), aoptest.WithResult(0, new(string))},
	} {
		t.Run(name, func(t *testing.T) {
			if catchPanic(func() {
				aoptest.Run(t.Context(), aop.Func(func(context.Context, aop.Point) error {
					t.Fatal("invalid fixture reached aspect")
					return nil
				}), opts...)
			}) == nil {
				t.Fatal("missing panic")
			}
		})
	}
}

func TestWrongResultType(t *testing.T) {
	if catchPanic(func() {
		aoptest.Run(t.Context(), aop.Func(func(ctx context.Context, p aop.Point) error {
			aop.SetResult(p, "wrong type")
			return nil
		}), aoptest.WithResult(0, new(int)))
	}) == nil {
		t.Fatal("type mismatch did not panic")
	}
}

func catchPanic(fn func()) (v any) {
	defer func() { v = recover() }()
	fn()
	return nil
}

func TestIndependentStorage(t *testing.T) {
	noop := aop.Func(func(context.Context, aop.Point) error { return nil })
	x := 9
	if catchPanic(func() {
		aoptest.Run(t.Context(), noop, aoptest.WithResult(0, &x), aoptest.WithResult(1, &x))
	}) == nil || x != 9 {
		t.Fatal("aliased outputs accepted or cleared")
	}
	if catchPanic(func() { aoptest.Run(t.Context(), noop, aoptest.WithArg("n", &x), aoptest.WithResult(0, &x)) }) == nil || x != 9 {
		t.Fatal("output overwrote argument")
	}
	if err := aoptest.Run(t.Context(), noop, aoptest.WithResult(0, new(struct{})), aoptest.WithResult(1, new(struct{}))); err != nil {
		t.Fatal(err)
	}
}

func TestOverlappingStorage(t *testing.T) {
	type ID int
	type pair struct{ a, b int }
	v := pair{1, 2}
	arg := aoptest.WithArg("v", &v)
	field := aoptest.WithResult(0, &v.b)
	noop := aop.Func(func(context.Context, aop.Point) error { return nil })
	for name, opts := range map[string][]aoptest.Option{
		"converted": {aoptest.WithArg("b", (*ID)(&v.b)), field},
		"field":     {arg, field},
		"parent":    {field, arg},
	} {
		t.Run(name, func(t *testing.T) {
			v.b = 2
			if catchPanic(func() { aoptest.Run(t.Context(), noop, opts...) }) == nil || v.b != 2 {
				t.Fatal("overlapping storage accepted or cleared")
			}
		})
	}
	if err := aoptest.Run(t.Context(), noop, aoptest.WithArg("a", &v.a), field); err != nil || v != (pair{1, 0}) {
		t.Fatalf("disjoint fields: %v, %v", v, err)
	}
}
