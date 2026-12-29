package aop

import "testing"

func TestRepeatPointAttempts(t *testing.T) {
	runWoven(t, `package main

import (
	"context"
	a "github.com/hyperf/hf/src/aop"
)

type key struct{}

var events string

func outer() { events += "outer " }
func retry(ctx context.Context, p a.Point) error {
	if err := a.SetArg(p, "n", 10); err != nil {
		panic(err)
	}
	if p.ProceedContext(context.WithValue(ctx, key{}, 1)) != a.ErrBinding {
		panic("first attempt")
	}
	if n, ok := a.Value[int](p); !ok || n != 12 {
		panic("first result")
	}
	if err := p.Proceed(); err != nil {
		panic(err)
	}
	return a.Error(p)
}
func twice(p a.Point) error {
	events += "inner "
	p.Proceed()
	return p.Proceed()
}
func before(n *int) { events += "before "; *n++ }
func after()        { events += "after " }
func read(ctx context.Context, n int, shared []int) (int, error) {
	events += "body "
	shared[0]++
	if ctx.Value(key{}) == 1 {
		return n + 1, a.ErrBinding
	}
	return n, nil
}

var _ = a.Require(a.Bind(read,
	a.Before(outer, 5), a.Around(retry, 4), a.Before(before, 3), a.Around(twice, 2), a.After(after, 1),
))

func main() {
	shared := []int{0}
	n, err := read(context.Background(), 0, shared)
	if n != 11 || err != nil || shared[0] != 4 {
		panic("attempt arguments or context")
	}
	const inner = "before inner body after body after "
	if events != "outer "+inner+inner {
		panic(events)
	}
}
`)
}

func TestRepeatGuardClearsPreviousResult(t *testing.T) {
	runWoven(t, `package main

import (
	"errors"
	a "github.com/hyperf/hf/src/aop"
)

var attempts int

func guard() error {
	attempts++
	if attempts == 2 {
		return a.ErrStarted
	}
	return nil
}
func read() (int, error) { return 42, a.ErrBinding }
func retry(p a.Point) error {
	for _, want := range []error{a.ErrBinding, a.ErrStarted} {
		if err := p.Proceed(); err != want {
			panic("wrong attempt error")
		}
	}
	if _, ok := a.Value[int](p); ok {
		panic("retained first result")
	}
	return a.ClearError(p)
}

var _ = a.Require(a.Bind(read, a.Around(retry, 1), a.Before(guard)))

func main() {
	n, err := read()
	if n != 0 || !errors.Is(err, a.ErrMissingResult) {
		panic("guard reused previous result")
	}
}
`)
}

func TestProceedClearsOuterResult(t *testing.T) {
	runWoven(t, `package main

import (
	"errors"
	a "github.com/hyperf/hf/src/aop"
)

func read() (int, error) { panic("unexpected call") }
func outer(p a.Point) error {
	if err := a.SetValue(p, 42); err != nil {
		return err
	}
	return p.Proceed()
}
func skip(p a.Point) {}

var _ = a.Require(a.Bind(read, a.Around(outer, 1), a.Around(skip)))

func main() {
	if n, err := read(); n != 0 || !errors.Is(err, a.ErrMissingResult) {
		panic("inner short circuit inherited an outer result")
	}
}
`)
}

func TestRepeatAccumulatesResults(t *testing.T) {
	runWoven(t, `package main

import a "github.com/hyperf/hf/src/aop"

var calls int

func read[T any](n T) (T, error) { calls++; return n, nil }
func increment(n *int)           { *n++ }
func sum(p a.Point) error {
	total := 0
	for range 3 {
		if err := p.Proceed(); err != nil { return err }
		n, ok := a.Value[int](p)
		if !ok { panic("missing value") }
		total += n
	}
	return a.SetValue(p, total)
}

var _ = a.Require(a.Bind(read[int], a.Around(sum), a.Before(increment, -1)))

func main() {
	if n, err := read(1); n != 6 || err != nil || calls != 3 {
		panic("unexpected sum")
	}
	if s, err := read("ok"); s != "ok" || err != nil || calls != 4 {
		panic("repeat leaked into another instance")
	}
}
`)
}

func TestRepeatGenericDirective(t *testing.T) {
	runWoven(t, `package main

import a "github.com/hyperf/hf/src/aop"

var calls int

func twice[U any](p a.Point) { p.Proceed(); p.Proceed() }

//hyperf:aspect twice
func echo[T any](x T) T { calls++; return x }
func main() {
	if echo("ok") != "ok" || echo(42) != 42 || calls != 4 {
		panic("generic repeat")
	}
}
`)
}

func TestRepeatAfterRecoveredPanic(t *testing.T) {
	runWoven(t, `package main

import a "github.com/hyperf/hf/src/aop"

var calls int

func read() (int, error) {
	calls++
	if calls == 1 {
		return calls, a.ErrBinding
	}
	return calls, nil
}
func after() {
	if calls == 2 {
		panic("interrupted")
	}
}
func retry(p a.Point) error {
	if p.Proceed() != a.ErrBinding {
		panic("first attempt")
	}
	func() {
		defer func() {
			if recover() != "interrupted" {
				panic("expected panic")
			}
		}()
		_ = p.Proceed()
	}()
	if _, ok := a.Value[int](p); ok || a.Error(p) != nil {
		panic("stale result")
	}
	return p.Proceed()
}

var _ = a.Require(a.Bind(read, a.Around(retry, 1), a.After(after)))

func main() {
	if n, err := read(); n != 3 || err != nil {
		panic("retry after panic")
	}
}
`)
}
