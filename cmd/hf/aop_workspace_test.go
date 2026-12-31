package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Required module-local overlays must survive both ambient and explicit
// go.work discovery, including the artifact actually shipped by hf build.
func TestAOPWorkspaceKeepsRequiredModuleBinding(t *testing.T) {
	_, bin := buildAOPCLI(t, "hf")
	dir := t.TempDir()
	app := filepath.Join(dir, "app")
	runCmd(t, dir, bin, "new", "--preset", "minimal", app, "example.org/app")
	writeTestFile(t, app, "main.go", `package main
func Read(n int) int { return n }
func main(){ println(Read(2)) }
`)
	writeTestFile(t, app, "main_test.go", `package main
import "testing"
func TestRequired(t *testing.T) { if n:=Read(2); n!=4 { t.Fatalf("Read(2) = %d, want 4", n) } }
`)
	bind := filepath.Join(app, ".hf/aop/example.org/app")
	if err := os.MkdirAll(bind, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, bind, "bind.go", `package main
import ("context"; "github.com/hyperf/hf/aop")
func double(_ context.Context, p aop.Point) error {
	aop.SetArg(p, "n", 2*aop.Arg[int](p, "n"))
	return p.Proceed()
}
var _ = aop.Require(aop.Weave(Read, aop.WithAspect(aop.Func(double))))
`)
	runCmd(t, app, bin, "generate", ".")
	writeTestFile(t, dir, "go.work", "go 1.26.0\nuse ./app\n")
	for _, work := range []string{"", filepath.Join(dir, "go.work")} {
		t.Setenv("GOWORK", work)
		if got := runCmd(t, app, bin, "aop", "check", "--strict", "--json"); !strings.Contains(got, `"required":true`) {
			t.Fatalf("GOWORK=%q: missing required binding in %s", work, got)
		}
		runCmd(t, app, bin, "test", "-count=1", ".")
		runCmd(t, app, bin, "build", "--force", ".")
		runCmd(t, app, bin, "go", "build", "-o", "../standalone.exe", ".")
		for _, args := range [][]string{{bin, "run", "probe"}, {"./dist/app"}, {"../standalone.exe"}} {
			if got := strings.TrimSpace(runCmd(t, app, args[0], args[1:]...)); got != "4" {
				t.Fatalf("GOWORK=%q: %v returned %q; missing required binding", work, args, got)
			}
		}
	}
}
