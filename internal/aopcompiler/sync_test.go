package aopcompiler

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSnapshots(t *testing.T) {
	t.Setenv("GOWORK", "off")
	dir := t.TempDir()
	path := filepath.Join(dir, "src.go")
	src := []byte(`package demo
func Log(){}
//hyperf:before Log
func Run(){}
//hyperf:before Log
func RunTwo(){}
const marker = "//hyperf:aop:generated:begin"
`)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module demo\ngo 1.26.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, src, 0640); err != nil {
		t.Fatal(err)
	}
	original, _ := os.Stat(path)
	sync := func(mode string) {
		t.Helper()
		if err := Sync(dir, ".", mode, nil); err != nil {
			t.Fatal(err)
		}
	}
	if Sync(dir, ".", "check", nil) == nil {
		t.Fatal("missed stale file")
	}
	sync("sync")
	first, _ := os.Stat(path)
	sync("check")
	sync("sync")
	next, _ := os.Stat(path)
	data, _ := os.ReadFile(path)
	if !os.SameFile(first, next) || !bytes.Contains(data, []byte("// func RunTwo(")) || next.Mode().Perm() != original.Mode().Perm() {
		t.Fatal(string(data))
	}
	sync("clean")
	data, _ = os.ReadFile(path)
	if !bytes.Equal(data, src) {
		t.Fatal(string(data))
	}
}
