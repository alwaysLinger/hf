package aop

import (
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestContextAsNamedArgument(t *testing.T) {
	runWoven(t, `package main
import ("context"; a "github.com/hyperf/hf/src/aop")

type Ctx = context.Context
type policy struct{}
var root = context.Background()
var updated = context.TODO()
var once, cancel = context.WithCancel(root)
var downstream, stop = context.WithCancel(updated)
var calls int

func (policy) Around(ctx Ctx, p a.Point) error {
	if v, ok := a.Arg[Ctx](p, "request"); !ok || v != root { panic("entry") }
	if err := a.SetArg(p, "request", updated); err != nil { return err }
	if err := a.SetArg(p, "other", root); err != nil { return err }
	if err := p.ProceedContext(once); err != nil { return err }
	if v, ok := a.Arg[Ctx](p, "request"); !ok || v != updated || ctx != root { panic("default lost") }
	if a.SetArg(p, "request", root) != a.ErrStarted { panic("late write") }
	if err := p.Proceed(); err != nil { return err }
	if v, ok := a.Arg[Ctx](p, "request"); !ok || v != updated { panic("inner write escaped") }
	return nil
}
func before(ctx Ctx, p a.BeforePoint) {
	want := updated
	if calls == 0 { want = once }
	if v, ok := a.Arg[Ctx](p, "request"); !ok || v != want || ctx != want { panic("wrong attempt") }
	if err := a.SetArg(p, "request", root); err != nil { panic(err) }
}
func inner(ctx Ctx, p a.Point) error {
	if ctx != root { panic("Before did not update context") }
	if err := a.SetArg(p, "request", downstream); err != nil { return err }
	return p.Proceed()
}
func after(ctx Ctx, p a.AfterPoint) {
	if v, ok := a.Arg[Ctx](p, "request"); !ok || v != downstream || ctx != downstream { panic("exit") }
}
func run(request, other Ctx) error {
	if request != downstream || other != root { panic("wrong argument") }
	calls++
	return nil
}
var _ = a.Require(a.Bind(run, a.Use(policy{}), a.Before(before), a.Around(inner), a.After(after)))
func main() {
	defer cancel()
	defer stop()
	if err := run(root, once); err != nil || calls != 2 { panic("retry") }
}
`)
}

func TestContextWithOlderRuntime(t *testing.T) {
	u := unit{pkg: types.NewPackage("sample", "sample")}
	u.pkg.SetImports([]*types.Package{types.NewPackage(RuntimePath, "aop")})
	for _, h := range []hook{{writesContext: true}, {replacesContext: true}} {
		if err := u.requireRuntime(&h); err != nil {
			t.Fatal(err)
		}
	}
	err := u.requireRuntime(&hook{writesContext: true, replacesContext: true})
	if err == nil || !strings.Contains(err.Error(), "requires a newer") {
		t.Fatalf("expected runtime upgrade diagnostic, got %v", err)
	}
}

func TestContextRequiresRealParameterName(t *testing.T) {
	cfg := importConfig(t)
	for _, params := range []string{"", "c context.Context", "_ context.Context"} {
		badSource(t, cfg, `package sample
import ("context"; a "github.com/hyperf/hf/src/aop")
func run(`+params+`) {}
func before(ctx context.Context, p a.BeforePoint) { a.SetArg(p, "ctx", ctx) }
var _ = a.Bind(run, a.Before(before))
`, `missing parameter "ctx"`)
	}
}

func TestPointContextWithoutTargetContext(t *testing.T) {
	runWoven(t, `package main
import (
	"context"
	a "github.com/hyperf/hf/src/aop"
)

var child, cancel = context.WithCancel(context.Background())
var want context.Context
var calls, exits int

func retry(ctx context.Context, p a.Point) {
	if ctx != context.Background() { panic("missing background") }
	want = child
	p.ProceedContext(child)
	want = ctx
	p.Proceed()
}
func before(ctx context.Context, p a.BeforePoint) {
	if ctx != want { panic("wrong before context") }
	n, ok := a.Arg[int](p, "n")
	if !ok || n != 3 { panic("first business argument leaked across attempts") }
	a.SetArg(p, "n", n+1)
}
func inner(ctx context.Context, p a.Point) {
	if ctx != want { panic("wrong around context") }
	p.Proceed()
}
func after(ctx context.Context, p a.AfterPoint) {
	if ctx != want { panic("wrong after context") }
	exits++
}
func read(n int) int {
	calls++
	return n
}
var _ = a.Require(a.Bind(read, a.Around(retry), a.Before(before), a.Around(inner), a.After(after)))

func main() {
	defer cancel()
	if read(3) != 4 || calls != 2 || exits != 2 { panic("attempts") }
}
`)
}

func TestPointContextMixedTargets(t *testing.T) {
	runWoven(t, `package main
import (
	"context"
	a "github.com/hyperf/hf/src/aop"
)

var child, cancel = context.WithCancel(context.Background())
var calls int

func replace(p a.Point) error { return p.ProceedContext(child) }
func observe(ctx context.Context, p a.BeforePoint) {
	if ctx != child { panic("lost child") }
}
func runEmpty() error { calls++; return nil }
func runRequest(ctx context.Context) error {
	if ctx != child { panic("original context") }
	calls++
	return nil
}
func value[T any](data T) error {
	if any(data) != context.Background() { panic("overwrote business argument") }
	calls++
	return nil
}
var _ = a.Require(a.Bind(a.Match("run*"), a.Around(replace), a.Before(observe)))
var _ = a.Require(a.Bind(value[context.Context], a.Around(replace), a.Before(observe)))
func main() {
	defer cancel()
	ctx := context.Background()
	if runEmpty() != nil || runRequest(ctx) != nil || value(ctx) != nil || calls != 3 { panic("mixed calls") }
}
`)
}

// The go command gives compile only the target package's direct imports.
// A foreign Point hook must not force the target to import context itself.
func TestPointContextFromImportedAdvice(t *testing.T) {
	dir := bindingModule(t, "hook.go", `package hooks
import (
	"context"
	a "github.com/hyperf/hf/src/aop"
)
func Trace(ctx context.Context, p a.Point) { p.ProceedContext(ctx) }
`)
	t.Chdir(dir)
	if err := os.Mkdir("target", 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "target", "target.go")
	if err := os.WriteFile(src, []byte(`package target
import (
	"sample"
	a "github.com/hyperf/hf/src/aop"
)
func Run() {}
var _ = a.Bind(Run, a.Around(hooks.Trace))
`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := exec.CommandContext(t.Context(), "go", "list", "-export", "-f", "packagefile {{.ImportPath}}={{.Export}}", "sample", RuntimePath).Output()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("importcfg", cfg, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"-p", "sample/target", "-importcfg", "importcfg", src}
	if err := Compile("sample/target", dir, args, func(args []string) error {
		cmd := exec.CommandContext(t.Context(), "go", append([]string{"tool", "compile"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("compile target: %v\n%s", err, out)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
