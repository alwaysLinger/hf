package aopcompiler

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRuntimeImports(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	dir := t.TempDir()
	testModule(t, dir)
	write := func(file, src string) { t.Helper(); writeOverlayFile(t, filepath.Join(dir, file), src) }
	write("app.go", `package app
import "github.com/hyperf/hf/aop"
type Point = aop.Point
const example = "//hyperf:annotation Tag"
func unrelated(aop interface{Weave()}) {aop.Weave()}
`)
	write("enabled.go", "//go:build active\n\npackage app\n//hyperf:annotation\tTag\nfunc run() {}\n")
	write("white_test.go", `package app
import a "github.com/hyperf/hf/aop"
var _ = a.OnAnnotation[Tag](listener{})
`)
	write("black_test.go", `package app_test
import "github.com/hyperf/hf/aop"
var _ = aop.Require(aop.Weave(run,aop.WithAspect(trace{})))
`)
	check := func(flags []string, tests bool, want ...string) {
		t.Helper()
		o, err := BuildOverlay(dir, flags, []string{"."}, tests)
		if err != nil {
			t.Fatal(err)
		}
		defer o.Close()
		if len(o.Replace) != len(want) {
			t.Fatalf("got %v, want %v", o.Replace, want)
		}
		for _, name := range want {
			path := filepath.Join(dir, name)
			pkg := "app"
			if name == externalTestRuntime {
				pkg = "app_test"
			}
			got, err := os.ReadFile(o.Replace[path])
			if err != nil || string(got) != "package "+pkg+"\nimport _ \""+RuntimePath+"/runtime\"\n" {
				t.Fatalf("%s: %q %v", name, got, err)
			}
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatalf("unexpected project file %s: %v", path, err)
			}
		}
	}
	tags := []string{"-tags=active"}
	check(nil, false)
	check(tags, false, virtualRuntime)
	check(nil, true, internalTestRuntime, externalTestRuntime)
	check(tags, true, virtualRuntime, internalTestRuntime, externalTestRuntime)

	o, err := NewOverlay(dir, tags, "./enabled.go")
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	if !slices.Equal(o.NamedFiles, []string{virtualRuntime}) {
		t.Fatal(o.NamedFiles)
	}

	write(virtualRuntime, "package app\n")
	if o, err := NewOverlay(dir, tags, "."); err == nil || !strings.Contains(err.Error(), virtualRuntime) {
		if o != nil {
			o.Close()
		}
		t.Fatalf("expected virtual file conflict, got %v", err)
	}
}

func TestRuntimeImportsNamedExternalBinding(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	dir := t.TempDir()
	testModule(t, dir)
	write := func(file, src string) { t.Helper(); writeOverlayFile(t, filepath.Join(dir, file), src) }
	write("main.go", "package main\nfunc Add(n int) int { return n + 1 }\n")
	write("local.go", "package main\nimport \"github.com/hyperf/hf/aop\"\nvar _ = aop.Weave(Add, aop.WithAspect(aop.Func(nil)))\n")
	write("main_test.go", "package main\nimport \"testing\"\nfunc TestAdd(*testing.T) {}\n")
	write("ext_test.go", "package main_test\nimport \"testing\"\nfunc TestExt(*testing.T) {}\n")
	write(".hf/aop/sample/bind.go", "//go:build enabled\n\npackage main\n")

	// Inactive build tag leaves explicit files untouched.
	o, err := BuildOverlay(dir, nil, []string{"main.go"}, false)
	if err != nil {
		t.Fatal(err)
	}
	o.Close()
	if len(o.NamedFiles) != 0 || o.NamedBound {
		t.Fatalf("inactive tag selected %v bound=%t", o.NamedFiles, o.NamedBound)
	}

	tags := []string{"-tags=enabled"}
	o, err = BuildOverlay(dir, tags, []string{"./main.go"}, false)
	if err != nil {
		t.Fatal(err)
	}
	o.Close()
	if !o.NamedBound || !slices.Equal(o.NamedFiles, []string{virtualBinding, virtualRuntime}) {
		t.Fatalf("named binding: files=%v bound=%t", o.NamedFiles, o.NamedBound)
	}

	// Explicit file with its own AOP declaration must not collide with the external runtime file.
	o, err = BuildOverlay(dir, tags, []string{"main.go", "local.go"}, false)
	if err != nil {
		t.Fatal(err)
	}
	o.Close()
	if !o.NamedBound || !slices.Equal(o.NamedFiles, []string{virtualBinding, virtualRuntime}) {
		t.Fatalf("local+external binding: files=%v bound=%t", o.NamedFiles, o.NamedBound)
	}

	// Same-package test shares the injected runtime file with the bound package.
	o, err = BuildOverlay(dir, tags, []string{"main.go", "main_test.go"}, true)
	if err != nil {
		t.Fatal(err)
	}
	o.Close()
	if !o.NamedBound || !slices.Equal(o.NamedFiles, []string{virtualBinding, virtualRuntime}) {
		t.Fatalf("same-package test: files=%v bound=%t", o.NamedFiles, o.NamedBound)
	}

	// External test file alone has package main_test and must not receive package main bindings.
	o, err = BuildOverlay(dir, tags, []string{"ext_test.go"}, true)
	if err != nil {
		t.Fatal(err)
	}
	o.Close()
	if o.NamedBound || len(o.NamedFiles) != 0 {
		t.Fatalf("external test alone: files=%v bound=%t", o.NamedFiles, o.NamedBound)
	}

	// Build-ignored script in the same bound directory must not receive the package's external binding.
	write("ignored.go", "//go:build ignore\n\npackage main\nfunc main() {}\n")
	o, err = BuildOverlay(dir, tags, []string{"ignored.go"}, false)
	if err != nil {
		t.Fatal(err)
	}
	o.Close()
	if o.NamedBound || len(o.NamedFiles) != 0 {
		t.Fatalf("ignored script without AOP: files=%v bound=%t", o.NamedFiles, o.NamedBound)
	}

	// Build-ignored script with its own AOP in a bound directory fails explicitly instead of shadowing zz_hf_aop_rt.go.
	write("ignored_aop.go", "//go:build ignore\n\npackage main\nimport \"github.com/hyperf/hf/aop\"\nfunc f() {}\nvar _ = aop.Weave(f, aop.WithAspect(aop.Func(nil)))\n")
	if o, err := BuildOverlay(dir, tags, []string{"ignored_aop.go"}, false); err == nil || !strings.Contains(err.Error(), virtualRuntime) {
		if o != nil {
			o.Close()
		}
		t.Fatalf("expected runtime file conflict, got %v", err)
	}
}
