package aop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/module"
)

// Each file .hf/aop/<import-path>/bind.go is an extra Go file in exactly
// one package. cmd/go must see its imports before scheduling compilation.
const virtualBinding = "zz_hf_aop_bind.go"

type Overlay struct {
	Replace  map[string]string
	targets  []string
	original map[string]string
	tmp      string
}

func (o *Overlay) Close() {
	if o.tmp != "" {
		os.RemoveAll(o.tmp)
	}
}

type goEnv struct{ GOWORK, GOMOD, GOMODCACHE, GOFLAGS string }

// Only read configuration from the invoking workspace or module.
func bindingRoot(dir string) (string, goEnv, error) {
	var env goEnv
	cmd := exec.Command("go", "env", "-json", "GOWORK", "GOMOD", "GOMODCACHE", "GOFLAGS")
	cmd.Dir = dir
	raw, err := cmd.Output()
	if err != nil {
		return "", env, err
	}

	if err := json.Unmarshal(raw, &env); err != nil {
		return "", env, err
	}
	file := env.GOWORK
	if file == "" || file == "off" {
		file = env.GOMOD
	}
	if file == "" || file == os.DevNull {
		return "", env, nil
	}
	root := filepath.Join(filepath.Dir(file), ".hf", "aop")
	info, err := os.Stat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return "", env, nil
	}
	if err != nil {
		return "", env, err
	}
	if !info.IsDir() {
		return "", env, fmt.Errorf("%s: expected a directory", root)
	}
	return root, env, nil
}

func NewOverlay(dir string, flags []string) (*Overlay, error) {
	o := &Overlay{Replace: make(map[string]string), original: make(map[string]string)}
	// Callers may already have prepared the exact Go inputs for the build.
	if slices.ContainsFunc(flags, func(f string) bool { return strings.HasPrefix(f, "-overlay=") }) {
		return o, nil
	}
	root, env, err := bindingRoot(dir)
	if err != nil || root == "" {
		return o, err
	}
	for _, f := range strings.Fields(env.GOFLAGS) {
		if strings.HasPrefix(strings.TrimLeft(f, "\"' -"), "overlay=") {
			return nil, errors.New("aop: GOFLAGS -overlay conflicts with external bindings")
		}
	}
	err = filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(file, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(file))
		if err != nil {
			return err
		}
		path := filepath.ToSlash(rel)
		if d.Name() != "bind.go" || !d.Type().IsRegular() || module.CheckImportPath(path) != nil || strings.Contains(path, "...") {
			return fmt.Errorf("%s: expected .hf/aop/<import-path>/bind.go", file)
		}
		o.targets = append(o.targets, path)
		return nil
	})
	if err != nil || len(o.targets) == 0 {
		return o, err
	}
	args := []string{"list", "-toolexec=", "-json=Dir,ImportPath,Module"}
	args = append(args, flags...)
	cmd := exec.Command("go", append(args, o.targets...)...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("aop targets: %w: %s", err, stderr.String())
	}
	o.tmp, err = os.MkdirTemp("", "hf-aop-overlay-")
	if err != nil {
		return nil, err
	}
	if err := o.resolve(root, data, env, flags); err != nil {
		o.Close()
		return nil, err
	}
	return o, nil
}

func (o *Overlay) resolve(root string, data []byte, env goEnv, flags []string) error {
	copies := map[string]string{}
	dec := json.NewDecoder(bytes.NewReader(data))
	for _, path := range o.targets {
		var p struct {
			Dir, ImportPath string
			Module          *overlayModule
		}
		if err := dec.Decode(&p); err != nil {
			return fmt.Errorf("aop target %s: %w", path, err)
		}
		if p.Module == nil || p.ImportPath != path || p.Dir == "" || path == RuntimePath {
			return fmt.Errorf("unsupported aop target package %q", path)
		}
		// Go forbids overlays in GOMODCACHE. Only materialize explicitly
		// selected modules and overlay the main module/workspace descriptor.
		m := p.Module
		if rel, err := filepath.Rel(env.GOMODCACHE, p.Dir); err == nil && filepath.IsLocal(rel) {
			if m.Dir == "" || m.Version == "" {
				return fmt.Errorf("cannot isolate module for %s", path)
			}
			if copies[m.Path] == "" {
				private := filepath.Join(o.tmp, fmt.Sprintf("mod%d", len(copies)))
				dst, err := m.materialize(env.GOMODCACHE, private)
				if err != nil {
					return err
				}
				copies[m.Path] = dst
			}
			rel, err := filepath.Rel(m.Dir, p.Dir)
			if err != nil || !filepath.IsLocal(rel) {
				return fmt.Errorf("invalid package directory for %s", path)
			}
			o.original[path] = p.Dir
			p.Dir = filepath.Join(copies[m.Path], rel)
		}
		virtual := filepath.Join(p.Dir, virtualBinding)
		if _, err := os.Lstat(virtual); err == nil {
			return fmt.Errorf("refusing to shadow %s", virtual)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		o.Replace[virtual] = filepath.Join(root, filepath.FromSlash(path), "bind.go")
	}
	if len(copies) == 0 {
		return nil
	}
	return o.replaceModules(copies, env, flags)
}

func (o *Overlay) replaceModules(copies map[string]string, env goEnv, flags []string) error {
	if strings.Contains(env.GOFLAGS, "-modfile") || slices.ContainsFunc(flags, func(f string) bool { return strings.HasPrefix(f, "-modfile=") }) {
		return errors.New("aop: cannot combine cached module targets with -modfile")
	}
	kind, file := "mod", env.GOMOD
	if env.GOWORK != "" && env.GOWORK != "off" {
		kind, file = "work", env.GOWORK
	}
	shadow := filepath.Join(o.tmp, "go."+kind)
	src, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if err := os.WriteFile(shadow, src, 0600); err != nil {
		return err
	}
	args := []string{kind, "edit"}
	for _, path := range slices.Sorted(maps.Keys(copies)) {
		args = append(args, "-replace="+path+"="+copies[path])
	}
	if out, err := exec.Command("go", append(args, shadow)...).CombinedOutput(); err != nil {
		return fmt.Errorf("aop: temporary go.%s: %w: %s", kind, err, out)
	}
	o.Replace[file] = shadow
	return nil
}

func (o *Overlay) Flags(flags []string) ([]string, error) {
	if len(o.Replace) == 0 {
		return flags, nil
	}
	data, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	if o.tmp == "" {
		o.tmp, err = os.MkdirTemp("", "hf-aop-overlay-")
		if err != nil {
			return nil, err
		}
	}
	path := filepath.Join(o.tmp, "overlay.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		return nil, err
	}
	return append(slices.Clone(flags), "-overlay="+path), nil
}

// go list reports the virtual filename. Read the same backing file passed
// to the compiler, including for source analysis of imported advice.
func OverlayFiles(flags []string) (map[string]string, error) {
	for _, flag := range flags {
		if path, ok := strings.CutPrefix(flag, "-overlay="); ok {
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			var o Overlay
			if err := json.Unmarshal(data, &o); err != nil {
				return nil, err
			}
			return o.Replace, nil
		}
	}
	return nil, nil
}

// A dependency in another main module can supply the only advice.
func NeedsCheck(dir string) (bool, error) {
	root, env, err := bindingRoot(dir)
	return root != "" || env.GOWORK != "" && env.GOWORK != "off", err
}

// Use actual compiler inputs, not configured targets. A build constraint
// can exclude a binding even though its target package is still built.
func externalBinding(files []*source, flags []string) (string, error) {
	for _, f := range files {
		path := originalPath(f.path, f.data)
		if filepath.Base(path) != "bind.go" {
			continue
		}
		overlay, err := OverlayFiles(flags)
		if err != nil {
			return "", err
		}
		for virtual, actual := range overlay {
			if filepath.Base(virtual) == virtualBinding && actual == path {
				return f.path, nil
			}
		}
	}
	return "", nil
}
