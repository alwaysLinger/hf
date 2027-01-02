package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAOPCrossBindingLocations(t *testing.T) {
	repo, hf := buildAOPCLI(t, "hf")
	project := func() string {
		t.Helper()
		app := t.TempDir()
		for _, pkg := range []string{"probe", "svc", "cmd"} {
			if err := os.Mkdir(filepath.Join(app, pkg), 0755); err != nil {
				t.Fatal(err)
			}
		}
		writeTestFile(t, app, "go.mod", fmt.Sprintf(`module example.org/app
go 1.26.0
require github.com/hyperf/hf v0.0.0
replace github.com/hyperf/hf => %q
`, filepath.ToSlash(repo)))
		writeTestFile(t, app, "svc/service.go", "package svc\nfunc Run() int { return 1 }\n")
		writeTestFile(t, app, "probe/probe.go", `package probe
import ("context"; a "github.com/hyperf/hf/aop")
type Note struct { X int }
func Trace(_ context.Context, p a.Point) error {
 n, _ := a.Annotation[Note](p)
 a.SetValue(p, n.X)
 return nil
}
`)
		writeTestFile(t, app, "app.go", `package app
import ("example.org/app/probe"; "example.org/app/svc"; a "github.com/hyperf/hf/aop")
var _ = a.Require(a.Weave(svc.Run, a.WithAspect(a.Func(probe.Trace)),
 a.WithAnnotation(func() probe.Note {
  return probe.Note{X: 42}
 })))
func Value() int { return svc.Run() }
`)
		writeTestFile(t, app, "app_test.go", `package app
import "testing"
func TestValue(t *testing.T) { if n:=Value(); n!=42 { t.Fatal(n) } }
`)
		writeTestFile(t, app, "cmd/main.go", `package main
import "example.org/app"
func main(){ println(app.Value()) }
`)
		return app
	}
	t.Run("trimpath", func(t *testing.T) {
		build := func(dir string) []byte {
			t.Helper()
			exe := filepath.Join(t.TempDir(), "app.exe")
			runCmd(t, dir, hf, "go", "build", "-trimpath", "-o", exe, "./cmd")
			if got := strings.TrimSpace(runCmd(t, dir, exe)); got != "42" {
				t.Fatal(got)
			}
			data, err := os.ReadFile(exe)
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
		first, second := project(), project()
		if !bytes.Equal(build(first), build(second)) {
			t.Fatal("woven -trimpath build depends on checkout path")
		}
		explain := runCmd(t, second, hf, "aop", "explain", "-from", ".", "./svc", "Run")
		if !strings.Contains(explain, "app.go:3") || strings.Contains(explain, "hf-aop-overlay-") {
			t.Fatal(explain)
		}
		writeTestFile(t, second, "svc/service.go", "package svc\nfunc Run() string { return \"plain\" }\n")
		runCmdFail(t, second, hf, "app.go:3", "go", "build", "-trimpath", "-o", filepath.Join(second, "invalid"), "./cmd")
	})
}
