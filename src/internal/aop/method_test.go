package aop

import "testing"

func TestInvalidMethodAdvice(t *testing.T) {
	cfg := importConfig(t)
	const head = `package sample
import ("context"; a "github.com/hyperf/hf/src/aop")
type aspect struct{}
var instance = &aspect{}
func run(context.Context) error { return nil }
`
	for _, tc := range []struct{ method, hook, want string }{
		{"", "a.Use(instance)", "no Before, After or Around"},
		{"func (aspect) Before(context.Context, int) {}", "a.Use(instance)", "aop.BeforePoint"},
		{"func (aspect) Around(context.Context, a.Point) int { return 0 }", "a.Use(instance)", "aop.Point"},
		{"func (aspect) Before(context.Context, a.BeforePoint) {}\nfunc (aspect) After(context.Context, a.AfterPoint) error { return nil }", "a.Use(instance)", "aop.AfterPoint"},
		{"func (aspect) Around(context.Context, a.Point) {}", "a.Use(instance, 1, 2)", "at most one"},
		{"func (aspect) Before(context.Context, a.BeforePoint) {}", "a.Use(instance), a.Before((instance).Before)", "duplicate advice"},
		{"var x interface{ Before(context.Context, a.BeforePoint) }", "a.Use(x)", "concrete"},
		{"var x interface{ Before(context.Context, a.BeforePoint) }", "a.Before(x.Before)", "concrete"},
		{"func (aspect) Before(context.Context, a.BeforePoint) {}", "a.Before(aspect.Before)", "method value"},
		{"func (aspect) Before(_ context.Context, p a.BeforePoint) { a.Arg[int](p, \"missing\") }", "a.Use(instance)", "missing"},
	} {
		badSource(t, cfg, head+tc.method+"\nvar _ = a.Bind(run, "+tc.hook+")", tc.want)
	}
}

func TestDistinctAdviceInstances(t *testing.T) {
	runWoven(t, `package main
import ("context"; a "github.com/hyperf/hf/src/aop")
type step struct{ n int }
var order int
func (s step) Before(context.Context, a.BeforePoint) { order = 10*order+s.n }
type stop[P any] struct{}
func (stop[P]) Around(context.Context, P) { order *= 10 }
func run() { panic("short circuit") }
var steps = []step{{3},{4}}
var _ = a.Bind(run, a.Use(step{1}), a.Use(step{2}), a.Use(steps[0]), a.Use(steps[1]), a.Use(stop[a.Point]{}))
func main() { run(); if order != 12340 { panic(order) } }
`)
}

func TestReceiverCapture(t *testing.T) {
	runWoven(t, `package main
import ("context"; a "github.com/hyperf/hf/src/aop")
type counter int
var ref counter
var copyOf = new(counter)
var calls int
func (c *counter) Inc() { *c++ }
func (c counter) Check() { if c != 0 { panic("value receiver was not captured") } }
type policy[T any] struct { value T }
func (s *policy[T]) Before(_ context.Context, p a.BeforePoint) {
	a.SetArg(p,"n",s.value)
}
func build() *policy[int] { calls++; return &policy[int]{42} }
func readOne(n int) int { return n }
func readTwo(n int) int { return n }
var _ = a.Require(a.Bind(a.Match("read*"), a.Before(ref.Inc), a.Before(copyOf.Check), a.Use(build(), 1)))
func main() {
	*copyOf = 1
	if readOne(0) != 42 || readTwo(0) != 42 || ref != 2 || calls != 1 { panic("wrong receiver") }
}
`)
}
