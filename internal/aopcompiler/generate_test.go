package aopcompiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGenerateBuildSelection(t *testing.T) {
	dir := t.TempDir()
	testModule(t, dir)
	t.Chdir(dir)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "-tags=feature")
	writeOverlayFile(t, "base.go", "package sample\n")
	suffix := "_" + runtime.GOOS + "_" + runtime.GOARCH + ".go"
	writeOverlayFile(t, "service_ops"+suffix, `//go:build feature && !disabled

package sample

type Store[T any] struct{}
func (*Store[T]) Save(values ...T) error { return nil }
`)
	path, err := Generate(".", "Store.Save", "struct", "", false)
	if err != nil {
		t.Fatal(err)
	}
	path = strings.TrimSpace(path)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "aop_hfAspect_Store_Save_aspect"+suffix {
		t.Fatal(path)
	}
	for _, want := range []string{"//go:build feature && !disabled", "aop.RequireError", `aop.Match("Store.Save")`} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("missing %q:\n%s", want, data)
		}
	}
	if strings.Contains(string(data), "RequireContext") {
		t.Fatal(string(data))
	}
	exact, err := Generate(".", "Store[int].Save", "func", "Typed", true)
	if err != nil || !strings.Contains(exact, "aop.Weave((*Store[int]).Save,") {
		t.Fatalf("%v\n%s", err, exact)
	}
	// Without feature both the original declaration and its binding disappear.
	t.Setenv("GOFLAGS", "")
	if out, err := exec.CommandContext(t.Context(), "go", "build", ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestPlatformSuffix(t *testing.T) {
	dir := t.TempDir()
	for name, want := range map[string]string{
		"linux.go": "", "a_windows.go": "_windows", "a_arm64.go": "_arm64",
		"a_impl_linux_amd64.go": "_linux_amd64", "a_linux_impl.go": "",
		"a.impl_linux.go": "",
	} {
		path := filepath.Join(dir, name)
		writeOverlayFile(t, path, "package sample\n")
		if got, err := platformSuffix(path); err != nil || got != want {
			t.Errorf("platformSuffix(%q) = %q, %v, want %q", name, got, err, want)
		}
	}
}

func TestGenerateConflicts(t *testing.T) {
	dir := t.TempDir()
	testModule(t, dir)
	t.Chdir(dir)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	writeOverlayFile(t, "actions.go", `package sample
func Run(){}
type Trace struct{}
// Force the template to choose safe import aliases.
type aop struct{}
type context struct{}
`)
	writeOverlayFile(t, "actions_test.go", `package sample
import Audit "time"
type Audit2 struct{}
var _ = Audit.Now
`)
	writeOverlayFile(t, "external_test.go", "package sample_test\ntype Audit3 struct{}\n")
	const existing = "package sample\n// user code\n"
	const path = "aop_Trace2_aspect.go"
	writeOverlayFile(t, path, existing)
	for _, dry := range []bool{true, false} {
		if _, err := Generate(".", "Run", "struct", "Audit", dry); err == nil || !strings.Contains(err.Error(), "--name Audit3") {
			t.Fatalf("test name conflict: dry=%t: %v", dry, err)
		}
		_, err := Generate(".", "Run", "struct", "Trace", dry)
		if err == nil || !strings.Contains(err.Error(), "--name Trace3") {
			t.Fatalf("dry=%t: %v", dry, err)
		}
		_, err = Generate(".", "Run", "struct", "Trace2", dry)
		if err == nil || !strings.Contains(err.Error(), "--name Trace22") {
			t.Fatalf("dry=%t: %v", dry, err)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != existing {
		t.Fatalf("file changed: %v\n%s", err, data)
	}
	if _, err := Generate(".", "Run", "struct", "Trace3", false); err != nil {
		t.Fatal(err)
	}
}

func TestGenerateInternalTestImports(t *testing.T) {
	dir := t.TempDir()
	testModule(t, dir)
	t.Chdir(dir)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	writeOverlayFile(t, "run.go", `package sample
type Token struct{}
func Run[T any]() {}
`)
	// Both natural import names and the generator's first fallback prefix
	// are taken only in the internal test variant.
	writeOverlayFile(t, "run_test.go", `package sample
type context struct{}
type aop struct{}
type hf_pkg0 struct{}
`)
	for _, style := range []string{"struct", "func"} {
		name := "Audit_" + style
		preview, err := Generate(".", "Run[Token]", style, name, true)
		if err != nil {
			t.Fatal(err)
		}
		path, err := Generate(".", "Run[Token]", style, name, false)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(strings.TrimSpace(path))
		if err != nil || string(data) != preview {
			t.Fatalf("%s preview differs from file: %v", style, err)
		}
		if out, err := exec.CommandContext(t.Context(), "go", "test", ".").CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", style, err, out)
		}
	}
}

func TestGenerateValidatesTestVariant(t *testing.T) {
	dir := t.TempDir()
	testModule(t, dir)
	t.Chdir(dir)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	writeOverlayFile(t, "run.go", "package sample\nfunc Run() {}\n")
	// The template needs error. Its wrapper also needs panic on a target
	// without an error result, even though the template alone typechecks.
	for _, decl := range []string{"type error struct{}", "func panic(s string) {}"} {
		writeOverlayFile(t, "run_test.go", "package sample\n"+decl+"\n")
		for _, dry := range []bool{true, false} {
			_, err := Generate(".", "Run", "struct", "Audit", dry)
			if err == nil || !strings.Contains(err.Error(), "same-package tests") {
				t.Errorf("%s, dry=%v: expected a test conflict, got %v", decl, dry, err)
			}
			if _, err := os.Stat("aop_Audit_aspect.go"); !os.IsNotExist(err) {
				t.Fatalf("unexpected output file: %v", err)
			}
		}
	}
}
