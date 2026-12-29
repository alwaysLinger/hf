package aop

import (
	"strings"
	"testing"
)

func TestAfterBinding(t *testing.T) {
	cfg := importConfig(t)
	const src = `package sample
import a "github.com/hyperf/hf/src/aop"
func Run(n int) error {return nil}
var _ = a.Bind(Run, a.After(Log))
`
	for _, tc := range []struct{ fn, want string }{
		{"func Log() error {return nil}", "after must return nothing"},
		{"func Log(n string) {}", "cannot bind"},
		{"func Log(p a.Point) {}", "Point advice requires Around"},
	} {
		badSource(t, cfg, src+tc.fn, tc.want)
	}
	dir := bindingModule(t, "run.go", "package sample\nfunc Run(n int) {}\n")
	t.Chdir(dir)
	text, err := Generate(".", "Run", "after", "Log", true)
	if err != nil || !strings.Contains(text, ".After(Log)") || !strings.Contains(text, "func Log(n int)") {
		t.Fatalf("generated after: %s %v", text, err)
	}
}

func TestAfterOrder(t *testing.T) {
	const src = `package main
import a "github.com/hyperf/hf/src/aop"
var events string
type Label string
func outer(n string, label Label) { if recover() != nil { panic("after swallowed panic") }; events += string(label)+n }
func guard(n *string) error {
	if *n == "stop" { return a.ErrBinding }
	*n += "!"
	return nil
}
func inner(n string, prefix string) { events += prefix+n+" " }
func run(n string) error {
	events += "body="+n+" "
	if n == "err!" { return a.ErrStarted }
	if n == "panic!" { panic(n) }
	return nil
}
var spec = a.Annotate[Label](a.After(outer, 20))
var _ = a.Require(a.Bind(run, a.After(inner).With("prefix","inner="), a.Before(guard,10), spec.With("outer=")))
func main() {
	if run("ok") != nil || events != "body=ok! inner=ok! outer=ok!" { panic(events) }
	events = ""
	if run("stop") != a.ErrBinding || events != "outer=stop" { panic(events) }
	events = ""
	if run("err") != a.ErrStarted || events != "body=err! inner=err! outer=err!" { panic(events) }
	events = ""
	defer func(){ if recover() != "panic!" || events != "body=panic! inner=panic! outer=panic!" { panic(events) } }()
	run("panic")
}
`
	runWoven(t, src)
}
