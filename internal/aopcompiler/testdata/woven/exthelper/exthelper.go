package exthelper

import (
	"context"
	"sync"

	"github.com/hyperf/hf/aop"
)

// UsedAnn and UnusedAnn test lazy dynamic annotation evaluation across packages.
type UsedAnn struct{ Factor int }
type UnusedAnn struct{ Label string }

// hiddenAnn is an unexported annotation struct returned by exported providers,
// verifying dynamic fallback never spells an unexported cross-package type name.
type hiddenAnn struct{ Delta int }

var (
	hiddenCalls     int
	hiddenMetaCalls int
)

func ResetHidden() {
	mu.Lock()
	hiddenCalls, hiddenMetaCalls = 0, 0
	mu.Unlock()
}

func HiddenCounts() (int, int) {
	mu.Lock()
	defer mu.Unlock()
	return hiddenCalls, hiddenMetaCalls
}

func MakeHidden() hiddenAnn {
	mu.Lock()
	hiddenCalls++
	mu.Unlock()
	return hiddenAnn{Delta: 7}
}

func MakeHiddenMeta(m aop.Meta) hiddenAnn {
	mu.Lock()
	hiddenMetaCalls++
	mu.Unlock()
	return hiddenAnn{Delta: len(m.Method)}
}

func ReadHidden(p aop.Point) error {
	h1, ok1 := aop.Annotation[hiddenAnn](p)
	h2, ok2 := aop.Annotation[hiddenAnn](p)
	if !ok1 || !ok2 || h1 != h2 {
		panic("hidden lazy annotation mismatch")
	}
	aop.SetArg(p, "n", aop.Arg[int](p, "n")+h1.Delta)
	return p.Proceed()
}

type Recv interface {
	Scale() int
}

var (
	mu     sync.Mutex
	events []string
	saved  aop.Point
)

func Reset() {
	mu.Lock()
	events = nil
	saved = aop.Point{}
	mu.Unlock()
}

func Events() []string {
	mu.Lock()
	defer mu.Unlock()
	out := make([]string, len(events))
	copy(out, events)
	return out
}

func Record(msg string) {
	mu.Lock()
	events = append(events, msg)
	mu.Unlock()
}

func SavedPoint() aop.Point {
	mu.Lock()
	defer mu.Unlock()
	return saved
}

func CapturePoint(p aop.Point) {
	mu.Lock()
	saved = p
	mu.Unlock()
}

// InspectAndScale reads receiver, dynamic annotation (twice to verify per-invocation caching),
// rewrites arg by dynamic name, delegates, and scales result by dynamic index.
func InspectAndScale(p aop.Point, argName string, resIdx int) error {
	Record("ext:before:" + p.Meta().Method)
	ann1, ok1 := aop.Annotation[UsedAnn](p)
	ann2, ok2 := aop.Annotation[UsedAnn](p)
	if !ok1 || !ok2 || ann1 != ann2 {
		panic("lazy annotation mismatch")
	}
	v := aop.Arg[int](p, argName)
	aop.SetArg(p, argName, v+ann1.Factor)
	if err := p.Proceed(); err != nil {
		return err
	}
	res, ok := aop.Result[int](p, resIdx)
	if !ok {
		panic("missing result")
	}
	scale := 1
	if p.Meta().Receiver != "" {
		scale = aop.Receiver[Recv](p).Scale()
	}
	aop.SetResult(p, resIdx, res*scale)
	Record("ext:after:" + p.Meta().Method)
	return nil
}

// DeferRead logs the final result inside a deferred cross-package call.
func DeferRead(p aop.Point) {
	if res, ok := aop.Result[int](p); ok && res > 0 {
		Record("ext:defer:ok")
	} else {
		Record("ext:defer:unset")
	}
}

// RetryFlow exercises SetArg(ctx), ProceedContext(C/D), panic recovery (including inner defer
// reading a business defer-modified result before panicking), ProceedContext(nil),
// normal Proceed() restoring B, and short-circuit SetValue(p, 0) across a dynamic boundary.
func RetryFlow(ctx context.Context, p aop.Point, key any, scopeB context.Context, panicScopes []context.Context, shortCircuit bool) error {
	if err := p.Proceed(); err != nil {
		panic(err)
	}
	aop.SetArg(p, "ctx", scopeB)
	for _, attemptCtx := range panicScopes {
		func() {
			defer func() {
				if recover() != "boom" {
					panic("expected boom panic")
				}
			}()
			_ = p.ProceedContext(attemptCtx)
		}()
		if got, ok := aop.Result[int](p); ok || got != 0 {
			panic("dynamic panic leaked result")
		}
		if ctx.Value(key) != 1 || aop.Arg[context.Context](p, "ctx").Value(key) != 2 {
			panic("dynamic context leaked")
		}
	}
	// ProceedContext(nil) uses Background for this round only.
	if err := p.ProceedContext(nil); err != nil {
		panic(err)
	}
	if got, ok := aop.Result[int](p); !ok || got != 99 {
		panic("dynamic ProceedContext(nil) did not use Background")
	}
	if shortCircuit {
		aop.SetValue(p, 0)
		return nil
	}
	return p.Proceed()
}

// BadArg exercises runtime error handling when a dynamic helper requests a missing argument.
func BadArg(p aop.Point) error {
	_ = aop.Arg[int](p, "doesNotExist")
	return p.Proceed()
}

// BadResult exercises runtime error handling when a dynamic helper requests an out-of-range result.
func BadResult(p aop.Point) error {
	if err := p.Proceed(); err != nil {
		return err
	}
	_, _ = aop.Result[int](p, 5)
	return nil
}

// Reenter attempts a reentrant Proceed while already inside Proceed.
func Reenter(p aop.Point) error {
	return p.Proceed()
}

// CrossPkgAspect demonstrates a cross-package aspect calling its own same-package helper.
type CrossPkgAspect struct{}

func (a CrossPkgAspect) Process(_ context.Context, p aop.Point) error {
	a.bump(p)
	return p.Proceed()
}

func (CrossPkgAspect) bump(p aop.Point) {
	aop.SetArg(p, "n", aop.Arg[int](p, "n")+10)
}
