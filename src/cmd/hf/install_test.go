package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestComponentPin(t *testing.T) {
	for _, spec := range []string{
		"example.org/a", "example.org/a@latest", "example.org/a@main", "example.org/a@v1.2",
		"./local@v1.0.0", "example.org/...@v1.0.0", "github.com/hyperf/hyperf-go@v1.0.0",
		"example.org/a@v1.0.0@other", "-flag@v1.0.0",
	} {
		if _, _, err := installTarget(spec); err == nil {
			t.Fatal(spec)
		}
	}
	if id, version, err := installTarget("example.org/a/plugin@v1.2.3"); err != nil || id != "example.org/a/plugin" || version != "v1.2.3" {
		t.Fatal(id, version, err)
	}
}

func TestComponentSwap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "go.sum")
	a := dependencyFile{[]byte("initial"), 0600, true}
	b := dependencyFile{[]byte("updated"), 0600, true}
	if err := swapDependency(path, dependencyFile{}, a); err != nil {
		t.Fatal(err)
	}
	if err := swapDependency(path, a, b); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("user edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := swapDependency(path, b, a); err == nil {
		t.Fatal("concurrent changes overwritten")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "user edit" {
		t.Fatal(err)
	}
}

func TestComponentPublish(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "config")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "components", "services.audit.json")
	if err := writeTemplate(root, "services.audit", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	original := []byte("user edit")
	if err := os.WriteFile(file, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeTemplate(root, "services.audit", []byte("{}")); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if after, err := os.ReadFile(file); err != nil || !bytes.Equal(after, original) {
		t.Fatal("changed existing file")
	}
	if err := writeTemplate(root, "../escape", nil); err == nil {
		t.Fatal("invalid mount")
	}
	if err := os.Rename(filepath.Dir(file), filepath.Join(dir, "saved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("saved", filepath.Dir(file)); err != nil {
		t.Fatal(err)
	}
	if err := writeTemplate(root, "other", []byte("{}")); err == nil {
		t.Fatal("followed symlink")
	}
}
