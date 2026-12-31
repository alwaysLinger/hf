package aopcompiler

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAnnotationRules(t *testing.T) {
	cfg := importConfig(t)
	const code = `package sample
import ("context";a "github.com/hyperf/hf/aop")
type Role struct{ Name string }
func Log(_ context.Context, p a.Point)error{_,_=a.Annotation[Role](p);return p.Proceed()}
func Run(){}
var _=a.OnAnnotation[Role](a.Func(Log))
var _=a.Require(a.Weave(Run,a.WithAnnotation(Role{})))
`
	for _, tc := range []struct{ from, to, want string }{
		{"var _=a.OnAnnotation[Role](a.Func(Log))", "", "Require"},
		{"var _=a.OnAnnotation", "var _=a.OnAnnotation[Role](a.Func(Log));var _=a.OnAnnotation", "duplicate"},
		{"a.Func(Log))", "a.Func(Log),a.WithAnnotation(Role{}))", "OnAnnotation"},
		{"OnAnnotation[Role]", "OnAnnotation[int]", "named struct"},
		{"WithAnnotation(Role{})", "WithAnnotation()", "at least one"},
		{"WithAnnotation(Role{})", "WithAnnotation(Role{},Role{})", "duplicate annotation"},
		{"WithAnnotation(Role{})", "WithAnnotation(Role{}),a.WithAspect(a.Func(Log))", "duplicate aspect"},
		{"WithAnnotation(Role{})", "WithAnnotation(1)", "named struct"},
		{"WithAnnotation(Role{})", "WithAnnotation((func()Role)(nil))", "nil"},
		{"WithAnnotation(Role{})", "WithAnnotation(func(x int)Role{return Role{}})", "provider"},
		{"WithAnnotation(Role{})", "WithAnnotation(Role{}),a.WithRequireError()", "last"},
		{"func Run(){}", "func Run(){};var _=a.Weave(a.Match(\"Run\"),a.WithAnnotation(Role{}));var _=a.Weave(a.Match(\"R*\"),a.WithAnnotation(Role{}))", "duplicate annotation"},
	} {
		badSource(t, cfg, strings.Replace(code, tc.from, tc.to, 1), tc.want)
	}
}

func TestListenerCannotBeWovenEvenWithoutTargets(t *testing.T) {
	badSource(t, importConfig(t), strings.Replace(declarations, "a.Func(Trace)", "Policy{}", 1)+`
var _=a.OnAnnotation[T](a.Func(Trace))
var _=a.Weave(Trace,a.WithAspect(Policy{}))
`, "woven function")
}

func TestInvalidProviders(t *testing.T) {
	cfg := importConfig(t)
	badSource(t, cfg, sample+`
type F func()
func (F) Process(context.Context,a.Point)error{return nil}
func makeF()F{return func(){}}
var _=a.Weave(Run,a.WithAspect(makeF()))
`, "aop.Func")
	badSource(t, cfg, `package sample
import a "github.com/hyperf/hf/aop"
func panic(any){}
type Role struct{}
func Run()error{return nil}
var _=a.Weave(Run,a.WithAnnotation(func()Role{return Role{}}))
`, "shadows predeclared panic")
	badSource(t, cfg, `package sample
import a "github.com/hyperf/hf/aop"
type Role struct{}
func Run(){_ = recover()}
var _=a.Weave(Run,a.WithAnnotation(Role{}))
`, "direct recover")
}

func TestProviderInitializationCycle(t *testing.T) {
	const src = `package sample
import ("context"; a "github.com/hyperf/hf/aop")
func Load() int { return 1 }
type Config struct{ Target func() int }
func Trace(_ context.Context, p a.Point) error {
	_, _ = a.Annotation[Config](p)
	return p.Proceed()
}
`
	cfg := importConfig(t)
	badSource(t, cfg, src+`var _ = a.Weave(Load, a.WithAspect(a.Func(Trace)), a.WithAnnotation(Config{Target:Load}))`,
		"bad.go:9:", "initialization cycle", "Load", "bad.go:3")
	badSource(t, cfg, src+`type Policy struct{ Target func() int }
func (Policy) Process(_ context.Context, p a.Point) error { return p.Proceed() }
var policy = Policy{Target: Load}
var _ = a.Weave(Load, a.WithAspect(policy))`,
		"bad.go:12:", "initialization cycle", "Load")
	// An annotation with no reader creates no dependency from the wrapper.
	planSample(t, cfg, src+`func Pass(_ context.Context,p a.Point) error {return p.Proceed()}
var _ = a.Weave(Load, a.WithAspect(a.Func(Pass)), a.WithAnnotation(Config{Target:Load}))`)
	badSource(t, cfg, src+`func Read() int { return 2 }
var _ = a.Weave(Load, a.WithAspect(a.Func(Trace)), a.WithAnnotation(Config{Target: Read}))
var _ = a.Weave(Read, a.WithAspect(a.Func(Trace)), a.WithAnnotation(Config{Target: Load}))`,
		"initialization cycle", "Load")
	badSource(t, cfg, src+`var target = Load
func makeConfig() Config { return Config{target} }
var _ = a.Weave(Load, a.WithAspect(a.Func(Trace)), a.WithAnnotation(makeConfig))`,
		"initialization cycle", "Load")
	const policy = `type Policy struct{ Target func() int }
func (Policy) Process(_ context.Context, p a.Point) error { return p.Proceed() }
`
	badSource(t, cfg, src+policy+`func makeConfig() Config { return Config{} }
var _ = a.Weave(Load, a.WithAspect(a.Func(Trace)), a.WithAnnotation(makeConfig))
var _ = a.Weave(makeConfig, a.WithAspect(Policy{Target:Load}))`, "initialization cycle", "Load")
	// Even an unread factory contributes dependencies to the original marker.
	badSource(t, cfg, src+policy+`var target = Load
func makeConfig() Config { return Config{target} }
var _ = a.Weave(Load, a.WithAspect(Policy{}), a.WithAnnotation(makeConfig))`, "initialization cycle", "Load")
}

func TestGenericProcessTargetGuard(t *testing.T) {
	cfg := importConfig(t)
	const header = `package sample
import ("context"; a "github.com/hyperf/hf/aop")
type Config struct{}
type MetaOnly struct{}
func Trace(_ context.Context, p a.Point) error { return p.Proceed() }
var _ = a.OnAnnotation[Config](a.Func(Trace))
type Generic[P any] struct{}
`
	// Declaration-level annotation on a generic Process that can specialize to aop.Aspect must fail.
	badSource(t, cfg, header+`//hyperf:annotation Config
func (Generic[P]) Process(context.Context, P) error { return nil }
`, "Aspect.Process")
	// Even metadata-only declaration-level annotation on a specializable Process must fail.
	badSource(t, cfg, header+`//hyperf:annotation MetaOnly
func (Generic[P]) Process(context.Context, P) error { return nil }
`, "Aspect.Process")
	// Exact business instantiation remains allowed, while exact aop.Point instantiation is rejected.
	planSample(t, cfg, header+`func (Generic[P]) Process(context.Context, P) error { return nil }
var _ = a.Weave(Generic[int].Process, a.WithAspect(a.Func(Trace)))
`)
	planSample(t, cfg, header+`func (Generic[P]) Process(context.Context, P) error { return nil }
var _ = a.Weave(Generic[int].Process, a.WithAnnotation(MetaOnly{}))
`)
	badSource(t, cfg, header+`func (Generic[P]) Process(context.Context, P) error { return nil }
var _ = a.Weave(Generic[a.Point].Process, a.WithAspect(a.Func(Trace)))
`, "Aspect.Process")

	// Target package without a direct import of aop, using //hyperf:annotation from an imported package.
	dir := t.TempDir()
	testModule(t, dir)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	writeOverlayFile(t, filepath.Join(dir, "policy/policy.go"), `package policy
import ("context"; a "github.com/hyperf/hf/aop")
type Config struct{}
func Trace(_ context.Context, p a.Point) error { return p.Proceed() }
var _ = a.OnAnnotation[Config](a.Func(Trace))
`)
	writeOverlayFile(t, filepath.Join(dir, "app.go"), `package sample
import ("context"; _ "sample/policy")
type Generic[P any] struct{}
//hyperf:annotation policy.Config
func (Generic[P]) Process(context.Context, P) error { return nil }
`)
	if _, err := inspectPlans(dir, nil, "."); err == nil || !strings.Contains(err.Error(), "Aspect.Process") {
		t.Fatalf("expected Aspect.Process error without direct aop import, got %v", err)
	}

	// Package importing neither aop nor context at all, with local metadata-only //hyperf:annotation.
	badSource(t, cfg, `package sample
type MetaOnly struct{}
type Generic[C, P any] struct{}
//hyperf:annotation MetaOnly
func (Generic[C, P]) Process(C, P) error { return nil }
`, "Aspect.Process")

	// Ambiguous composite constraint on declaration-level annotation hits unknownAspect.
	badSource(t, cfg, header+`type Job[C interface{ Done() <-chan Q }, P, Q any] struct{}
//hyperf:annotation Config
func (Job[C, P, Q]) Process(C, P) error { return nil }
`, "cannot determine whether", "aop.Aspect")
}
