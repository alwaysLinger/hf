package aopcompiler

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Rebuild the same inputs in two freshly allocated staging directories.
// Both the source line table and the generated entry file enter the archive.
func TestReproducibleArchive(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "input.go")
	const data = sample
	cfg := compilerConfig(t)
	if err := os.WriteFile(src, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	root := moduleRoot(t, src)
	archive := filepath.Join(dir, "sample.a")
	build := func() []byte {
		t.Helper()
		// A real module or directory name may itself contain "hf-aop-".
		args := []string{"-importcfg", cfg, "-p", "sample", "-pack", "-o", archive, "-trimpath", dir + "=>hf-aop-sample", src}
		var staging string
		err := Compile("sample", root, args, func(updated []string) error {
			staging = filepath.Base(filepath.Dir(updated[len(updated)-1]))
			cmd := exec.CommandContext(t.Context(), "go", append([]string{"tool", "compile"}, updated...)...)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(archive)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(staging)) {
			t.Fatalf("staging directory %q leaked into archive", staging)
		}
		return data
	}
	first, second := build(), build()
	if !bytes.Equal(first, second) {
		t.Fatal("random staging path affected archive")
	}
}
