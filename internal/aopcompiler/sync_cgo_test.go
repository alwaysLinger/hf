package aopcompiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCgoSnapshot(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	out, err := exec.CommandContext(t.Context(), "go", "env", "CGO_ENABLED").Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != "1" {
		t.Skip("cgo disabled")
	}
	dir := t.TempDir()
	testModule(t, dir)
	const src = "package sample\nimport \"C\"\nvar _ C.int\nfunc Run() {}\n"
	target := filepath.Join(dir, "bridge.go")
	binding := filepath.Join(dir, ".hf/aop/sample/bind.go")
	const rule = `package sample
import ("context"; "github.com/hyperf/hf/aop")
func trace(_ context.Context, p aop.Point) error { return p.Proceed() }
var _ = aop.Weave(Run, aop.WithAspect(aop.Func(trace)))
`
	writeOverlayFile(t, target, src)
	writeOverlayFile(t, binding, rule)
	if err := Sync(dir, ".", "check", nil); err == nil || !strings.Contains(err.Error(), "stale AOP snapshot") {
		t.Fatalf("missing cgo snapshot should be stale, got %v", err)
	}
	for _, mode := range []string{"sync", "check", "clean"} {
		if err := Sync(dir, ".", mode, nil); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		got, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		if mode == "clean" && string(got) != src || mode != "clean" && !strings.Contains(string(got), "// Woven order: trace") {
			t.Fatalf("%s: unexpected target contents: %s", mode, got)
		}
		if got, err := os.ReadFile(binding); err != nil || string(got) != rule {
			t.Fatalf("%s changed binding: %s (%v)", mode, got, err)
		}
	}
}
