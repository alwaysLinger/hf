package main

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hyperf/hf/internal/aopcompiler"
)

func TestDevBindingInputs(t *testing.T) {
	t.Setenv("HF_CONFIG_DIR", "")
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	module := filepath.Join(workspace, "app")
	root := filepath.Join(module, "src")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, module, "go.mod", "module example.org/app\n\ngo 1.26.0\n")
	writeTestFile(t, workspace, "go.work", "go 1.26.0\nuse ./app\n")
	for _, work := range []string{"", "off", "auto", filepath.Join(workspace, "go.work")} {
		t.Setenv("GOWORK", work)
		want := []string{module}
		if work != "" && work != "off" {
			want = append(want, workspace)
		}
		if got, err := aopcompiler.BindingRoots(root, applicationWork()); err != nil || !slices.Equal(got, want) {
			t.Fatalf("GOWORK=%q: got %v, %v; want %v", work, got, err, want)
		}
	}

	// Once resolved, polling must not start Go, even on additions or removals.
	t.Setenv("PATH", "")
	scan := func() map[string][32]byte {
		t.Helper()
		files, err := devInputs(root, module, workspace)
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	write := func(dir, body string) string {
		t.Helper()
		path := filepath.Join(dir, ".hf/aop/example.org/lib")
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, path, "bind.go", body)
		return filepath.Join(path, "bind.go")
	}
	before := scan()
	write(module, "module")
	if maps.Equal(before, scan()) {
		t.Fatal("missed module binding creation")
	}
	before = scan()
	path := write(workspace, "a")
	first := scan()
	if maps.Equal(before, first) {
		t.Fatal("missed binding creation")
	}
	write(workspace, "b")
	if maps.Equal(first, scan()) {
		t.Fatal("missed same-size binding edit")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(before, scan()) {
		t.Fatal("missed binding removal")
	}
}

// The same application can run on its own or with an explicitly selected
// workspace. Both roots contain valid but different AOP bindings.
func TestDevWorkspaceCLI(t *testing.T) {
	if testing.Short() {
		t.Skip("requires child Go builds")
	}
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOPROXY", "off")
	dir := t.TempDir()
	app, lib, hf := filepath.Join(dir, "app"), filepath.Join(dir, "lib"), filepath.Join(dir, "hf.exe")
	runCmd(t, "../..", "go", "build", "-o", hf, "./cmd/hf")
	runCmd(t, dir, hf, "new", "--preset", "minimal", app, "example.org/app")
	if err := os.Mkdir(lib, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, lib, "go.mod", "module example.org/lib\n\ngo 1.26.0\n")
	writeTestFile(t, lib, "lib.go", "package lib\nfunc Value() int {return 0}\n")
	runCmd(t, app, "go", "mod", "edit", "-require=example.org/lib@v0.0.0", "-replace=example.org/lib=../lib")
	writeTestFile(t, app, "main.go", `package main
import "example.org/lib"
func main() {println(lib.Value())}
`)
	runCmd(t, app, hf, "generate", ".")
	runCmd(t, dir, "go", "work", "init", "./app", "./lib")
	for root, value := range map[string]string{app: "1", dir: "2"} {
		path := filepath.Join(root, ".hf/aop/example.org/lib")
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, path, "bind.go", `package lib
import ("context";"github.com/hyperf/hf/aop")
func override(_ context.Context,p aop.Point)error{aop.SetValue(p,`+value+`);return nil}
var _=aop.Require(aop.Weave(Value,aop.WithAspect(aop.Func(override))))
`)
	}
	t.Setenv("GOWORK", "")
	if got := strings.TrimSpace(runCmd(t, app, hf, "run", "probe")); got != "1" {
		t.Fatalf("default run used %q, want module binding", got)
	}
	t.Setenv("GOWORK", filepath.Join(dir, "go.work"))
	for _, args := range [][]string{{"aop", "check", "--strict"}, {"go", "build", "."}, {"build"}, {"test", "."}, {"serve"}} {
		runCmdFail(t, app, hf, "conflicting .hf/aop bindings", args...)
	}
	if err := os.Remove(filepath.Join(app, ".hf/aop/example.org/lib/bind.go")); err != nil {
		t.Fatal(err)
	}
	if got := runCmd(t, app, hf, "aop", "check", "--strict", "--json"); !strings.Contains(got, `"required":true`) {
		t.Fatalf("missing workspace binding: %s", got)
	}
	if got := strings.TrimSpace(runCmd(t, app, hf, "serve")); got != "2" {
		t.Fatalf("explicit workspace used %q, want workspace binding", got)
	}
}
