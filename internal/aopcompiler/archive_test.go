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
	const data = `package sample
func Add(n *int){*n++}
//hyperf:before Add
func Value(n int) int{return n}
`
	if err := os.WriteFile(src, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	root := moduleRoot(t, src)
	archive := filepath.Join(dir, "sample.a")
	build := func() []byte {
		t.Helper()
		args := []string{"-p", "sample", "-pack", "-o", archive, "-trimpath", dir + "=>sample", src}
		err := Compile("sample", root, args, func(updated []string) error {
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
		return data
	}
	first, second := build(), build()
	if !bytes.Equal(first, second) || bytes.Contains(first, []byte("hf-aop-")) {
		t.Fatal("random staging path affected archive")
	}
}
