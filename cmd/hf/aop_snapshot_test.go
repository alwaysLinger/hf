package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAOPLocalSnapshotWithExternalBindings(t *testing.T) {
	bin, dir, ext := aopPolicyModules(t)
	const local = `package app
import ("context"; "github.com/hyperf/hf/aop")
func Read() {}
func audit(_ context.Context, p aop.Point) error { return p.Proceed() }
var _ = aop.Weave(Read, aop.WithAspect(aop.Func(audit)))
`
	const dep = "package policy\nfunc Read() {}\n"
	writeTestFile(t, dir, "bind.go", local)
	writeTestFile(t, ext, "policy.go", dep)
	runCmd(t, dir, bin, "aop", "sync", ".")

	// Adding a binding changes the woven order without editing the target.
	const rule = `
import ("context"; "github.com/hyperf/hf/aop")
func trace(_ context.Context, p aop.Point) error { return p.Proceed() }
var _ = aop.Weave(Read, aop.WithAspect(aop.Func(trace)), aop.WithPriority(10))
`
	check := func(path, want string) {
		t.Helper()
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("unexpected contents of %s: %s (%v)", path, got, err)
		}
	}
	for _, pkg := range []string{"app", "policy"} {
		path := filepath.Join(dir, ".hf/aop/example.org", pkg)
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
		body := "package " + pkg + rule
		writeTestFile(t, path, "bind.go", body)
		t.Cleanup(func() { check(filepath.Join(path, "bind.go"), body) })
	}

	t.Run("sync", func(t *testing.T) {
		runCmdFail(t, dir, bin, "stale AOP snapshot", "aop", "sync", "--check", ".")
		runCmd(t, dir, bin, "aop", "sync", ".")
		runCmd(t, dir, bin, "aop", "sync", "--check", ".")
		path := filepath.Join(dir, "bind.go")
		got, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(got), "// Woven order: trace (priority=10) -> audit (priority=0)") {
			t.Fatalf("missing mixed advice chain: %s (%v)", got, err)
		}
		runCmd(t, dir, bin, "aop", "clean", ".")
		check(path, local)
	})
	t.Run("gen", func(t *testing.T) {
		out := runCmd(t, dir, bin, "aop", "gen", "--dry-run", ".", "Read")
		if !strings.Contains(out, "aop.Weave(Read,") {
			t.Fatal(out)
		}
		// A helper from the virtual binding must not become a physical target,
		// even if its backing file shares a base name with a local source.
		runCmdFail(t, dir, bin, "cannot determine build constraints", "aop", "gen", ".", "trace")
	})
	t.Run("dependency", func(t *testing.T) {
		runCmd(t, dir, bin, "aop", "sync", "example.org/policy")
		check(filepath.Join(ext, "policy.go"), dep)
		runCmdFail(t, dir, bin, "expected a main-module package", "aop", "gen", "example.org/policy", "Read")
	})
	for _, root := range []string{dir, ext} {
		for _, name := range []string{"zz_hf_aop_bind.go", "zz_hf_aop_rt.go"} {
			if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
				t.Errorf("unexpected virtual file %s in %s: %v", name, root, err)
			}
		}
	}
}
