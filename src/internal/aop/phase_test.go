package aop

import "testing"

func TestPhasePointWrites(t *testing.T) {
	runWoven(t, `package main
import a "github.com/hyperf/hf/src/aop"

type service struct{ calls int }
type label string

func (s *service) Read(key string) (text string, count int64, err error) {
	s.calls++
	defer func() { text += "!" }()
	return key, 0, a.ErrBinding
}
func normalize(p a.BeforePoint) {
	key, ok := a.Arg[string](p, "key")
	if !ok || p.Meta().Method != "Read" { panic("input") }
	a.SetArg(p, "key", key+"+")
}
func decorate(p a.AfterPoint) {
	s, ok := a.Receiver[*service](p)
	if !ok || s.calls != 1 || !p.Returned() || a.Error(p) != a.ErrBinding { panic("exit") }
	key, _ := a.Arg[string](p, "key")
	suffix, _ := a.Annotation[label](p)
	text, ok := a.Result[string](p, 0)
	if !ok || text != "a+!" || key != "a+" { panic("order") }
	count, ok := a.Result[int64](p, 1)
	if !ok || count != 0 { panic("missing zero") }
	a.SetResult(p, 0, text+string(suffix))
	defer a.SetResult(p, 1, count+1)
}
var _ = a.Bind((*service).Read, a.Tag(label("?")))
var _ = a.Require(a.Bind((*service).Read, a.After(decorate, 2), a.Before(normalize, 1)))
func main() {
	text, count, err := new(service).Read("a")
	if text != "a+!?" || count != 1 || err != a.ErrBinding { panic("writeback") }
}
`)
}

func TestAfterPointIsolation(t *testing.T) {
	runWoven(t, `package main
import a "github.com/hyperf/hf/src/aop"

var attempt, exits int
func guard(p a.BeforePoint) error {
	attempt++
	if attempt == 2 { return a.ErrBinding }
	return a.SetArg(p, "n", attempt)
}
func read(n int) (int, error) {
	if n == 3 { panic("body") }
	return n, nil
}
func inner(p a.AfterPoint) {
	n, ok := a.Value[int](p)
	if !ok { return }
	a.SetValue(p, n+10)
	if n == 4 { panic("after") }
}
func outer(p a.AfterPoint) {
	exits++
	n, ok := a.Value[int](p)
	switch attempt {
	case 1, 5:
		if !p.Returned() || !ok || n != attempt+10 { panic("inner result") }
		a.SetValue(p, n+1)
		return
	case 2:
		if !p.Returned() || a.Error(p) != a.ErrBinding { panic("guard error") }
	default:
		if p.Returned() { panic("panic treated as return") }
	}
	if ok || a.SetValue(p, 42) == nil { panic("published missing result") }
}
func retry(p a.Point) error {
	if p.Proceed() != nil { panic("initial call") }
	if n, ok := a.Value[int](p); !ok || n != 12 { panic("first result") }
	if p.Proceed() != a.ErrBinding { panic("rejection") }
	if _, ok := a.Value[int](p); ok { panic("retained first result") }
	for _, want := range []string{"body", "after"} {
		func() {
			defer func() { if recover() != want { panic("unexpected panic") } }()
			p.Proceed()
		}()
		if _, ok := a.Value[int](p); ok { panic("retained partial result") }
	}
	return p.Proceed()
}
var _ = a.Require(a.Bind(read, a.Around(retry, 4), a.After(outer, 3), a.Before(guard, 2), a.After(inner, 1)))
func main() {
	if n, err := read(0); n != 16 || err != nil || exits != 5 { panic("retry") }
}
`)
}

func TestPhasePointBindings(t *testing.T) {
	cfg := importConfig(t)
	const src = `package sample
import a "github.com/hyperf/hf/src/aop"
func run(n int) (int, error) { return n, nil }
`
	for _, tc := range []struct{ phase, body, want string }{
		{"Before", "a.SetValue(p, 1)", "BeforePoint"},
		{"After", `a.SetArg(p, "n", 1)`, "AfterPoint"},
		{"After", "a.SetError(p, nil)", "AfterPoint"},
		{"Before", "p.Proceed()", "Proceed"},
		{"After", "p.Proceed()", "Proceed"},
		{"Before", "a.Error(p)", "BeforePoint"},
		{"After", "a.ClearError(p)", "AfterPoint"},
		{"Before", "a.Point(p).Proceed()", "cannot convert"},
		{"Before", `a.SetArg(p, "n", "x")`, "got string"},
		{"After", "a.SetResult(p, 0, int64(1))", "got int64"},
		{"After", "a.SetResult(p, 1, 1)", "out of range"},
	} {
		fn := "func hook(p a." + tc.phase + "Point) { " + tc.body + " }\n"
		badSource(t, cfg, src+fn+"var _ = a.Bind(run, a."+tc.phase+"(hook))", tc.want)
	}
	badSource(t, cfg, src+`func hook(p a.AfterPoint) error { return nil }
var _ = a.Bind(run, a.After(hook))`, "after must return nothing")
	badSource(t, cfg, src+`func hook(p a.BeforePoint) {}
var _ = a.Bind(run, a.After(hook))`, "BeforePoint requires Before")
	badSource(t, cfg, src+`func hook(p a.AfterPoint) {}
var _ = a.Bind(run, a.Around(hook))`, "AfterPoint requires After")
}
