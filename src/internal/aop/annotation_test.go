package aop

import (
	"strings"
	"testing"
)

func TestAnnotationRules(t *testing.T) {
	cfg := importConfig(t)
	const code = `package sample
import a "github.com/hyperf/hf/src/aop"
type Role struct{ Name string }
func Log(r Role){}
func Run(){}
var Spec=a.Annotate[Role](a.Before(Log))
var _=a.Bind(Run,Spec.With(Role{}))
`
	for _, tc := range []struct{ from, to, want string }{
		{"func Run(){}", "func Run(){Spec=Spec}", "read-only"},
		{"func Run(){}", "func Run(){_=&Spec}", "read-only"},
		{"func Run(){}", "func Run(){_=a.Annotate[Role](a.Before(Log))}", "package-level"},
		{"Spec.With(Role{})", "Spec.With(Role{}),a.Tag(Role{})", "duplicate annotation"},
		{"func Run(){}", "func Run(r string){}", "hide"},
	} {

		badSource(t, cfg, strings.Replace(code, tc.from, tc.to, 1), tc.want)
	}
}

func TestStaticSlotReadyDuringInitialization(t *testing.T) {
	// The Go initializer dependency graph cannot see through an interface.
	// The shared annotation slot must be ready at its original declaration.
	runWoven(t, `package main
import a "github.com/hyperf/hf/src/aop"
type role string
var calls int
func config() role { calls++; return "read" }
func audit(p a.Point) error {
	r, ok := a.Annotation[role](p)
	if !ok || r != "read" { return a.ErrBinding }
	return p.Proceed()
}
type service struct{}
func (service) Read() error { return nil }
func (service) ReadOne() error { return nil }
var spec = a.Annotate[role](a.Around(audit))
var _ = a.Require(a.Bind(a.Match("service.Read*"), spec.With(config())))
var reader interface { Read() error } = service{}
var err = reader.Read()
func main() {
	if err != nil { panic(err) }
	if (service{}).ReadOne() != nil || calls != 1 { panic("shared annotation") }
}
`)
}
