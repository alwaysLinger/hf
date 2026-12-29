package aop_test

import (
	"context"
	"errors"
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
		if err := p.ProceedContext(context.WithValue(ctx, marker{}, "child")); err != nil {
			t.Fatal(err)
		}
		v := 3
		return aop.SetResult(p, 0, &v)
	}
	err := aop.InvokeContext(t.Context(), aop.Meta{Method: "Read"}, nil, written[:], advice, body, aop.Input("id", &id), aop.Output(0, &out))
	if err != nil || calls != 2 || out == nil || *out != 3 {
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
	call := func() error { return nil }
	if err := f.InvokeVoid(&m, nil, nil, advice, call); err != nil {
		t.Fatal(err)
	}
	if err := f.InvokeVoid(&m, nil, nil, advice, call); err != aop.ErrExpired || saved.Proceed() != aop.ErrExpired {
		t.Fatal(err)
	}
}

func TestGeneratedInvocationLifetime(t *testing.T) {
	meta := &aop.Meta{Method: "Read"}
	call := func() error { return nil }
	callCtx := func(context.Context) error { return nil }
	ctx := t.Context()
	for _, c := range []*aop.Invocation{
		aop.Begin(nil, nil, call),
		aop.Begin(meta, nil, nil),
		aop.BeginFull(nil, nil, nil, call, nil, nil),
		aop.BeginFull(meta, nil, nil, nil, nil, nil),
		aop.BeginFull(meta, nil, nil, call, t.Context(), callCtx),
		aop.BeginContext(nil, nil, nil, &ctx, callCtx),
		aop.BeginContext(meta, nil, nil, nil, callCtx),
		aop.BeginContext(meta, nil, nil, &ctx, nil),
	} {
		p := c.Point()
		if p.Meta() != (aop.Meta{}) || p.Proceed() != aop.ErrExpired || c.Finish(nil) != aop.ErrExpired {
			t.Fatal("invalid invocation is live")
		}
	}
	for _, c := range []*aop.Invocation{
		aop.Begin(meta, nil, call),
		aop.BeginFull(meta, nil, nil, nil, t.Context(), callCtx),
		aop.BeginContext(meta, nil, nil, &ctx, callCtx),
	} {
		p := c.Point()
		if p.Meta() != *meta || p.Proceed() != nil || c.Point().Proceed() != nil || c.Finish(nil) != nil {
			t.Fatal("point copies did not share one continuation")
		}
		c.Close()
		c.Close()
		if p.Meta() != (aop.Meta{}) || p.Proceed() != aop.ErrExpired || c.Finish(nil) != aop.ErrExpired {
			t.Fatal("retained point is live")
		}
	}
}

func TestPhasePointLifetime(t *testing.T) {
	meta := &aop.Meta{Method: "Find"}
	n := 1
	in, before := aop.BeginBefore(meta, nil, aop.Input("n", &n))
	if before.Meta() != *meta || in.Point().Proceed() != aop.ErrExpired {
		t.Fatal("unexpected Before access")
	}
	in.Close()
	if err := aop.SetArg(before, "n", 2); err != aop.ErrExpired || n != 1 {
		t.Fatal("expired Before wrote an input", err)
	}

	for _, returned := range []bool{true, false} {
		out, after := aop.BeginAfter(meta, nil, []bool{true}, nil, returned, aop.Output(0, &n))
		if after.Meta() != *meta || after.Returned() != returned || out.Point().Proceed() != aop.ErrExpired {
			t.Fatal("unexpected After access")
		}
		if _, ok := aop.Value[int](after); ok != returned {
			t.Fatal("panic exposed a partial result")
		}
		if !returned && aop.SetValue(after, 2) != aop.ErrMissingResult {
			t.Fatal("panic allowed a write")
		}
		out.Close()
		if after.Returned() || aop.Error(after) != aop.ErrExpired || aop.SetValue(after, 2) != aop.ErrExpired || n != 1 {
			t.Fatal("expired After retained access")
		}
	}
}

func TestProceedReplacesPendingError(t *testing.T) {
	ctx := t.Context()
	downstream := errors.New("downstream")
	call := func(got context.Context) error {
		if got != ctx {
			t.Fatal("Proceed lost the original context")
		}
		return downstream
	}
	c := aop.BeginFull(&aop.Meta{}, nil, nil, nil, ctx, call)
	defer c.Close()
	p := c.Point()
	if err := aop.SetError(p, errors.New("before")); err != nil {
		t.Fatal(err)
	}
	if err := p.Proceed(); err != downstream || aop.Error(p) != downstream {
		t.Fatalf("Proceed returned %v, stored %v", err, aop.Error(p))
	}
	if err := c.Finish(nil); err != nil {
		t.Fatalf("advice handled the downstream error, got %v", err)
	}
}

func TestRepeatContext(t *testing.T) {
	ctx := t.Context()
	child := context.WithValue(ctx, marker{}, "child")
	x := 1
	var p aop.Point
	call := func(got context.Context) error {
		if p.Proceed() != aop.ErrProceedInProgress {
			t.Fatal("reentry")
		}
		if got == child {
			return aop.ErrBinding
		}
		if got != ctx || x != 2 {
			t.Fatal("lost original context or input")
		}
		return nil
	}
	c := aop.BeginFull(&aop.Meta{}, nil, nil, nil, ctx, call, aop.Input("x", &x))
	p = c.Point()
	if err := aop.SetArg(p, "x", 2); err != nil {
		t.Fatal(err)
	}
	if err := p.ProceedContext(child); err != aop.ErrBinding || aop.Error(p) != err {
		t.Fatal(err)
	}
	if err := aop.SetArg(p, "x", 3); err != aop.ErrStarted {
		t.Fatal(err)
	}
	if err := c.Point().Proceed(); err != nil || aop.Error(p) != nil || c.Finish(nil) != nil {
		t.Fatal("stale error")
	}
	c.Close()
	if p.Proceed() != aop.ErrExpired || p.ProceedContext(ctx) != aop.ErrExpired {
		t.Fatal("expired point remained callable")
	}
}

func TestRepeatAfterPanic(t *testing.T) {
	count := 0
	var value int
	c := aop.BeginFull(&aop.Meta{}, nil, []bool{false}, func() error {
		count++
		if count == 1 {
			panic("failed")
		}
		return nil
	}, nil, nil, aop.Output(0, &value))
	defer c.Close()
	p := c.Point()
	if err := p.ProceedContext(t.Context()); err != aop.ErrNoContext {
		t.Fatal(err)
	}
	if err := aop.Return(p, 42, aop.ErrBinding); err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recover() != "failed" || aop.Error(p) != nil {
				t.Fatal("panic swallowed or previous override retained")
			}
		}()
		_ = p.Proceed()
	}()
	if _, ok := aop.Value[int](p); ok {
		t.Fatal("stale result after panic")
	}
	if err := p.Proceed(); err != nil || count != 2 {
		t.Fatal(err, count)
	}
}

func TestRepeatRejectsOverlap(t *testing.T) {
	entered := make(chan struct{})
	resume := make(chan struct{})
	c := aop.Begin(&aop.Meta{}, nil, func() error {
		close(entered)
		<-resume
		return nil
	})
	defer c.Close()
	p := c.Point()
	done := make(chan error)
	go func() { done <- p.Proceed() }()
	<-entered
	err := p.Proceed()
	close(resume)
	if first := <-done; first != nil || err != aop.ErrProceedInProgress {
		t.Fatal(first, err)
	}
}
