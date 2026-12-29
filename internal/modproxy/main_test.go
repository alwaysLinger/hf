package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWorktreeArchive(t *testing.T) {
	root := t.TempDir()
	put := func(name, text string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	put("go.mod", "module example.org/app\n\ngo 1.26.0\n")
	put("src/app.go", "package app\n")
	put(".gitignore", "/dist/\n")
	put("nested/go.mod", "module example.org/app/nested\n")
	put("nested/record.csv", "unrelated\n")
	archive := func() []byte {
		t.Helper()
		dest := t.TempDir()
		if err := stage(root, dest, "v1.0.0"); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(dest, "example.org/app/@v/v1.0.0.zip"))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	clean := archive()
	z, err := zip.NewReader(bytes.NewReader(clean), int64(len(clean)))
	if err != nil {
		t.Fatal(err)
	}
	if len(z.File) != 3 {
		t.Fatalf("expected three source files, got %d", len(z.File))
	}
	for _, name := range []string{"go.mod", "src/app.go", ".gitignore"} {
		f, err := z.Open("example.org/app@v1.0.0/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	put(".git", "gitdir: /private/path/.git/worktrees/example\n")
	put("src/.git", "gitdir: ../hidden\n")
	if !bytes.Equal(clean, archive()) {
		t.Fatal("worktree pointer changed the module ZIP")
	}
}
