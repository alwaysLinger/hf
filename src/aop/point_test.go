package aop_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/hyperf/hf/src/aop"
)

type ID int64
type marker struct{}

func TestPoint(t *testing.T) {
	id := ID(1)
	var out *int
	var written [1]bool
	var saved aop.Point
	calls := 0
	body := func(ctx context.Context) error {
		calls++
		written[0] = true
		if id != 7 || ctx.Value(marker{}) != "child" {
			t.Fatal("lost input or context")
		}
		return nil
	}
	advice := func(ctx context.Context, p aop.Point) error {
		saved = p
		if p.Meta().Method != "Read" {
			t.Fatal(p.Meta())
		}
		if _, ok := aop.Arg[int64](p, "id"); ok {
			t.Fatal("converted named type")
		}
		if err := aop.SetArg(p, "id", int64(2)); !errors.Is(err, aop.ErrBinding) || id != 1 {
			t.Fatal(err)
		}
		if err := aop.SetArg(p, "other", ID(2)); !errors.Is(err, aop.ErrBinding) {
			t.Fatal(err)
		}
		if err := aop.SetArg(p, "id", ID(7)); err != nil {
			return err
		}
		if _, ok := aop.Result[*int](p, 0); ok {
			t.Fatal("unset")
		}
		if err := p.ProceedContext(context.WithValue(ctx, marker{}, "child")); err != nil {
			return err
		}
		if got, ok := aop.Result[*int](p, 0); !ok || got != nil {
			t.Fatal("typed nil")
		}
		if err := aop.SetArg(p, "id", ID(8)); !errors.Is(err, aop.ErrStarted) {
			t.Fatal(err)
		}
		if err := p.Proceed(); !errors.Is(err, aop.ErrNextCalled) {
			t.Fatal(err)
		}
		v := 3
		return aop.SetResult(p, 0, &v)
	}
	err := aop.InvokeContext(t.Context(), aop.Meta{Method: "Read"}, nil, written[:], advice, body, aop.Input("id", &id), aop.Output(0, &out))
	if err != nil || calls != 1 || out == nil || *out != 3 {
		t.Fatal(err, calls, out)
	}
	if _, ok := aop.Arg[ID](saved, "id"); ok || saved.Meta() != (aop.Meta{}) || !errors.Is(saved.Proceed(), aop.ErrExpired) || !errors.Is(saved.ProceedContext(t.Context()), aop.ErrExpired) {
		t.Fatal("retained point")
	}
}

func TestShortCircuit(t *testing.T) {
	var x int
	var y *int
	skip := func(ctx context.Context, p aop.Point) error { return aop.SetResult(p, 0, 0) }
	body := func(context.Context) error { t.Fatal("body"); return nil }
	slots := []aop.Slot{aop.Output(0, &x), aop.Output(1, &y)}
	call := func(fn aop.Advice) error {
		return aop.InvokeContext(t.Context(), aop.Meta{}, nil, make([]bool, 2), fn, body, slots...)
	}
	if err := call(skip); !errors.Is(err, aop.ErrMissingResult) {
		t.Fatal(err)
	}
	err := call(func(ctx context.Context, p aop.Point) error {
		if err := skip(ctx, p); err != nil {
			return err
		}
		return aop.SetResult[*int](p, 1, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := call(skip); !errors.Is(err, aop.ErrMissingResult) {
		t.Fatal("slot retained state", err)
	}
}

func TestPanicAndError(t *testing.T) {
	fail := errors.New("failed")
	var saved aop.Point
	advice := func(ctx context.Context, p aop.Point) error { saved = p; return p.Proceed() }
	err := aop.InvokeContext(t.Context(), aop.Meta{}, nil, []bool{false}, advice, func(context.Context) error { return fail })
	if !errors.Is(err, fail) {
		t.Fatal(err)
	}
	defer func() {
		if recover() != fail || saved.Proceed() != aop.ErrExpired {
			t.Fatal("panic swallowed or point alive")
		}
	}()
	aop.InvokeContext(t.Context(), aop.Meta{}, nil, nil, advice, func(context.Context) error { panic(fail) })
}

func TestOnceConcurrent(t *testing.T) {
	var g aop.Gate
	var wg sync.WaitGroup
	won := 0
	for range 32 {
		wg.Go(func() {
			if g.Enter() {
				won++
			}
		})
	}
	wg.Wait()
	if won != 1 {
		t.Fatal(won)
	}
}

func TestInvokeWithoutContextAndVoid(t *testing.T) {
	fail := errors.New("downstream")
	var out int
	var written [1]bool

	err := aop.Invoke(aop.Meta{Method: "Add"}, nil, written[:], func(p aop.Point) error {
		if !errors.Is(p.ProceedContext(t.Context()), aop.ErrNoContext) {
			t.Fatal("expected ErrNoContext")
		}
		return p.Proceed()
	}, func() error {
		out, written[0] = 42, true
		return nil
	})
	if err != nil || out != 42 {
		t.Fatalf("Invoke: err=%v out=%d", err, out)
	}

	err = aop.InvokeVoid(aop.Meta{Method: "Fail"}, nil, []bool{false}, func(p aop.Point) {
		if !errors.Is(p.Proceed(), fail) {
			t.Fatal("void advice did not observe downstream error")
		}
	}, func() error { return fail })
	if !errors.Is(err, fail) {
		t.Fatalf("InvokeVoid lost downstream error: %v", err)
	}
	err = aop.InvokeVoid(aop.Meta{Method: "Skip"}, nil, []bool{false}, func(aop.Point) {}, func() error {
		t.Fatal("body ran")
		return nil
	})
	if !errors.Is(err, aop.ErrMissingResult) {
		t.Fatalf("InvokeVoid expected ErrMissingResult, got %v", err)
	}

	ctx := context.WithValue(t.Context(), marker{}, "preserved")
	err = aop.InvokeContextVoid(ctx, aop.Meta{Method: "CtxVoid"}, nil, []bool{false}, func(_ context.Context, p aop.Point) {
		_ = p.Proceed()
	}, func(got context.Context) error {
		if got.Value(marker{}) != "preserved" {
			t.Fatal("context lost through Proceed()")
		}
		return fail
	})
	if !errors.Is(err, fail) {
		t.Fatalf("InvokeContextVoid lost downstream error: %v", err)
	}
}

func TestLazy(t *testing.T) {
	if got := (aop.Lazy[string]{}).Get(); got != "" {
		t.Fatalf("zero Lazy: %q", got)
	}
	if got := aop.LazyValue("const").Get(); got != "const" {
		t.Fatalf("LazyValue: %q", got)
	}
	calls := 0
	l := aop.LazyOf(func() int {
		calls++
		return calls * 10
	})
	if calls != 0 {
		t.Fatalf("eager evaluation: %d", calls)
	}
	if a, b := l.Get(), l.Get(); a != 10 || b != 20 || calls != 2 {
		t.Fatalf("LazyOf: a=%d b=%d calls=%d", a, b, calls)
	}
}

func TestErrorControl(t *testing.T) {
	var v int
	var saved aop.Point
	failed := errors.New("downstream")
	run := func(fn func(aop.Point)) error {
		return aop.InvokeVoid(aop.Meta{}, nil, []bool{false}, fn, func() error { return failed }, aop.Output(0, &v))
	}
	if err := run(func(p aop.Point) {
		saved = p
		_ = p.Proceed()
		if aop.Error(p) != failed {
			t.Fatal("lost error")
		}
		_ = aop.ClearError(p)
	}); !errors.Is(err, aop.ErrMissingResult) {
		t.Fatal(err)
	}
	if aop.Error(saved) != aop.ErrExpired || aop.ClearError(saved) != aop.ErrExpired {
		t.Fatal("expired")
	}
	if err := run(func(p aop.Point) {
		_ = aop.Return(p, 7, nil)
		if x, ok := aop.Value[int](p); !ok || x != 7 {
			t.Fatal(x)
		}
	}); err != nil || v != 7 {
		t.Fatal(err)
	}
	if err := run(func(p aop.Point) { _ = aop.SetError(p, failed) }); err != failed {
		t.Fatal(err)
	}
}

func TestAnnotationScope(t *testing.T) {
	var saved aop.Point
	err := aop.InvokeVoid(aop.Meta{}, nil, nil, func(p aop.Point) {
		saved = p
		if v, ok := aop.Annotation[ID](p); !ok || v != 7 {
			t.Fatal(v)
		}
		if _, ok := aop.Annotation[marker](p); ok {
			t.Fatal("unexpected tag")
		}
	}, func() error { return nil }, aop.Ann(ID(7)))
	if _, ok := aop.Annotation[ID](saved); ok || err != nil {
		t.Fatal(err)
	}
}

func TestPointFrameLifetime(t *testing.T) {
	var f aop.PointFrame
	var saved aop.Point
	m := aop.Meta{Method: "Test"}
	advice := func(p aop.Point) {
		saved = p
		if p.Meta() != m {
			t.Fatal(p.Meta())
		}
		_ = p.Proceed()
	}
	next := func() error { return nil }
	if err := f.InvokeVoid(&m, nil, nil, advice, next); err != nil {
		t.Fatal(err)
	}
	if err := f.InvokeVoid(&m, nil, nil, advice, next); err != aop.ErrExpired || saved.Proceed() != aop.ErrExpired {
		t.Fatal(err)
	}
}
