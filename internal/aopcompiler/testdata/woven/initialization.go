package sample

import (
	"context"

	a "github.com/hyperf/hf/aop"
)

type ordered struct{}

func (ordered) Process(_ context.Context, p a.Point) error { return p.Proceed() }

var initializers string

func step(name string) ordered { initializers += name; return ordered{} }

func delayed() string { initializers += "0"; return "1" }

func initTarget() {}

var _ = a.Weave(initTarget, a.WithAspect(step(later), step("2")))
var later = delayed()

var targetOrder string

func newAspect() ordered { targetOrder += "a"; return ordered{} }

func setup() int { targetOrder += "b"; return 1 }

func recursive(n int) int {
	if n > 0 {
		return recursive(n - 1)
	}
	return ready
}

var _ = a.Weave(recursive, a.WithAspect(newAspect()))
var ready = setup()

type Flag struct{}

// This method only implements Aspect after instantiation.
type tracker[T any] struct{}

func (tracker[T]) Process(_ T, _ a.Point) error { return nil }

func (tracker[T]) Load() {}

var recorded string

func record(_ context.Context, p a.Point) error { recorded += p.Meta().Method; return p.Proceed() }

var _ = a.Weave(a.Match("tracker.*"), a.WithAspect(a.Func(record)))

type dependent[C interface{ Err() E }, E any] struct{}

func (dependent[C, E]) Process(_ C, _ a.Point) E {
	var zero E
	return zero
}

func (dependent[C, E]) Load() {}

var _ a.Aspect = dependent[context.Context, error]{}
var _ = a.Weave(a.Match("dependent.*"), a.WithAspect(a.Func(record)))

type implicit[C interface{ Err() E }, E any] struct{}

func (implicit[C, E]) Process(_ C, _ a.Point) error { return nil }
func (implicit[C, E]) Load()                        {}

var _ a.Aspect = implicit[context.Context, error]{}
var _ = a.Weave(a.Match("implicit.*"), a.WithAspect(a.Func(record)))

// A named factory can return the woven function itself without an
// initialization dependency. It must not be evaluated at package startup.
type callback struct{ Target func() int }

func callbackConfig[T any]() callback { return callback{Target: configured} }

func checkCallback(_ context.Context, p a.Point) error {
	if cfg, ok := a.Annotation[callback](p); !ok || cfg.Target == nil {
		panic("missing callback")
	}
	return p.Proceed()
}

func configured() int { return 42 }

var _ = a.Require(a.Weave(configured, a.WithAspect(a.Func(checkCallback)), a.WithAnnotation(callbackConfig[int])))
