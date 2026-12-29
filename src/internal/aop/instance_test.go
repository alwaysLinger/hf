package aop

import "testing"

func TestExactFunctions(t *testing.T) {
	runWoven(t, `package main

import a "github.com/hyperf/hf/src/aop"

type ID int
type Alias = int

var log string

func all[U any](p a.Point) {
	log += "all "
	_, ok := a.Arg[U](p, "x")
	if !ok {
		panic("generic advice")
	}
	_ = p.Proceed()
}

//hyperf:aspect all priority=10
func save[T any](x T) T { return x }
func bump(x *int)       { log += "int "; *x++ }
func rename(x *ID)      { log += "ID "; *x += 2 }

var _ = a.Require(a.Bind(save[Alias], a.Before(bump)))
var _ = a.Require(a.Bind(save[ID], a.Before(rename)))

func forward[T any](x T) T { return save(x) }
func mark()                { log += "hit " }
func unused[A, B any]()    {}

var _ = a.Require(a.Bind(unused[string, []int], a.Before(mark)))

func main() {
	f := save[int]
	if f(2) != 3 || forward(ID(2)) != 4 || forward("a") != "a" {
		panic("wrong type")
	}
	unused[string, []int]()
	unused[[]int, string]()
	if log != "all int all ID all hit " {
		panic(log)
	}
}
`)
}

func TestExactMethods(t *testing.T) {
	runWoven(t, `package main

import a "github.com/hyperf/hf/src/aop"

type Box[V any] struct{ value V }

func (b *Box[T]) Get() (T, error) { return b.value, nil }
func (b Box[T]) Set(x T) T        { return x }
func wrapped(p a.Point) error {
	b, ok := a.Receiver[*Box[int]](p)
	if !ok {
		panic("receiver")
	}
	if err := p.Proceed(); err != nil {
		return err
	}
	return a.SetValue(p, b.value+1)
}
func update(x *any) {
	if *x != nil {
		panic("interface")
	}
	*x = "filled"
}

var _ = a.Require(a.Bind((*Box[int]).Get, a.Around(wrapped)))
var _ = a.Require(a.Bind(Box[any].Set, a.Before(update)))

func main() {
	var r interface{ Get() (int, error) } = &Box[int]{7}
	if n, err := r.Get(); err != nil || n != 8 {
		panic("method")
	}
	if s, _ := (&Box[string]{"ok"}).Get(); s != "ok" {
		panic("other method")
	}
	if (Box[any]{}).Set(nil) != "filled" || (Box[string]{}).Set("x") != "x" {
		panic("interface value")
	}
}
`)
}

func TestExactAnnotations(t *testing.T) {
	runWoven(t, `package main

import a "github.com/hyperf/hf/src/aop"

type Tag string

var hits string
var Policy = a.Annotate[Tag](a.Before(check))

func check(tag Tag) { hits += string(tag) }
func audit(p a.Point, extra string) {
	v, ok := a.Annotation[Tag](p)
	if !ok || v != "i" || extra != "!" {
		panic("missing metadata")
	}
	hits += extra
	_ = p.Proceed()
}
func provider() func() string { hits += "init"; return func() string { return "!" } }
func F[T any](x T)            {}

var _ = a.Bind(a.Match("F"), Policy.With("g"))
var _ = a.Require(a.Bind(F[int], Policy.With("i"), a.Around(audit).WithFunc("extra", provider())))

func main() {
	F(1)
	F("x")
	if hits != "initi!g" {
		panic(hits)
	}
}
`)
}

func TestExactSafety(t *testing.T) {
	cfg := importConfig(t)
	badSource(t, cfg, `package sample

import a "github.com/hyperf/hf/src/aop"

type T int

func F[T any](x T) {}
func audit()       {}

var _ = a.Bind(F[T], a.Before(audit))
`, "shadows")
	badSource(t, cfg, `package sample

import a "github.com/hyperf/hf/src/aop"

type ID = int

func F[T any](x T) {}
func audit()       {}

var _ = a.Bind(F[int], a.Before(audit))
var _ = a.Bind(F[ID], a.Before(audit))
`, "duplicate advice")
	badSource(t, cfg, `package sample

import a "github.com/hyperf/hf/src/aop"

func F[T any](x T)    {}
func audit(p a.Point) { _, _ = a.Arg[string](p, "x") }

var _ = a.Bind(F[int], a.Around(audit))
`, "parameter \"x\" has type int")
}

// An instantiation may look like a context parameter or an error result.
// Neither should change the business slots seen by the declaration's hooks.
func TestExactSlotRoles(t *testing.T) {
	runWoven(t, `package main

import (
	"context"
	a "github.com/hyperf/hf/src/aop"
)

var got any

func check[U any](x U) { got = x }
func read[U any](p a.Point) {
	_ = p.Proceed()
	if _, ok := a.Value[U](p); !ok {
		panic("missing value")
	}
}

//hyperf:before check
//hyperf:aspect read
func F[T any](ctx context.Context, x T) T { return x }
func observe()                            {}

var _ = a.Bind(F[context.Context], a.Before(observe))
var _ = a.Bind(F[error], a.Before(observe))

func main() {
	ctx := context.Background()
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	if F(ctx, child) != child || got != child {
		panic("wrong context")
	}
	if F[error](ctx, nil) != nil || got != nil {
		panic("error as a value")
	}
}
`)
}

func TestExactAdviceCannotItselfBeWoven(t *testing.T) {
	badSource(t, importConfig(t), `package sample

import a "github.com/hyperf/hf/src/aop"

//hyperf:before check
func F[T any](x T)     {}
func check[T any](x T) {}

type Tag int

func audit() {}

var Spec = a.Annotate[Tag](a.Before(audit))
var _ = a.Bind(check[int], Spec.With(9))
`, "cannot use woven")
}

func TestContextBindingByName(t *testing.T) {
	runWoven(t, `package main

import (
	"context"
	a "github.com/hyperf/hf/src/aop"
)

type Ctx = context.Context

var request, value, point Ctx

func save[T any](ctx Ctx, data T) {}
func record(data, c Ctx) { value, request = data, c }
func wrap(data Ctx, p a.Point) { point = data; _ = p.Proceed() }
var _ = a.Require(a.Bind(save[Ctx], a.Before(record), a.Around(wrap)))

func echo[T any](data T) {}
func audit(data Ctx) { value = data }
var _ = a.Require(a.Bind(echo[Ctx], a.After(audit)))

func main() {
	ctx := context.Background()
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	save(ctx, child)
	if request != ctx || value != child || point != ctx {
		panic("wrong context slot")
	}
	echo(ctx)
	if value != ctx {
		panic("missing business context")
	}
}
`)
}

func TestExactShadowedOptionTypes(t *testing.T) {
	cfg := importConfig(t)
	for _, binding := range []string{`a.Before(before).With("tag",123)`, `Spec.With(123)`} {
		badSource(t, cfg, `package sample
import a "github.com/hyperf/hf/src/aop"
type T int
func F[T any](x T) T {return x}
func before(tag a.Lazy[T]) {}
var Spec=a.Annotate[T](a.Before(before))
var _=a.Bind(F[int],`+binding+`)
`, "shadows")
	}
}
