package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A re-exported aspect (struct embedding without importing aop directly)
// must propagate stamp invalidation from the base implementation to consumers.
func TestAOPReexportedAspectStamp(t *testing.T) {
	repo, hf := buildAOPCLI(t, "hf")
	dir := t.TempDir()
	writeTestFile(t, dir, "go.mod", fmt.Sprintf(`module example.org/app
go 1.26.0
require github.com/hyperf/hf v0.0.0
replace github.com/hyperf/hf => %q
`, filepath.ToSlash(repo)))
	for _, sub := range []string{"base", "mid"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0755); err != nil {
			t.Fatal(err)
		}
	}
	const baseSrc = `package base
import ("context"; a "github.com/hyperf/hf/aop")
type Aspect struct{}
func (Aspect) Process(_ context.Context, p a.Point) error {
	_ = a.Arg[int](p, "n")
	return p.Proceed()
}
`
	writeTestFile(t, dir, "base/base.go", baseSrc)
	writeTestFile(t, dir, "mid/mid.go", `package mid
import "example.org/app/base"
type Policy struct{ base.Aspect }
`)
	writeTestFile(t, dir, "main.go", `package main
import (
	"example.org/app/mid"
	a "github.com/hyperf/hf/aop"
)
func Read(n int) int { return n }
var _ = a.Require(a.Weave(Read, a.WithAspect(mid.Policy{})))
func main() { println(Read(2)) }
`)
	if got := strings.TrimSpace(runCmd(t, dir, hf, "go", "run", ".")); got != "2" {
		t.Fatalf("initial run = %q, want 2", got)
	}
	writeTestFile(t, dir, "base/base.go", strings.Replace(baseSrc, `_ = a.Arg[int](p, "n")`, `a.SetArg(p, "n", a.Arg[int](p, "n")*3)`, 1))
	if got := strings.TrimSpace(runCmd(t, dir, hf, "go", "run", ".")); got != "6" {
		t.Fatalf("rebuilt run after base edit = %q, want 6", got)
	}
}

// Verify -coverpkg across unrelated packages, external-test cycle-breaker
// helpers, symlinked CWD, and codegen shadowing edge cases end-to-end.
func TestAOPCoverPkgCycleBreakerSymlinkAndShadowing(t *testing.T) {
	repo, hf := buildAOPCLI(t, "hf")
	dir := t.TempDir()
	writeTestFile(t, dir, "go.mod", fmt.Sprintf(`module example.org/app
go 1.26.0
require github.com/hyperf/hf v0.0.0
replace github.com/hyperf/hf => %q
`, filepath.ToSlash(repo)))
	for _, sub := range []string{"pkga", "pkgb", "advice", "testutil", "alias", "typed"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0755); err != nil {
			t.Fatal(err)
		}
	}

	writeTestFile(t, dir, "advice/advice.go", `package advice
import ("context"; a "github.com/hyperf/hf/aop")
func Double(_ context.Context, p a.Point) error {
	a.SetArg(p, "n", 2*a.Arg[int](p, "n"))
	return p.Proceed()
}
`)
	writeTestFile(t, dir, "pkgb/pkgb.go", `package pkgb
import (
	"example.org/app/advice"
	a "github.com/hyperf/hf/aop"
)
func Value(n int) int { return n }
var _ = a.Require(a.Weave(Value, a.WithAspect(a.Func(advice.Double))))
`)
	writeTestFile(t, dir, "pkgb/pkgb_test.go", `package pkgb
import "testing"
func TestValue(t *testing.T) {
	if got := Value(3); got != 6 {
		t.Fatalf("Value(3) = %d, want 6", got)
	}
}
`)
	writeTestFile(t, dir, "pkga/pkga.go", `package pkga
func Base(n int) int { return n }
`)
	writeTestFile(t, dir, "testutil/util.go", `package testutil
import (
	"context"
	"example.org/app/pkga"
	a "github.com/hyperf/hf/aop"
)
func Wrap(n int) int { return pkga.Base(n) }
func inc(_ context.Context, p a.Point) error {
	a.SetArg(p, "n", a.Arg[int](p, "n")+1)
	return p.Proceed()
}
var _ = a.Require(a.Weave(Wrap, a.WithAspect(a.Func(inc))))
`)
	writeTestFile(t, dir, "testutil/util_test.go", `package testutil_test
import (
	"context"
	"testing"
	a "github.com/hyperf/hf/aop"
)
func local() int { return 1 }
func bump(_ context.Context, p a.Point) error {
	if err := p.Proceed(); err != nil {
		return err
	}
	a.SetValue(p, 2)
	return nil
}
var _ = a.Weave(local, a.WithAspect(a.Func(bump)))
func TestCycleBreakerOwnTests(t *testing.T) {
	if got := local(); got != 2 {
		t.Fatalf("local() = %d, want 2", got)
	}
}
`)
	writeTestFile(t, dir, "pkga/pkga_test.go", `package pkga_test
import (
	"example.org/app/testutil"
	"testing"
)
func TestCycleBreaker(t *testing.T) {
	if got := testutil.Wrap(5); got != 6 {
		t.Fatalf("Wrap(5) = %d, want 6", got)
	}
}
`)

	// Typed blank Require (whose type references an otherwise-unused import)
	// and running hf go test from a symlinked module directory.
	writeTestFile(t, dir, "alias/alias.go", `package alias
type Token = struct{}
`)
	writeTestFile(t, dir, "typed/typed.go", `package typed
import (
	"context"
	"example.org/app/alias"
	a "github.com/hyperf/hf/aop"
)
func Compute() int { return 10 }
type addAspect struct{ delta int }
func (x *addAspect) Process(_ context.Context, p a.Point) error {
	if err := p.Proceed(); err != nil {
		return err
	}
	if v, ok := a.Result[int](p); ok {
		a.SetValue(p, v+x.delta)
	}
	return nil
}
var _ alias.Token = a.Require(
	a.Weave(Compute, a.WithAspect(&addAspect{delta: 5})),
)
`)
	writeTestFile(t, dir, "typed/typed_test.go", `package typed
import "testing"
func TestTypedRequire(t *testing.T) {
	if got := Compute(); got != 15 {
		t.Fatalf("Compute = %d, want 15", got)
	}
}
`)

	// Coverage spans the union of both test graphs. Only pkgb imports advice.
	out := runCmd(t, dir, hf, "go", "test", "-count=1", "-coverpkg=./...", "./pkga", "./pkgb")
	if !strings.Contains(out, "example.org/app/pkgb") || !strings.Contains(out, "coverage:") {
		t.Fatalf("missing coverage for selected packages: %s", out)
	}

	// Multi-package test keeps both cycle-breaker production and test overlays.
	runCmd(t, dir, hf, "go", "test", "-count=1", "./...")

	// Running hf go test from a symlinked module directory must still weave AOP.
	link := filepath.Join(t.TempDir(), "app-link")
	if err := os.Symlink(dir, link); err == nil {
		runCmd(t, filepath.Join(link, "typed"), hf, "go", "test", "-count=1", ".")
	}
}

// -coverpkg filters the selected tests' dependencies. Loading unrelated
// packages with -mod=mod could write their requirements to the application.
func TestAOPCoverPackageSelection(t *testing.T) {
	_, hf := buildAOPCLI(t, "hf")
	dir := t.TempDir()
	for _, sub := range []string{"tested", "untested", "auxiliary"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0755); err != nil {
			t.Fatal(err)
		}
	}
	const mod = `module example.org/app

go 1.26.0

replace example.org/auxiliary => ./auxiliary
`
	writeTestFile(t, dir, "go.mod", mod)
	writeTestFile(t, dir, "auxiliary/go.mod", "module example.org/auxiliary\ngo 1.26.0\n")
	writeTestFile(t, dir, "auxiliary/aux.go", "package auxiliary\n")
	writeTestFile(t, dir, "untested/lib.go", "package untested\nimport _ \"example.org/auxiliary\"\n")
	writeTestFile(t, dir, "tested/lib.go", "package tested\nfunc Read() int { return 1 }\n")
	writeTestFile(t, dir, "tested/lib_test.go", `package tested
import "testing"
func TestRead(t *testing.T) { if Read() != 1 { t.Fail() } }
`)
	runCmd(t, dir, hf, "go", "test", "-count=1", "-mod=mod", "-coverpkg=./...", "./tested")
	if got, err := os.ReadFile(filepath.Join(dir, "go.mod")); err != nil || string(got) != mod {
		t.Fatalf("coverage changed go.mod: %s, %v", got, err)
	}
	writeTestFile(t, dir, "untested/lib.go", "package untested\nimport _ \"github.com/hyperf/hf/aop\"\nfunc WIP(\n")
	runCmd(t, dir, hf, "go", "test", "-count=1", "-coverpkg", "./...", "./tested")
}

// Explicit files and a package they import can have the same directory but
// different sources. Each build must inject its own runtime import as needed.
func TestAOPNamedRuntimeImport(t *testing.T) {
	repo, hf := buildAOPCLI(t, "hf")
	dir := t.TempDir()
	writeTestFile(t, dir, "go.mod", fmt.Sprintf(`module example.org/app
go 1.26.0
require github.com/hyperf/hf v0.0.0
replace github.com/hyperf/hf => %q
`, filepath.ToSlash(repo)))
	writeTestFile(t, dir, "app.go", "package app\nfunc Compute(n int) int { return n }\n")
	const aspect = `func inc(_ context.Context, p a.Point) error {
	a.SetArg(p, "n", a.Arg[int](p, "n")+1)
	return p.Proceed()
}
`
	check := func(pkg string, want int) {
		t.Helper()
		writeTestFile(t, dir, "direct.go", fmt.Sprintf(`//go:build ignore

package %s
import ("context"; m "example.org/app"; a "github.com/hyperf/hf/aop")
func wrap(n int) int { return m.Compute(n) }
`+aspect+`var _ = a.Require(a.Weave(wrap, a.WithAspect(a.Func(inc))))
`, pkg))
		writeTestFile(t, dir, "direct_test.go", fmt.Sprintf(`//go:build ignore

package %s
import "testing"
func TestWrap(t *testing.T) { if n := wrap(2); n != %d { t.Fatal(n) } }
`, pkg, want))
		runCmd(t, dir, hf, "go", "test", "-count=1", "direct.go", "direct_test.go")
	}
	check("app", 3)
	check("main", 3)
	writeTestFile(t, dir, "extra.go", `package app
import ("context"; a "github.com/hyperf/hf/aop")
`+aspect+`var _ = a.Require(a.Weave(Compute, a.WithAspect(a.Func(inc))))
`)
	check("app", 4)
	check("main", 4)

	// An import from the explicit test only puts the ordinary package
	// after command-line-arguments in the package list.
	writeTestFile(t, dir, "direct.go", `//go:build ignore

package main
import ("context"; a "github.com/hyperf/hf/aop")
func wrap(n int) int { return n }
`+aspect+`var _ = a.Require(a.Weave(wrap, a.WithAspect(a.Func(inc))))
`)
	writeTestFile(t, dir, "direct_test.go", `//go:build ignore

package main
import ("testing"; m "example.org/app")
func TestWrap(t *testing.T) { if n := wrap(m.Compute(2)); n != 4 { t.Fatal(n) } }
`)
	runCmd(t, dir, hf, "go", "test", "-count=1", "direct.go", "direct_test.go")
}
