package aopcompiler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/build"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/module"
)

const (
	virtualBinding = "zz_hf_aop_bind.go"
	virtualRuntime = "zz_hf_aop_rt.go"
)

type boundPackage struct {
	dir   string
	info  fs.FileInfo
	files []string
}

// Overlay describes the files passed to cmd/go. No project or dependency
// sources are edited. Close discards only this invocation's temporary files.
type Overlay struct {
	Replace        map[string]string
	NamedFiles     []string `json:"-"`
	NamedBound     bool     `json:"-"`
	UsesAOP        bool     `json:"-"`
	HasToolExec    bool     `json:"-"`
	namedDir       string
	nonlocal       []string
	runtimeChecked map[string]bool
	targets        []string
	bound          []boundPackage
	original       map[string]string
	root, tmp      string
}

func (o *Overlay) ensureTempDir() error {
	if o.tmp != "" {
		return nil
	}
	var err error
	o.tmp, err = os.MkdirTemp("", "hf-aop-overlay-")
	return err
}

func (o *Overlay) Close() {
	if o.tmp != "" {
		os.RemoveAll(o.tmp)
	}
}

func (o *Overlay) Targets() []string   { return o.targets }
func (o *Overlay) BindingRoot() string { return o.root }

type goEnv struct{ GOWORK, GOMOD, GOMODCACHE, GOFLAGS string }

func bindingEnv(dir, work string) (goEnv, error) {
	var env goEnv
	cmd := exec.Command("go", "env", "-json", "GOWORK", "GOMOD", "GOMODCACHE", "GOFLAGS")
	cmd.Dir = dir
	if work != "" {
		cmd.Env = append(cmd.Environ(), "GOWORK="+work)
	}
	raw, err := cmd.Output()
	if err != nil {
		return env, err
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return env, err
	}
	return env, nil
}

// BindingRoots returns the directories to watch and inspect. An implicit
// parent workspace must not change the application's binding policy. An
// explicitly selected workspace may supply bindings for a member module.
func BindingRoots(dir, work string) ([]string, error) {
	env, err := bindingEnv(dir, work)
	if err != nil {
		return nil, err
	}
	return env.bindingRoots(work), nil
}

func (env goEnv) bindingRoots(work string) []string {
	var roots, resolved []string
	add := func(file string) {
		dir := filepath.Dir(file)
		phys := dir
		if p, err := filepath.EvalSymlinks(dir); err == nil {
			phys = p
		}
		if !slices.Contains(resolved, phys) {
			roots = append(roots, dir)
			resolved = append(resolved, phys)
		}
	}
	if env.GOMOD != "" && env.GOMOD != os.DevNull {
		add(env.GOMOD)
	}
	if env.GOWORK != "" && env.GOWORK != "off" && (len(roots) == 0 || work != "") {
		add(env.GOWORK)
	}
	return roots
}

// One build has one binding tree, including files excluded by build tags.
// Never silently drop mandatory rules by choosing one tree over another.
func walkBindingRoots(roots []string, visit func(path, file string) error) (string, error) {
	var selected string
	for _, root := range roots {
		err := walkBindings(root, func(path, file string) error {
			if selected != "" && selected != root {
				return fmt.Errorf("aop: conflicting .hf/aop bindings in %s and %s; consolidate the rules or set GOWORK=off", selected, root)
			}
			selected = root
			if visit == nil {
				return nil
			}
			return visit(path, file)
		})
		if err != nil {
			return "", err
		}
	}
	return selected, nil
}

// ValidateBindingRoot checks the entire binding tree, including inactive paths.
func ValidateBindingRoot(dir string) error {
	roots, err := BindingRoots(dir, os.Getenv("GOWORK"))
	if err != nil {
		return err
	}
	_, err = walkBindingRoots(roots, nil)
	return err
}

// Lstat the two parents individually. WalkDir does not follow symlinks
// below its root, but it cannot detect links higher up in the path.
func walkBindings(root string, visit func(path, file string) error) error {
	if root == "" {
		return nil
	}
	linkError := func(path string) error {
		return fmt.Errorf("aop: %s: symlink not allowed; use a real directory or file", path)
	}
	for _, part := range []string{".hf", "aop"} {
		root = filepath.Join(root, part)
		info, err := os.Lstat(root)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return linkError(root)
		}
		if !info.IsDir() {
			return fmt.Errorf("aop: %s: expected a directory", root)
		}
	}
	return filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return linkError(file)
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
		if visit == nil {
			return nil
		}
		return visit(path, file)
	})
}

// HashBindings includes the ordered target paths and complete rule sources in
// the binding directory (used by hf dev to watch all rule edits).
func HashBindings(w io.Writer, root string) error {
	return walkBindings(root, func(path, file string) error {
		return hashBindingFile(w, path, file)
	})
}

// HashSelectedBindings digests only the active target rules selected for this
// build so edits to build-tag-excluded rules keep the Go build cache warm.
func HashSelectedBindings(w io.Writer, root string, targets []string) error {
	if root == "" || len(targets) == 0 {
		return nil
	}
	want := make(map[string]bool, len(targets))
	for _, path := range targets {
		if path != "command-line-arguments" {
			want[path] = true
		}
	}
	if len(want) == 0 {
		return nil
	}
	if err := walkBindings(root, func(path, file string) error {
		if !want[path] {
			return nil
		}
		delete(want, path)
		return hashBindingFile(w, path, file)
	}); err != nil {
		return err
	}
	for _, missing := range slices.Sorted(maps.Keys(want)) {
		return fmt.Errorf("aop: missing selected binding %s", missing)
	}
	return nil
}

func hashBindingFile(w io.Writer, path, file string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "bind:%d:%s:%d:%s\n", len(path), path, len(data), data)
	return err
}

// Cross-package analysis must never launch another copy of the proxy.
func goList(dir string, flags, targets []string, options ...string) ([]byte, error) {
	args := slices.Concat([]string{"list", "-toolexec="}, options, flags, targets)
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list %s: %w\n%s", strings.Join(targets, " "), err, strings.TrimSpace(stderr.String()))
	}
	return data, nil
}

// Ask the active Go command for the tags it will apply. HF itself may have
// been built for a different release or architecture. -find avoids imports.
func bindingContext(dir string, flags []string) (*build.Context, error) {
	const format = `{{define "tags"}}[{{range $i, $tag := .}}{{if $i}},{{end}}{{printf "%q" $tag}}{{end}}]{{end}}
{{with context}}{
	"GOOS":"{{.GOOS}}", "GOARCH":"{{.GOARCH}}", "Compiler":"{{.Compiler}}", "CgoEnabled":{{.CgoEnabled}},
	"BuildTags":{{template "tags" .BuildTags}},
	"ToolTags":{{template "tags" .ToolTags}},
	"ReleaseTags":{{template "tags" .ReleaseTags}}
}{{end}}`
	data, err := goList(dir, flags, []string{"unsafe"}, "-find", "-f", format)
	if err != nil {
		return nil, err
	}
	var ctx build.Context
	if err := json.Unmarshal(data, &ctx); err != nil {
		return nil, fmt.Errorf("aop: go list context: %w", err)
	}
	return &ctx, nil
}

// NewOverlay prepares the active production files for inspection or building.
func NewOverlay(dir string, flags []string, patterns ...string) (*Overlay, error) {
	return BuildOverlay(dir, flags, patterns, false)
}

// BuildOverlay selects external bindings first, then resolves imports added
// by those bindings. The Go command and its tools share one overlay.
func BuildOverlay(dir string, flags, patterns []string, tests bool) (*Overlay, error) {
	return buildOverlay(dir, flags, patterns, tests, nil)
}

func buildOverlay(dir string, flags, patterns []string, tests bool, roots []string) (*Overlay, error) {
	for _, pattern := range patterns {
		if pattern == "" || strings.HasPrefix(pattern, "-") {
			return nil, fmt.Errorf("expected a Go package pattern, got %q", pattern)
		}
	}
	o, err := bindingOverlay(dir, flags, roots)
	if err != nil {
		return nil, err
	}
	if len(patterns) > 0 && compilerFlag(flags, "-overlay") == "" {
		if err := o.runtimeImports(dir, flags, patterns, tests); err != nil {
			o.Close()
			return nil, err
		}
	}
	return o, nil
}

func bindingOverlay(dir string, flags, roots []string) (*Overlay, error) {
	o := &Overlay{
		Replace:  make(map[string]string),
		original: make(map[string]string),
	}
	if compilerFlag(flags, "-overlay") != "" {
		// The caller has already selected the build's overlay.
		return o, ValidateBindingRoot(dir)
	}
	work := os.Getenv("GOWORK")
	env, err := bindingEnv(dir, work)
	if err != nil {
		return nil, err
	}
	if roots == nil {
		roots = env.bindingRoots(work)
	}
	for arg := range strings.FieldsSeq(env.GOFLAGS) {
		flag := strings.TrimLeft(arg, "'\"-")
		key, _, _ := strings.Cut(flag, "=")
		switch key {
		case "toolexec":
			o.HasToolExec = true
		case "overlay":
			return nil, errors.New("aop: cannot combine GOFLAGS -overlay with HF overlays")
		}
	}
	var ctx *build.Context
	root, err := walkBindingRoots(roots, func(path, file string) error {
		if ctx == nil {
			var err error
			ctx, err = bindingContext(dir, flags)
			if err != nil {
				return err
			}
		}
		ok, err := ctx.MatchFile(filepath.Dir(file), filepath.Base(file))
		if ok {
			o.targets = append(o.targets, path)
		}
		return err
	})
	if err != nil || len(o.targets) == 0 {
		return o, err
	}
	o.UsesAOP = true
	o.root = root
	data, err := goList(dir, flags, o.targets, "-json=Dir,ImportPath,Name,Module,GoFiles,CgoFiles,TestGoFiles")
	if err != nil {
		return nil, err
	}
	if err := o.ensureTempDir(); err != nil {
		return nil, err
	}
	if err := o.resolve(data, env, flags); err != nil {
		o.Close()
		return nil, err
	}
	return o, nil
}

func (o *Overlay) resolve(data []byte, env goEnv, flags []string) error {
	copies := map[string]string{}
	dec := json.NewDecoder(bytes.NewReader(data))
	for _, path := range o.targets {
		var p struct {
			Dir, ImportPath, Name          string
			GoFiles, CgoFiles, TestGoFiles []string
			Module                         *overlayModule
		}
		if err := dec.Decode(&p); err != nil {
			return fmt.Errorf("aop target %s: %w", path, err)
		}
		if p.Module == nil || p.ImportPath != path || p.Dir == "" || p.Name == "" || runtimePackage(path) {
			return fmt.Errorf("unsupported aop target package %q", path)
		}
		// cmd/go rejects overlays inside GOMODCACHE. Reuse one isolated
		// module copy for all selected packages from the same module.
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
				// Pre-module releases have no go.mod in the zip. Expose
				// Go's synthetic .mod without changing the verified copy.
				mod := filepath.Join(dst, "go.mod")
				if _, err := os.Lstat(mod); errors.Is(err, fs.ErrNotExist) {
					if m.source().GoMod == "" {
						return fmt.Errorf("missing go.mod for %s", path)
					}
					o.Replace[mod] = m.source().GoMod
				} else if err != nil {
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
		if err := o.inject(path, p.Name, p.Dir, slices.Concat(p.GoFiles, p.CgoFiles, p.TestGoFiles)); err != nil {
			return err
		}
	}
	if len(copies) == 0 {
		return nil
	}
	return o.replaceModules(copies, env, flags)
}

func (o *Overlay) inject(path, pkg, dir string, files []string) error {
	bind := filepath.Join(dir, virtualBinding)
	if err := o.checkVirtualFile(bind); err != nil {
		return err
	}
	o.Replace[bind] = filepath.Join(o.root, ".hf", "aop", filepath.FromSlash(path), "bind.go")
	if err := o.runtimeFile(filepath.Join(dir, virtualRuntime), pkg); err != nil {
		return err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	o.bound = append(o.bound, boundPackage{dir: dir, info: info, files: files})
	return nil
}

func (o *Overlay) replaceModules(copies map[string]string, env goEnv, flags []string) error {
	if compilerFlag(append(strings.Fields(env.GOFLAGS), flags...), "-modfile") != "" {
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
	cmd := exec.Command("go", append(args, shadow)...)
	cmd.Dir = o.root
	if out, err := cmd.CombinedOutput(); err != nil {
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
	if err := o.ensureTempDir(); err != nil {
		return nil, err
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
	path := compilerFlag(flags, "-overlay")
	if path == "" {
		return nil, nil
	}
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
