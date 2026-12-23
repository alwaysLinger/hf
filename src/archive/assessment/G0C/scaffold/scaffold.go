// Package scaffold creates application packages in the current hgc module.
package scaffold

import (
	"bytes"
	"crypto/rand"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed templates/*
var templates embed.FS

// openProject requires the caller to work from the module root. Reject nested
// modules and symlinks so the generated package stays in this module.
func openProject(dir string, create bool) (*os.Root, error) {
	mod, err := os.ReadFile("go.mod")
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(mod))+"\n", "module example.org/hgc\n") {
		return nil, errors.New("run hgc from the example.org/hgc module root")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	path, err := filepath.Rel(cwd, abs)
	if err != nil || path == "." || !filepath.IsLocal(path) {
		return nil, fmt.Errorf("DIR must be inside the current module: %q", dir)
	}
	root, err := os.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	defer root.Close()
	current := "."
	for _, part := range strings.Split(path, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := root.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) && create {
			break
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s is not a directory or is a symlink", current)
		}
		if _, err := root.Lstat(filepath.Join(current, "go.mod")); !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("cannot enter nested module %s", current)
		}
	}
	if create {
		if err := root.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return nil, err
		}
		if err := root.Mkdir(path, 0755); err != nil {
			return nil, err
		}
	}
	return root.OpenRoot(path)
}

// New creates a fresh package. The final directory must not already exist.
func New(dir, mode string) error {
	if mode != "manual" && mode != "kit" {
		return errors.New("mode must be manual or kit")
	}
	files := map[string]string{
		"main.go": "main.go.tmpl", "rules.go": "rules.go.tmpl",
		"GUIDE.md": mode + ".md",
	}
	if mode == "kit" {
		files[source] = source
		files["routes_test.go"] = "routes_test.go.tmpl"
	}
	routes, err := expected(mustTemplates())
	if err != nil {
		return err
	}
	dst, err := openProject(dir, true)
	if err != nil {
		return err
	}
	defer dst.Close()
	for name, template := range files {
		data, err := templates.ReadFile("templates/" + template)
		if err != nil {
			return err
		}
		if err := dst.WriteFile(name, data, 0644); err != nil {
			return err
		}
	}
	if mode == "manual" {
		return dst.WriteFile("routes.go", bytes.TrimPrefix(routes, []byte(header)), 0644)
	}
	return dst.WriteFile(output, routes, 0644)
}

func mustTemplates() fs.FS {
	f, err := fs.Sub(templates, "templates")
	if err != nil {
		panic(err)
	}
	return f
}

// Gen replaces only the managed Go file, after validation succeeds.
func Gen(dir string) error {
	dst, err := openProject(dir, false)
	if err != nil {
		return err
	}
	defer dst.Close()
	want, err := expected(dst.FS())
	if err != nil {
		return err
	}
	if got, err := dst.ReadFile(output); err == nil && bytes.Equal(got, want) {
		return nil
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp := ".hgc-" + rand.Text()
	if err := dst.WriteFile(tmp, want, 0644); err != nil {
		return err
	}
	defer dst.Remove(tmp)
	return dst.Rename(tmp, output)
}

// Check validates a kit declaration and its generated Go file without writing.
func Check(dir string) error {
	dst, err := openProject(dir, false)
	if err != nil {
		return err
	}
	defer dst.Close()
	return Verify(dst.FS())
}
