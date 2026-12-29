package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAOPWorkspaceScope(t *testing.T) {
	if testing.Short() {
		t.Skip("requires child Go builds")
	}
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "hf.exe")
	runCmd(t, root, "go", "build", "-o", bin, "./src/cmd/hf")

	t.Run("workspace", func(t *testing.T) {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		app, lib := filepath.Join(dir, "app"), filepath.Join(dir, "shared lib")
		runCmd(t, dir, bin, "new", "--preset", "minimal", app, "example.org/app")
		if err := os.Mkdir(lib, 0755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, lib, "go.mod", "module example.org/lib\ngo 1.26.0\n")
		writeTestFile(t, lib, "lib.go", `package lib
func Inc(n *int) { *n++ }
//hyperf:before Inc
func F(n int) int { return n }
`)
		writeTestFile(t, lib, "lib_test.go", `package lib_test
import ("testing"; "example.org/lib")
func TestF(t *testing.T) { if n := lib.F(1); n != 2 { t.Fatal(n) } }
`)
		writeTestFile(t, app, "main.go", `package main
import "example.org/lib"
func main() { println("woven", lib.F(1)) }
`)
		selectLib := func(name string) {
			t.Helper()
			writeTestFile(t, dir, "go.work", fmt.Sprintf("go 1.26.0\nuse (\n./app\n%q\n)\n", "./"+name))
		}
		selectLib("shared lib")
		t.Setenv("GOWORK", filepath.Join(dir, "go.work"))
		runCmd(t, app, bin, "generate", ".")
		assertWoven := func(out string) {
			t.Helper()
			if strings.TrimSpace(out) != "woven 2" {
				t.Errorf("expected workspace advice to run once, got %q", out)
			}
		}
		assertWoven(runCmd(t, app, bin, "go", "run", "."))
		assertWoven(runCmd(t, app, bin, "run", "probe"))
		runCmd(t, app, bin, "build", ".")
		assertWoven(runCmd(t, app, filepath.Join(app, "dist", "app")))
		runCmd(t, app, bin, "go", "test", "-count=1", "example.org/lib")
		runCmd(t, dir, bin, "go", "test", "-count=1", "example.org/lib")

		// Running a file has no module import path. A nested go.mod must
		// invalidate the previous woven result for this same source.
		probe := filepath.Join(lib, "probe")
		if err := os.Mkdir(probe, 0755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, probe, "main.go", `package main
func Inc(n *int) { *n++ }
//hyperf:before Inc
func F(n int) int { return n }
func main() { println("woven", F(1)) }
`)
		file := filepath.Join(probe, "main.go")
		assertWoven(runCmd(t, app, bin, "go", "run", file))
		other := filepath.Join(dir, "other")
		if err := os.Mkdir(other, 0755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, other, "go.mod", "module example.org/lib\ngo 1.26.0\n")
		selectLib("other")
		if got := strings.TrimSpace(runCmd(t, app, bin, "go", "run", file)); got != "woven 1" {
			t.Errorf("unexpected advice from an inactive copy of the same module: %s", got)
		}
		selectLib("shared lib")
		writeTestFile(t, probe, "go.mod", "module example.org/lib/probe\ngo 1.26.0\n")
		if got := strings.TrimSpace(runCmd(t, app, bin, "go", "run", file)); got != "woven 1" {
			t.Fatalf("unexpected advice across an unlisted module boundary: %s", got)
		}
	})

	for _, external := range []bool{false, true} {
		t.Run(fmt.Sprintf("facade/external=%t", external), func(t *testing.T) {
			app := t.TempDir()
			mod := fmt.Sprintf("module example.org/app\ngo 1.26.0\nrequire github.com/hyperf/hf v0.0.0\nreplace github.com/hyperf/hf => %q\n", filepath.ToSlash(root))
			policy := filepath.Join(app, "policy")
			if err := os.MkdirAll(filepath.Join(policy, "facade"), 0755); err != nil {
				t.Fatal(err)
			}
			if external {
				mod += "require example.org/app/policy v0.0.0\nreplace example.org/app/policy => ./policy\n"
				writeTestFile(t, policy, "go.mod", "module example.org/app/policy\ngo 1.26.0\nrequire github.com/hyperf/hf v0.0.0\n")
			}
			writeTestFile(t, app, "go.mod", mod)
			writeTestFile(t, app, "main.go", `package main
import ("example.org/app/policy"; a "github.com/hyperf/hf/src/aop")
func Run() {}
var _ = a.Bind(Run, a.Around(policy.Wrap).With("x", 1))
func main() { Run() }
`)
			writeTestFile(t, policy, "facade/point.go", `package facade
import "github.com/hyperf/hf/src/aop"
type Invocation = aop.Point
`)
			const src = `package policy
import "example.org/app/policy/facade"
func Wrap(p facade.Invocation, x int) { if false { _ = x }; _ = p.Proceed() }
`
			writeTestFile(t, policy, "policy.go", src)
			runCmd(t, app, bin, "go", "build", ".")
			// Change only a statement that is absent from Go's export data.
			writeTestFile(t, policy, "policy.go", strings.Replace(src, "_ = x", "_ = p", 1))
			runCmdFail(t, app, bin, "use Point directly", "go", "build", ".")
		})
	}

	t.Run("external annotation", func(t *testing.T) {
		app, policy := t.TempDir(), t.TempDir()
		writeTestFile(t, app, "go.mod", fmt.Sprintf(`module example.org/app
go 1.26.0
require github.com/hyperf/hf v0.0.0
replace github.com/hyperf/hf => %q
require example.org/policy v0.0.0
replace example.org/policy => %q
`, filepath.ToSlash(root), filepath.ToSlash(policy)))
		writeTestFile(t, policy, "go.mod", "module example.org/policy\ngo 1.26.0\nrequire github.com/hyperf/hf v0.0.0\n")
		writeTestFile(t, app, "main.go", `package main
import ("example.org/policy"; a "github.com/hyperf/hf/src/aop")
func Run() { println("r") }
var _ = a.Bind(Run, policy.Spec.With(policy.Role{}))
func main() { Run() }
`)
		const src = `package policy
import a "github.com/hyperf/hf/src/aop"
type Role struct{}
func First(r Role) { print("1") }
func Other(r Role) { print("2") }
var Spec = a.Annotate[Role](a.Before(First, 15), a.Before(Other, 10))
`
		check := func(source, want string) {
			t.Helper()
			writeTestFile(t, policy, "policy.go", source)
			if got := strings.TrimSpace(runCmd(t, app, bin, "go", "run", ".")); got != want {
				t.Errorf("advice order = %q, want %q", got, want)
			}
		}
		check(src, "12r")
		// The annotation priority changes without changing the exported API.
		reordered := strings.Replace(src, "Other, 10", "Other, 20", 1)
		check(reordered, "21r")
		out := runCmd(t, app, bin, "aop", "explain", ".", "Run")
		if other := strings.Index(out, "policy.Other"); other < 0 || other >= strings.Index(out, "policy.First") {
			t.Errorf("unexpected advice order in explain:\n%s", out)
		}
		// An exported annotation can refer to a private function in its own package.
		check(strings.ReplaceAll(reordered, "First", "first"), "21r")
		// Only the file declaring a generic spec opts in to the recent
		// language level. Its private advice bridge needs the same support.
		writeTestFile(t, policy, "go.mod", "module example.org/policy\ngo 1.17\nrequire github.com/hyperf/hf v0.0.0\n")
		check(`//go:build go1.26

package policy
import a "github.com/hyperf/hf/src/aop"
type Role struct{}
func audit(p a.Point, role a.Lazy[Role]) {
    if _,ok:=a.Annotation[Role](p); !ok {panic("missing role")}
    _ = role.Get()
    print("a")
    _ = p.Proceed()
}
var Spec = a.Annotate[Role](a.Around(audit))
`, "ar")

	})

	t.Run("trimpath file ownership", func(t *testing.T) {
		dir := t.TempDir()
		app := filepath.Join(dir, "app")
		const src = `package main
func Inc(n *int) { *n++ }
//hyperf:before Inc
func F(n int) int { return n }
func main() { println(F(1)) }
`
		for _, pkg := range []string{filepath.Join(app, "sub"), filepath.Join(dir, "ext")} {
			if err := os.MkdirAll(pkg, 0755); err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, pkg, "main.go", src)
		}
		writeTestFile(t, app, "go.mod", "module example.org/app\ngo 1.26.0\n")
		// Same basename and bytes, but only the first file belongs to the module.
		for _, tc := range []struct{ file, want string }{{"sub/main.go", "2"}, {"../ext/main.go", "1"}} {
			for _, args := range [][]string{{"go", "run", "-trimpath", tc.file}, {"go", "run", "-trimpath", "--", tc.file}} {
				if got := strings.TrimSpace(runCmd(t, app, bin, args...)); got != tc.want {
					t.Errorf("%v returned %q, want %q", args, got, tc.want)
				}
			}
		}
	})
}
