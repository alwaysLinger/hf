//go:build go1.27

package aopcompiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestInvalidGenericMethods(t *testing.T) {
	cfg := importConfig(t)
	const src = `package sample
import ("context"; a "github.com/hyperf/hf/aop")
type Box[T any] struct{}
type Outer struct{ Box[int] }
func (*Box[T]) Read[V any](key T, value V) V { return value }
func Trace(_ context.Context, p a.Point) error {
	_ = a.Arg[string](p, "value")
	return p.Proceed()
}
var _ = a.Weave(`
	for _, tc := range []struct{ expr, want string }{
		{"new(Box[int]).Read[string]", "method expression"},
		{"(*Outer).Read[string]", "promoted method"},
		{"(*Box[int]).Read[int]", `parameter "value" has type int`},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			badSource(t, cfg, src+tc.expr+", a.WithAspect(a.Func(Trace)))", tc.want)
		})
	}
}

// Moving the method to a generated file must not enable Go 1.27 syntax
// for an untagged source file in a go 1.26 module.
func TestMethodLanguageVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "untagged.go")
	const src = `package sample
import ("context"; a "github.com/hyperf/hf/aop")
type C struct{}
func (C) Run[T any](v T) T { return v }
func Trace(_ context.Context, p a.Point) error { return p.Proceed() }
var _ = a.Weave(C.Run[int], a.WithAspect(a.Func(Trace)))
`
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := importConfig(t)
	root := moduleRoot(t, path)
	for _, flags := range []string{"-lang=go1.26", "--lang=go1.26", "-lang=go1.27 --lang go1.26"} {
		args := append(strings.Fields(flags), "-importcfg", cfg, path)
		err := Compile("sample", root, args, func([]string) error {
			t.Fatalf("%s: unexpected weaving of an untagged generic method", flags)
			return nil
		})
		if err == nil || !strings.Contains(err.Error(), "go1.27") || !strings.Contains(err.Error(), "untagged.go:") {
			t.Fatalf("%s: missing language version diagnostic: %v", flags, err)
		}
	}
}

// The method file imports packages named like both receiver constraints.
// Only references to the imports may change, not the field named any.
func TestReceiverConstraintImportShadow(t *testing.T) {
	dir := t.TempDir()
	decl := filepath.Join(dir, "box.go")
	method := filepath.Join(dir, "method.go")
	if err := os.WriteFile(decl, []byte("package sample\ntype Box[T any, U ~int] struct{ any T }"), 0600); err != nil {
		t.Fatal(err)
	}
	const src = `package sample
import (any "context"; int "github.com/hyperf/hf/aop")
func (b Box[T, U]) Run[V comparable](_ any.Context, key V) T { return b.any }
func Trace(_ any.Context, p int.Point) error { return p.Proceed() }
var _ = int.Weave(int.Match("Box.Run"), int.WithAspect(int.Func(Trace)))
`
	if err := os.WriteFile(method, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"-importcfg", compilerConfig(t), "-o", filepath.Join(dir, "sample.a"), decl, method}
	err := Compile("sample", moduleRoot(t, decl), args, func(args []string) error {
		if slices.Contains(args, method) {
			t.Fatal("method file was not rewritten")
		}
		cmd := exec.CommandContext(t.Context(), "go", append([]string{"tool", "compile"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A Go 1.27 generic method cannot implement aop.Aspect, so a business method
// named Process with its own type parameters remains weaveable.
func TestGenericMethodNamedProcess(t *testing.T) {
	cfg := importConfig(t)
	planSample(t, cfg, `package sample
import ("context"; a "github.com/hyperf/hf/aop")
type Config struct{}
func Trace(_ context.Context, p a.Point) error { return p.Proceed() }
var _ = a.OnAnnotation[Config](a.Func(Trace))
type Service struct{}
//hyperf:annotation Config
func (Service) Process[P any](_ context.Context, v P) error { return nil }
`)
	planSample(t, cfg, `package sample
import ("context"; a "github.com/hyperf/hf/aop")
func Trace(_ context.Context, p a.Point) error { return p.Proceed() }
func Trace2(_ context.Context, p a.Point) error { return p.Proceed() }
type Service struct{}
func (Service) Process[P any](_ context.Context, v P) error { return nil }
var _ = a.Weave(a.Match("Service.Process"), a.WithAspect(a.Func(Trace)))
var _ = a.Weave(Service.Process[int], a.WithAspect(a.Func(Trace2)))
`)
}
