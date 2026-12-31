package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAOPExternalBindings(t *testing.T) {
	if testing.Short() {
		t.Skip("requires child Go builds")
	}
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOPROXY", "off")
	dir := t.TempDir()
	bin, app := filepath.Join(dir, "hf.exe"), filepath.Join(dir, "my app")
	runCmd(t, "../..", "go", "build", "-o", bin, "./cmd/hf")
	runCmd(t, dir, bin, "new", "--preset", "minimal", app, "example.org/app")
	mkdir := func(path string) string {
		t.Helper()
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, path := range []string{".hf/aop", ".hf/aop/example.org"} {
		t.Run("symlink/"+path, func(t *testing.T) {
			link := filepath.Join(app, path)
			mkdir(filepath.Dir(link))
			dest := t.TempDir()
			if path != ".hf/aop" {
				dest = filepath.Join(dest, "missing")
			}
			if err := os.Symlink(dest, link); err != nil {
				t.Skipf("symlinks not available: %v", err)
			}
			defer os.Remove(link)
			for _, args := range [][]string{
				{"check"}, {"go", "build", "."}, {"test", "."}, {"build"},
				{"aop", "explain", ".", "main"}, {"aop", "sync", "--check"}, {"aop", "gen", "--dry-run", "main"},
			} {
				runCmdFail(t, app, bin, filepath.FromSlash(path), args...)
			}
		})
	}
	componentPlanProxy(t, dir)
	lib := mkdir(filepath.Join(dir, "lib"))
	writeTestFile(t, lib, "go.mod", "module example.org/lib\n\ngo 1.16\n")
	writeTestFile(t, lib, "lib.go", `package lib
func Run(n int) int { return hidden(n) }
func hidden(n int) int { return n }
`)
	runCmd(t, app, "go", "mod", "edit", "-require=example.org/lib@v0.0.0", "-replace=example.org/lib=../lib", "-require=example.org/addons@v1.2.3")
	runCmd(t, app, "go", "mod", "download", "example.org/addons")
	writeTestFile(t, app, "main.go", `package main
import ("example.org/addons/shared"; "example.org/lib")
func main() { println(len(shared.ConfigProvider()), lib.Run(2)) }
`)
	// No application source imports aop. Both rules live entirely under .hf.
	base := filepath.Join(app, ".hf/aop/example.org")
	writeTestFile(t, mkdir(filepath.Join(base, "lib")), "bind.go", `//go:build go1.26

package lib
import ("context"; "github.com/hyperf/hf/aop")
func double(_ context.Context, p aop.Point) error {
	aop.SetArg(p, "n", 2*aop.Arg[int](p, "n"))
	return p.Proceed()
}
var _ = aop.Require(aop.Weave(hidden, aop.WithAspect(aop.Func(double))))
`)
	const binding = `package shared
import ("context"; "github.com/hyperf/hf/aop")
func wrap(_ context.Context, p aop.Point) error {
	aop.SetResult(p, map[string]any{"ok": true})
	return nil
}
var _ = aop.Require(aop.Weave(ConfigProvider, aop.WithAspect(aop.Func(wrap))))
`
	target := mkdir(filepath.Join(base, "addons/shared"))
	writeTestFile(t, target, "bind.go", binding)
	want := func(expected, program string, args ...string) {
		t.Helper()
		if got := strings.TrimSpace(runCmd(t, app, program, args...)); got != expected {
			t.Fatalf("%s %v: got %q, want %q", program, args, got, expected)
		}
	}
	native := filepath.Join(dir, "native.exe")
	runCmd(t, app, "go", "build", "-o", native, ".")
	want("0 2", native)
	runCmd(t, app, bin, "generate", ".")
	for _, cmd := range []string{"check", "doctor"} {
		out := filepath.ToSlash(runCmd(t, app, bin, cmd, "."))
		for _, message := range []string{".hf/aop/example.org/lib/bind.go:9:", ".hf/aop/example.org/addons/shared/bind.go:7:", "aop.Require", "go build", "go mod tidy"} {
			if !strings.Contains(out, message) {
				t.Fatalf("%s: missing %q: %s", cmd, message, out)
			}
		}
		if cmd == "doctor" && !strings.Contains(out, "aop OK") {
			t.Fatal(out)
		}
	}
	out := runCmd(t, app, bin, "check", "--json", ".")
	var result struct{ Data struct{ Warnings []string } }
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Data.Warnings) != 2 {
		t.Fatal(out)
	}
	want("1 4", bin, "go", "run", ".")
	want("1 4", bin, "run", "probe")
	runCmd(t, app, bin, "build", ".")
	executable := filepath.Join(app, "dist", "app")
	want("1 4", executable)
	if out := runCmd(t, app, executable, "--help"); !strings.Contains(out, "Commands:") {
		t.Fatalf("missing application help after weaving: %s", out)
	}
	writeTestFile(t, app, "main_test.go", `package main
import ("testing"; "example.org/addons/shared"; "example.org/lib")
func TestWoven(t *testing.T) {
	if len(shared.ConfigProvider()) != 1 || lib.Run(2) != 4 { t.Fatal("missing advice") }
}
`)
	runCmd(t, app, bin, "test", "-coverpkg=example.org/lib,example.org/addons/shared", "-count=1", ".")
	t.Run("explain", func(t *testing.T) {
		out := runCmd(t, app, bin, "aop", "explain", "example.org/addons/shared", "ConfigProvider")
		if !strings.Contains(out, "wrap") || !strings.Contains(filepath.ToSlash(out), ".hf/aop/example.org/addons/shared/bind.go") {
			t.Fatal(out)
		}
	})
	writeTestFile(t, target, "bind.go", "//go:build enabled\n\n"+binding)
	want("0 4", bin, "go", "run", ".")
	want("1 4", bin, "go", "run", "-tags=enabled", ".")
	writeTestFile(t, target, "bind.go", strings.Replace(binding, "ConfigProvider", "Missing", 1))
	runCmdFail(t, app, bin, "Missing", "check", ".")
	if err := os.Remove(filepath.Join(target, "bind.go")); err != nil {
		t.Fatal(err)
	}
	want("0 4", bin, "go", "run", ".")
	writeTestFile(t, target, "bind.go", binding)
	want("1 4", bin, "go", "run", ".")
	runCmd(t, app, "go", "mod", "verify")
	want("0 2", "go", "run", ".")

	// Switch the same bindings from local replacement to a workspace sibling.
	runCmd(t, app, "go", "mod", "edit", "-dropreplace=example.org/lib", "-droprequire=example.org/lib")
	runCmd(t, dir, "go", "work", "init", "./my app", "./lib")
	if err := os.Rename(filepath.Join(app, ".hf"), filepath.Join(dir, ".hf")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOWORK", filepath.Join(dir, "go.work"))
	want("1 4", bin, "go", "run", ".")
	want("0 2", "go", "run", ".")

	t.Run("explicit files", func(t *testing.T) {
		t.Setenv("GOWORK", "off")
		root, err := filepath.Abs("../..")
		if err != nil {
			t.Fatal(err)
		}
		basic := mkdir(filepath.Join(dir, "basic"))
		writeTestFile(t, basic, "go.mod", "module example.org/basic\n\ngo 1.26.0\n\nrequire github.com/hyperf/hf v0.0.0\n\nreplace github.com/hyperf/hf => "+filepath.ToSlash(root)+"\n")
		writeTestFile(t, basic, "main.go", `package main
import ("fmt"; "os")
func Add(n int) int { return n + 1 }
func main() {
	if len(os.Args) > 1 {
		fmt.Println(Add(1), os.Args[1])
		return
	}
	fmt.Println(Add(1))
}
`)
		// Unselected sibling file in the same directory must never be compiled implicitly.
		writeTestFile(t, basic, "unused.go", "package main\nfunc init() { panic(\"unused file compiled\") }\n")
		writeTestFile(t, basic, "main_test.go", `package main
import "testing"
func TestAdd(t *testing.T) {
	if got := Add(1); got != 12 {
		t.Fatalf("Add(1) = %d, want 12", got)
	}
}
`)
		writeTestFile(t, basic, "ext_test.go", `package main_test
import "testing"
func TestExternalOnly(t *testing.T) {}
`)
		// External binding imports a local package that declares its own AOP rule,
		// ensuring transitive dependencies introduced by bind.go also get runtime imports.
		policyDir := mkdir(filepath.Join(basic, "policy"))
		writeTestFile(t, policyDir, "policy.go", `package policy
import ("context"; "github.com/hyperf/hf/aop")
type Tag struct{}
func Trace(_ context.Context, p aop.Point) error {
	aop.SetArg(p, "n", aop.Arg[int](p, "n")+10)
	return p.Proceed()
}
var _ = aop.OnAnnotation[Tag](aop.Func(Trace))
`)
		const bindSrc = `package main
import (
	"example.org/basic/policy"
	"github.com/hyperf/hf/aop"
)
var _ = aop.Require(aop.Weave(Add, aop.WithAnnotation(policy.Tag{})))
`
		bindDir := mkdir(filepath.Join(basic, ".hf/aop/example.org/basic"))
		writeTestFile(t, bindDir, "bind.go", bindSrc)

		checkBasic := func(expected string, args ...string) {
			t.Helper()
			if got := strings.TrimSpace(runCmd(t, basic, bin, args...)); got != expected {
				t.Fatalf("hf %v: got %q, want %q", args, got, expected)
			}
		}
		checkBasic("12", "go", "run", "main.go")
		checkBasic("12 arg1", "go", "run", "main.go", "arg1")
		byFile := filepath.Join(dir, "basic-by-file.exe")
		runCmd(t, basic, bin, "go", "build", "-o", byFile, "main.go")
		if got := strings.TrimSpace(runCmd(t, basic, byFile)); got != "12" {
			t.Fatalf("built binary: got %q, want 12", got)
		}
		runCmd(t, basic, bin, "test", "-count=1", "main.go", "main_test.go")
		runCmd(t, basic, bin, "test", "-cover", "-count=1", "main.go", "main_test.go")
		runCmd(t, basic, bin, "test", "-count=1", "ext_test.go")

		// Same-package test file with its own AOP declaration coexists with external binding.
		writeTestFile(t, basic, "local_test.go", `package main
import ("context"; "testing"; "github.com/hyperf/hf/aop")
func plusOne(_ context.Context, p aop.Point) error {
	aop.SetArg(p, "n", aop.Arg[int](p, "n")+1)
	return p.Proceed()
}
var _ = aop.Weave(Add, aop.WithAspect(aop.Func(plusOne)))
func TestAddBoth(t *testing.T) {
	if got := Add(1); got != 13 {
		t.Fatalf("Add(1) = %d, want 13", got)
	}
}
`)
		runCmd(t, basic, bin, "test", "-count=1", "main.go", "local_test.go")

		// Partial file selection missing a symbol referenced by bind.go must fail rather than return unwoven 2.
		writeTestFile(t, basic, "helper.go", "package main\nimport \"fmt\"\nfunc main() { fmt.Println(2) }\n")
		runCmdFail(t, basic, bin, "undefined: Add", "go", "run", "helper.go")

		// Build-ignored standalone script in the bound directory keeps its own semantics.
		writeTestFile(t, basic, "script.go", "//go:build ignore\n\npackage main\nimport \"fmt\"\nfunc main() { fmt.Println(\"script\") }\n")
		checkBasic("script", "go", "run", "script.go")

		// Unrelated package inside the same module is unaffected by example.org/basic's binding.
		otherDir := mkdir(filepath.Join(basic, "other"))
		writeTestFile(t, otherDir, "main.go", "package main\nimport \"fmt\"\nfunc Add(n int) int { return n + 1 }\nfunc main() { fmt.Println(Add(1)) }\n")
		checkBasic("2", "go", "run", "./other/main.go")

		// Library package with external binding imported by a co-located //go:build ignore script.
		libpkg := mkdir(filepath.Join(basic, "libpkg"))
		writeTestFile(t, libpkg, "lib.go", "package libpkg\nfunc Val(n int) int { return n + 1 }\n")
		writeTestFile(t, libpkg, "gen.go", `//go:build ignore

package main
import ("fmt"; "example.org/basic/libpkg")
func main() { fmt.Println(libpkg.Val(1)) }
`)
		writeTestFile(t, mkdir(filepath.Join(basic, "dynhelp")), "help.go", `package dynhelp
import "github.com/hyperf/hf/aop"
func Bump(p aop.Point) error {
	aop.SetArg(p, "n", aop.Arg[int](p, "n")+10)
	return p.Proceed()
}
`)
		writeTestFile(t, mkdir(filepath.Join(basic, ".hf/aop/example.org/basic/libpkg")), "bind.go", `package libpkg
import ("context"; "example.org/basic/dynhelp"; "github.com/hyperf/hf/aop")
func bumpLib(_ context.Context, p aop.Point) error {
	return dynhelp.Bump(p)
}
var _ = aop.Require(aop.Weave(Val, aop.WithAspect(aop.Func(bumpLib))))
`)
		checkBasic("12", "go", "run", "./libpkg/gen.go")
		if explained := runCmd(t, basic, bin, "aop", "explain", "./libpkg", "Val"); !strings.Contains(explained, "dynamic (dynhelp.Bump)") {
			t.Fatalf("expected dynamic fallback in explain for external binding:\n%s", explained)
		}

		// -C from outside the module (including through a symlink), plus symlinked explicit path and symlinked cwd.
		if got := strings.TrimSpace(runCmd(t, dir, bin, "go", "run", "-C", basic, "main.go", "via-C")); got != "12 via-C" {
			t.Fatalf("-C run: got %q, want 12 via-C", got)
		}
		link := filepath.Join(dir, "basic-link")
		if err := os.Symlink(basic, link); err == nil {
			runCmd(t, dir, bin, "test", "-C", link, "-count=1", "main.go", "main_test.go")
			if got := strings.TrimSpace(runCmd(t, basic, bin, "go", "run", filepath.Join(link, "main.go"))); got != "12" {
				t.Fatalf("symlink path run: got %q, want 12", got)
			}
			if got := strings.TrimSpace(runCmd(t, link, bin, "go", "run", "main.go")); got != "12" {
				t.Fatalf("symlink cwd run: got %q, want 12", got)
			}
		}

		// Local AOP binding in an explicit file combined with an external binding must not shadow zz_hf_aop_rt.go.
		writeTestFile(t, basic, "local_aop.go", `package main
import ("context"; "github.com/hyperf/hf/aop")
func bump(_ context.Context, p aop.Point) error {
	aop.SetArg(p, "n", aop.Arg[int](p, "n")+100)
	return p.Proceed()
}
var _ = aop.Weave(Add, aop.WithAspect(aop.Func(bump)))
`)
		checkBasic("112", "go", "run", "main.go", "local_aop.go")

		// Build tag toggle: disabled tag falls back to plain behavior; enabled tag weaves again.
		writeTestFile(t, bindDir, "bind.go", "//go:build enabled\n\n"+bindSrc)
		checkBasic("2", "go", "run", "main.go")
		checkBasic("102", "go", "run", "main.go", "local_aop.go")
		checkBasic("12", "go", "run", "-tags=enabled", "main.go")
		runCmd(t, basic, bin, "test", "-tags=enabled", "-count=1", "main.go", "main_test.go")

		// Workspace sibling explicit file runs via CompileExternal even when invoked from another module.
		writeTestFile(t, bindDir, "bind.go", bindSrc)
		sibling := mkdir(filepath.Join(dir, "sibling"))
		writeTestFile(t, sibling, "go.mod", "module example.org/sibling\n\ngo 1.26.0\n")
		writeTestFile(t, sibling, "s.go", "package sibling\n")
		workDir := mkdir(filepath.Join(dir, "ws"))
		writeTestFile(t, workDir, "go.work", "go 1.26.0\n\nuse (\n\t../basic\n\t../sibling\n)\n")
		writeTestFile(t, mkdir(filepath.Join(workDir, ".hf/aop/example.org/basic")), "bind.go", bindSrc)
		t.Setenv("GOWORK", filepath.Join(workDir, "go.work"))
		if got := strings.TrimSpace(runCmd(t, sibling, bin, "go", "run", "../basic/main.go", "ws-arg")); got != "12 ws-arg" {
			t.Fatalf("workspace sibling explicit file: got %q, want 12 ws-arg", got)
		}
	})

	t.Run("inactive binding keeps warm cache", func(t *testing.T) {
		t.Setenv("GOWORK", "off")
		t.Setenv("GOCACHE", t.TempDir())
		root, err := filepath.Abs("../..")
		if err != nil {
			t.Fatal(err)
		}
		cacheApp := mkdir(filepath.Join(dir, "cache-app"))
		writeTestFile(t, cacheApp, "go.mod", "module example.org/cacheapp\n\ngo 1.26.0\n\nrequire github.com/hyperf/hf v0.0.0\n\nreplace github.com/hyperf/hf => "+filepath.ToSlash(root)+"\n")
		writeTestFile(t, cacheApp, "main.go", "package main\nimport (\"fmt\"; \"example.org/cacheapp/sub\")\nfunc Add(n int) int { return n + 1 }\nfunc main() { fmt.Println(Add(1), sub.Val()) }\n")
		activeDir := mkdir(filepath.Join(cacheApp, ".hf/aop/example.org/cacheapp"))
		const activeBind = `package main
import ("context"; "github.com/hyperf/hf/aop")
func Trace(_ context.Context, p aop.Point) error {
	aop.SetArg(p, "n", aop.Arg[int](p, "n")+10)
	return p.Proceed()
}
var _ = aop.Require(aop.Weave(Add, aop.WithAspect(aop.Func(Trace))))
`
		writeTestFile(t, activeDir, "bind.go", activeBind)
		subDir := mkdir(filepath.Join(cacheApp, "sub"))
		writeTestFile(t, subDir, "sub.go", "package sub\nfunc Val() int { return 1 }\n")
		inactiveDir := mkdir(filepath.Join(cacheApp, ".hf/aop/example.org/cacheapp/sub"))
		const inactiveBind = `//go:build inactive

package sub
import ("context"; "github.com/hyperf/hf/aop")
func Bump(_ context.Context, p aop.Point) error {
	aop.SetResult(p, 99)
	return nil
}
var _ = aop.Weave(Val, aop.WithAspect(aop.Func(Bump)))
`
		writeTestFile(t, inactiveDir, "bind.go", inactiveBind)

		outBin := filepath.Join(dir, "cacheapp.exe")
		countCompiles := func(args ...string) int {
			t.Helper()
			out := runCmd(t, cacheApp, bin, args...)
			count := 0
			for line := range strings.Lines(out) {
				if strings.Contains(line, " aop-tool ") && strings.Contains(line, "compile ") {
					count++
				}
			}
			return count
		}
		// Warm the build cache.
		runCmd(t, cacheApp, bin, "go", "build", "-o", outBin, ".")
		if got := strings.TrimSpace(runCmd(t, cacheApp, outBin)); got != "12 1" {
			t.Fatalf("warm build: got %q, want 12 1", got)
		}
		if n := countCompiles("go", "build", "-x", "-o", outBin, "."); n != 0 {
			t.Fatalf("warm rebuild compiled %d packages, want 0", n)
		}
		// Editing a comment in an inactive binding must keep the cache warm (0 compiles).
		writeTestFile(t, inactiveDir, "bind.go", inactiveBind+"// comment change\n")
		if n := countCompiles("go", "build", "-x", "-o", outBin, "."); n != 0 {
			t.Fatalf("inactive binding edit triggered %d compiles, want 0", n)
		}
		// Toggling the build tag on must activate the binding and update behavior; toggling off reverts.
		runCmd(t, cacheApp, bin, "go", "build", "-tags=inactive", "-o", outBin, ".")
		if got := strings.TrimSpace(runCmd(t, cacheApp, outBin)); got != "12 99" {
			t.Fatalf("enabled inactive tag: got %q, want 12 99", got)
		}
		runCmd(t, cacheApp, bin, "go", "build", "-o", outBin, ".")
		if got := strings.TrimSpace(runCmd(t, cacheApp, outBin)); got != "12 1" {
			t.Fatalf("disabled inactive tag: got %q, want 12 1", got)
		}
		// Modifying the active binding must invalidate the cache and update behavior.
		writeTestFile(t, activeDir, "bind.go", strings.Replace(activeBind, "+10", "+20", 1))
		runCmd(t, cacheApp, bin, "go", "build", "-o", outBin, ".")
		if got := strings.TrimSpace(runCmd(t, cacheApp, outBin)); got != "22 1" {
			t.Fatalf("active binding update: got %q, want 22 1", got)
		}
		// Deleting the active binding must also rebuild and revert behavior.
		if err := os.Remove(filepath.Join(activeDir, "bind.go")); err != nil {
			t.Fatal(err)
		}
		runCmd(t, cacheApp, bin, "go", "build", "-o", outBin, ".")
		if got := strings.TrimSpace(runCmd(t, cacheApp, outBin)); got != "2 1" {
			t.Fatalf("after removing active binding: got %q, want 2 1", got)
		}
	})
}

func TestAOPVersionedReproducibleBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("requires child Go builds")
	}
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOPROXY", "off")
	dir := t.TempDir()
	bin := filepath.Join(dir, "hf.exe")
	runCmd(t, "../..", "go", "build", "-o", bin, "./cmd/hf")
	componentPlanProxy(t, dir)

	app := filepath.Join(dir, "app")
	if err := os.MkdirAll(app, 0755); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, app, "go.mod", "module example.org/repro\n\ngo 1.26.0\n\nrequire (\n\texample.org/addons v1.2.3\n\tgithub.com/hyperf/hf v0.0.0\n)\n\nreplace github.com/hyperf/hf => "+filepath.ToSlash(root)+"\n")
	runCmd(t, app, "go", "mod", "download", "example.org/addons")
	writeTestFile(t, app, "main.go", "package main\nimport (\"fmt\"; \"example.org/addons/shared\")\nfunc main() { fmt.Println(len(shared.ConfigProvider())) }\n")
	bindDir := filepath.Join(app, ".hf/aop/example.org/addons/shared")
	if err := os.MkdirAll(bindDir, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, bindDir, "bind.go", `package shared
import ("context"; "github.com/hyperf/hf/aop")
func wrap(_ context.Context, p aop.Point) error {
	aop.SetResult(p, map[string]any{"ok": true})
	return nil
}
var _ = aop.Require(aop.Weave(ConfigProvider, aop.WithAspect(aop.Func(wrap))))
`)

	sharedCache := filepath.Join(dir, "gocache")
	homeA, homeB := filepath.Join(dir, "homeA"), filepath.Join(dir, "homeB")
	build := func(tool, home, out string, args ...string) ([]byte, string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), tool, args...)
		cmd.Dir = app
		cmd.Env = append(os.Environ(),
			"GOCACHE="+sharedCache,
			"HOME="+home,
			"XDG_CACHE_HOME="+filepath.Join(home, ".cache"),
			"LocalAppData="+filepath.Join(home, "AppData"),
		)
		if raw, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", tool, args, err, raw)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		got := strings.TrimSpace(runCmd(t, app, out))
		return data, got
	}

	nativeAPath, nativeBPath := filepath.Join(dir, "nativeA.exe"), filepath.Join(dir, "nativeB.exe")
	nativeA, nativeOutA := build("go", homeA, nativeAPath, "build", "-trimpath", "-buildvcs=false", "-o", nativeAPath, ".")
	nativeB, nativeOutB := build("go", homeB, nativeBPath, "build", "-trimpath", "-buildvcs=false", "-o", nativeBPath, ".")
	if nativeOutA != "0" || nativeOutB != "0" || !bytes.Equal(nativeA, nativeB) {
		t.Fatalf("native builds differed across HOME: out=%q/%q equal=%t", nativeOutA, nativeOutB, bytes.Equal(nativeA, nativeB))
	}

	hfA1Path, hfA2Path, hfBPath := filepath.Join(dir, "hfA1.exe"), filepath.Join(dir, "hfA2.exe"), filepath.Join(dir, "hfB.exe")
	hfA1, outA1 := build(bin, homeA, hfA1Path, "go", "build", "-trimpath", "-buildvcs=false", "-o", hfA1Path, ".")
	hfA2, outA2 := build(bin, homeA, hfA2Path, "go", "build", "-trimpath", "-buildvcs=false", "-o", hfA2Path, ".")
	hfB, outB := build(bin, homeB, hfBPath, "go", "build", "-trimpath", "-buildvcs=false", "-o", hfBPath, ".")
	if outA1 != "1" || outA2 != "1" || outB != "1" {
		t.Fatalf("woven outputs: %q %q %q, want 1", outA1, outA2, outB)
	}
	if !bytes.Equal(hfA1, hfA2) {
		t.Fatal("same-HOME HF rebuild produced different bytes")
	}
	metaA := runCmd(t, app, "go", "version", "-m", hfA1Path)
	metaB := runCmd(t, app, "go", "version", "-m", hfBPath)
	replaceA := buildInfoReplace(t, metaA, "example.org/addons")
	replaceB := buildInfoReplace(t, metaB, "example.org/addons")
	cacheSub := filepath.Join("hf", "aop", "v1")
	if !isPathUnder(replaceA, homeA) || !strings.Contains(filepath.Clean(replaceA), cacheSub) {
		t.Fatalf("expected example.org/addons replace under %s (%s), got %q\n%s", homeA, cacheSub, replaceA, metaA)
	}
	if !isPathUnder(replaceB, homeB) || !strings.Contains(filepath.Clean(replaceB), cacheSub) {
		t.Fatalf("expected example.org/addons replace under %s (%s), got %q\n%s", homeB, cacheSub, replaceB, metaB)
	}
	if replaceA == replaceB {
		t.Fatalf("expected distinct replace cache paths across HOME, both were %q", replaceA)
	}
	if bytes.Equal(hfA1, hfB) {
		t.Fatal("unexpected byte-identical binary across different replace cache roots")
	}
	runCmd(t, app, "go", "mod", "verify")
}

func buildInfoReplace(t *testing.T, meta, modPath string) string {
	t.Helper()
	lines := strings.Split(meta, "\n")
	for i, line := range lines {
		fields := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(fields) >= 3 && fields[1] == "dep" && fields[2] == modPath && i+1 < len(lines) {
			next := strings.Split(strings.TrimRight(lines[i+1], "\r"), "\t")
			if len(next) >= 3 && next[1] == "=>" {
				return next[2]
			}
		}
	}
	t.Fatalf("missing replace entry for %s in go version -m output:\n%s", modPath, meta)
	return ""
}

func isPathUnder(target, root string) bool {
	if r, err := filepath.EvalSymlinks(target); err == nil {
		target = r
	}
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
