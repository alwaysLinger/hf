package aopcompiler

import (
	"strings"
	"testing"
)

func TestAnnotationRules(t *testing.T) {
	cfg := importConfig(t)
	const code = `package sample
import a "github.com/hyperf/hf/aop"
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
