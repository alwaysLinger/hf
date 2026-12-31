package aopcompiler

import (
	"strings"
	"testing"
)

func TestWhitespaceAfterDirectivePrefix(t *testing.T) {
	cfg := importConfig(t)
	for _, sep := range []string{" ", "\t", " \t "} {
		for _, kind := range []string{"before", "after", "aspect", "repeat"} {
			badSource(t, "", "package sample\n//hyperf:"+sep+kind+" Guard\nfunc Read(){}\n", "was removed")
		}
		const source = `package sample
import ("context";a "github.com/hyperf/hf/aop")
type Limit struct { Key string }
func Guard(_ context.Context, p a.Point) error {return p.Proceed()}
var _ = a.OnAnnotation[Limit](a.Func(Guard))
//hyperf:annotation Limit Key="two  words"
func Read() {}
`
		ts := planSample(t, cfg, strings.Replace(source, "hyperf:annotation", "hyperf:"+sep+"annotation", 1))
		if len(ts) != 1 || len(ts[0].hooks) != 1 || len(ts[0].annotations) != 1 || !strings.Contains(ts[0].annotations[0].fields, `"two  words"`) {
			t.Fatalf("lost binding or literal with separator %q: %+v", sep, ts)
		}
	}
}

func TestGenericListenerIdentity(t *testing.T) {
	const src = `package sample
import ("context";a "github.com/hyperf/hf/aop")
type Red struct{}
type Blue struct{}
type Alias = Red
func verify[T any](_ context.Context,p a.Point)error{_,_=a.Annotation[T](p);return p.Proceed()}
func run(){}
var _ = a.OnAnnotation[Red](a.Func(verify[Red]))
var _ = a.OnAnnotation[Blue](a.Func(verify[Blue]))
var _ = a.Require(a.Weave(run,a.WithAnnotation(Red{},Blue{})))
`
	cfg := importConfig(t)
	ts := planSample(t, cfg, src)
	if len(ts) != 1 || len(ts[0].hooks) != 2 {
		t.Fatalf("want both instantiated listeners, got %+v", ts)
	}
	badSource(t, cfg, strings.Replace(src, "verify[Blue]", "verify[Alias]", 1), "duplicate aspect")
}

func TestDynamicAnnotationInitializerCycle(t *testing.T) {
	const src = `package sample
import ("context";a "github.com/hyperf/hf/aop")
type Limit struct{ Max int }
var cached = Run()
func policy() Limit {return Limit{Max:cached}}
func guard(_ context.Context,p a.Point)error{
 read:=a.Point.Meta
 _=read(p)
 return p.Proceed()
}
func Run() int {return 7}
var _=a.Require(a.Weave(Run,a.WithAspect(a.Func(guard)),a.WithAnnotation(policy)))
`
	cfg := importConfig(t)
	badSource(t, cfg, src, "initialization cycle", "Run")
	planSample(t, cfg, strings.Replace(src, "Max:cached", "Max:5", 1))
}
