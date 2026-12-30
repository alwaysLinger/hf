package compiler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hyperf/hf/internal/aopcomments"
	"github.com/hyperf/hf/weaving"
)

// ErrStaleAssembly lets callers suggest regeneration without parsing file names.
var ErrStaleAssembly = errors.New("generated file missing or stale")

type output struct {
	path              string
	original, content []byte
	existed           bool
}

func stage(path string) (*output, error) {
	o := &output{path: path}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return o, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("refusing non-regular output %s", path)
	}
	o.existed = true
	o.original, err = os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(path, ".json") {
		var meta struct {
			Format string `json:"format"`
		}
		if json.Unmarshal(o.original, &meta) != nil || meta.Format != "hf/v1" {
			return nil, fmt.Errorf("refusing to replace unrecognized manifest %s", path)
		}
	} else if !bytes.HasPrefix(o.original, []byte(magic+"\n")) {
		return nil, fmt.Errorf("refusing to replace handwritten file %s", path)
	}
	return o, nil
}
func atomic(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".hf-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Chmod(tmp.Name(), 0644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
func restore(o *output) error {
	if !o.existed {
		return os.Remove(o.path)
	}
	return atomic(o.path, o.original)
}
func isDir(path string) error {
	info, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !info.IsDir() {
		return fmt.Errorf("expected ordinary directory: %s", path)
	}
	return nil
}

// Generate discovers actual build files and produces a type-checked assembly.
// A failed generation rolls back only files changed in this invocation.
func Generate(root string, check bool) (plan *Plan, err error) {
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	if err = isDir(filepath.Join(root, "modules")); err != nil {
		return nil, err
	}
	dest := filepath.Join(root, "wired")
	if !check {
		if err = os.MkdirAll(dest, 0755); err != nil {
			return nil, err
		}
	}
	if err = isDir(dest); err != nil {
		if check && errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %w", err, ErrStaleAssembly)
		}
		return nil, err
	}
	code, e := stage(filepath.Join(dest, "zz_hyperf.gen.go"))
	if e != nil {
		return nil, e
	}
	manifest, e := stage(filepath.Join(dest, "manifest.json"))
	if e != nil {
		return nil, e
	}
	var written []*output
	defer func() {
		if err != nil {
			for i := len(written) - 1; i >= 0; i-- {
				o := written[i]
				now, readErr := os.ReadFile(o.path)
				if readErr == nil && bytes.Equal(now, o.content) {
					err = errors.Join(err, restore(o))
				} else {
					err = errors.Join(err, fmt.Errorf("output changed concurrently: %s", o.path))
				}
			}
		}
	}()
	units, e := list(root, false)
	if e != nil {
		return nil, e
	}
	for _, u := range units {
		path := filepath.Join(u.Dir, "zz_hyperf_weave.gen.go")
		active := false
		for _, file := range u.Files() {
			b, e := os.ReadFile(filepath.Join(u.Dir, file))
			if e != nil {
				return nil, e
			}
			if aopcomments.HasDirective(b, "weave") {
				active = true
				break
			}
		}
		orig, readErr := os.ReadFile(path)
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			return nil, readErr
		}
		if !active && readErr != nil {
			continue
		}
		if err = weaving.Generate(u.Dir, check); err != nil {
			return nil, fmt.Errorf("weave %s: %w", u.ImportPath, err)
		}
		if !check {
			data, e := os.ReadFile(path)
			if e != nil {
				return nil, e
			}
			if !bytes.Equal(data, orig) {
				written = append(written, &output{path, orig, data, readErr == nil})
			}
		}
	}
	p, e := scan(root)
	if e != nil {
		return nil, e
	}
	if e = p.resolve(); e != nil {
		return nil, e
	}
	code.content, e = p.render()
	if e != nil {
		return nil, e
	}
	manifest.content, e = json.MarshalIndent(p, "", "  ")
	if e != nil {
		return nil, e
	}
	manifest.content = append(manifest.content, '\n')
	for _, o := range []*output{code, manifest} {
		if bytes.Equal(o.content, o.original) {
			continue
		}
		if check {
			return nil, fmt.Errorf("%s: %w", o.path, ErrStaleAssembly)
		}
		cur, e := stage(o.path)
		if e != nil {
			return nil, e
		}
		if cur.existed != o.existed || !bytes.Equal(cur.original, o.original) {
			return nil, fmt.Errorf("output changed while compiling: %s", o.path)
		}
		if e := atomic(o.path, o.content); e != nil {
			return nil, e
		}
		written = append(written, o)
	}
	if _, e = run(root, "build", "-buildvcs=false", "./wired"); e != nil {
		return nil, e
	}
	return p, nil
}
