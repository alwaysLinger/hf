package aopcompiler

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/hyperf/hf/internal/aopcomments"
)

const (
	internalTestRuntime = "zz_hf_aop_rt_internal_test.go"
	externalTestRuntime = "zz_hf_aop_rt_test.go"
)

// Let cmd/go select the files, including platform constraints, cgo and
// dependencies imported only from tests. No project source is rewritten.
func (o *Overlay) runtimeImports(dir string, flags, patterns []string, tests bool) error {
	patterns, err := o.namedBindings(dir, patterns)
	if err != nil {
		return err
	}
	flags, err = o.Flags(flags)
	if err != nil {
		return err
	}
	// -coverpkg selects from the union of these dependencies. Its patterns
	// are not extra build roots, even when several test binaries are built.
	opts := []string{"-e", "-deps", "-json=Dir,Name,ImportPath,Module,DepOnly,ForTest,GoFiles,CgoFiles,TestGoFiles,XTestGoFiles"}
	if tests {
		opts = append(opts, "-test")
	}
	data, err := goList(dir, flags, patterns, opts...)
	if err != nil {
		return err
	}
	pkgs, err := decodePackages(dir, flags, data)
	if err != nil {
		return err
	}
	generated := make(map[string]bool)
	for _, p := range pkgs {
		named := p.ImportPath == "command-line-arguments"
		if p.Dir == "" || p.Name == "" {
			continue
		}
		basePath, _, _ := strings.Cut(p.ImportPath, " [")
		if p.ForTest != "" && (basePath == p.ForTest || basePath == p.ForTest+"_test") {
			continue
		}
		if runtimePackage(basePath) {
			continue
		}
		// The test driver is a synthetic main package stored in GOCACHE.
		if p.Name == "main" && strings.HasSuffix(p.ImportPath, ".test") && len(p.GoFiles) == 1 && filepath.IsAbs(p.GoFiles[0]) {
			continue
		}
		if named {
			o.namedDir = p.Dir
		} else if !p.local {
			if p.Module != nil {
				o.nonlocal = append(o.nonlocal, basePath)
			}
			continue
		}
		add := func(pkg, name string, files []string) error {
			// The same directory can supply different file sets to a test
			// variant, its dependencies and an explicit file list. Only
			// deduplicate the generated imports, never a negative result.
			needed, err := o.needsRuntime(p.Dir, files)
			if err != nil || !needed {
				return err
			}
			// A same-directory dependency may be listed before or after
			// the named files, depending on which file imports it.
			if named && slices.ContainsFunc(pkgs, func(dep listedPackage) bool {
				return dep.DepOnly && dep.Dir == p.Dir
			}) {
				name = "named_" + name
			}
			target := filepath.Join(p.Dir, name)
			if !generated[target] {
				if err := o.runtimeFile(target, pkg, named); err != nil {
					return err
				}
				generated[target] = true
			}
			// A Go command given explicit files ignores other directory
			// entries, even virtual ones. Keep the same spelling of the dir.
			if named {
				o.NamedFiles = append(o.NamedFiles, filepath.Join(filepath.Dir(patterns[0]), name))
			}
			return nil
		}
		if !p.bound {
			if err := add(p.Name, virtualRuntime, slices.Concat(p.GoFiles, p.CgoFiles)); err != nil {
				return err
			}
		}
		if tests && !p.DepOnly {
			if !p.bound {
				if err := add(p.Name, internalTestRuntime, p.TestGoFiles); err != nil {
					return err
				}
			}
			if err := add(p.Name+"_test", externalTestRuntime, p.XTestGoFiles); err != nil {
				return err
			}
		}
	}
	return nil
}

// DependencyPaths returns exceptions to the proxy's import-path scope.
// Resolve ownership before cmd/go stages overlay, coverage or cgo inputs.
func (o *Overlay) DependencyPaths(module, root string) ([]string, error) {
	var paths []string
	for _, path := range o.nonlocal {
		if strings.HasPrefix(path, module+"/") {
			paths = append(paths, path)
		}
	}
	if o.namedDir != "" {
		dir, err := filepath.EvalSymlinks(o.namedDir)
		if err != nil {
			return nil, err
		}
		local, err := ownsDirectory(root, dir)
		if err != nil {
			return nil, err
		}
		if !local {
			paths = append(paths, "command-line-arguments")
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

// Explicit Go file lists ignore virtual files in the same directory.
// Attach an active external binding when at least one listed file belongs to
// that bound package under the active build constraints, without pulling in
// unselected files from the directory.
func (o *Overlay) namedBindings(dir string, patterns []string) ([]string, error) {
	if len(o.bound) == 0 || len(patterns) == 0 || !strings.HasSuffix(patterns[0], ".go") {
		return patterns, nil
	}
	resolve := func(path string) string {
		if !filepath.IsAbs(path) && dir != "" {
			return filepath.Join(dir, path)
		}
		return path
	}
	fileDir := filepath.Dir(patterns[0])
	absDir, err := filepath.Abs(resolve(fileDir))
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(absDir)
	if err != nil {
		return patterns, nil
	}
	idx := slices.IndexFunc(o.bound, func(b boundPackage) bool { return os.SameFile(b.info, info) })
	if idx < 0 {
		return patterns, nil
	}
	target := o.bound[idx]
	if !slices.ContainsFunc(patterns, func(name string) bool {
		return strings.HasSuffix(name, ".go") && target.containsFile(resolve(name))
	}) {
		return patterns, nil
	}
	if absDir != target.dir {
		for _, name := range []string{virtualBinding, virtualRuntime} {
			dst := filepath.Join(absDir, name)
			if err := o.checkVirtualFile(dst); err != nil {
				return nil, err
			}
			o.Replace[dst] = o.Replace[filepath.Join(target.dir, name)]
		}
	}
	o.NamedBound = true
	o.NamedFiles = append(o.NamedFiles, filepath.Join(fileDir, virtualBinding), filepath.Join(fileDir, virtualRuntime))
	return append(slices.Clone(patterns), o.NamedFiles...), nil
}

func (b boundPackage) containsFile(path string) bool {
	base := filepath.Base(path)
	if slices.Contains(b.files, base) {
		return true
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	for _, f := range b.files {
		if strings.EqualFold(f, base) {
			if target, err := os.Stat(filepath.Join(b.dir, f)); err == nil && os.SameFile(target, info) {
				return true
			}
		}
	}
	return false
}

func (o *Overlay) checkVirtualFile(path string) error {
	if _, err := os.Lstat(path); err == nil || o.Replace[path] != "" {
		return fmt.Errorf("refusing to shadow %s", path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (o *Overlay) runtimeFile(path, pkg string, named bool) error {
	if err := o.checkVirtualFile(path); err != nil {
		return err
	}
	if err := o.ensureTempDir(); err != nil {
		return err
	}
	backing := filepath.Join(o.tmp, fmt.Sprintf("runtime%d.go", len(o.Replace)))
	var data []byte
	if named {
		// Explicit files ignore tags. Do not let a script's import enter
		// the ordinary package that the script imports from this directory.
		data = []byte("//go:build ignore\n\n")
	}
	data = fmt.Appendf(data, "package %s\nimport _ %q\n", pkg, RuntimePath+"/runtime")
	if err := os.WriteFile(backing, data, 0600); err != nil {
		return err
	}
	o.Replace[path] = backing
	return nil
}

// Importing aop for Point types alone does not require a wrapper. Ignore
// unrelated functions called Weave, string literals and snapshot comments.
func (o *Overlay) needsRuntime(dir string, names []string) (bool, error) {
	for _, name := range names {
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			return false, err
		}
		if !marked(data) {
			continue
		}
		file := source{path: path, data: data}
		if err := file.parse(token.NewFileSet()); err != nil {
			return false, err
		}
		ignored, err := aopcomments.Filter(file.syntax)
		if err != nil {
			return false, fmt.Errorf("%s: %w", path, err)
		}
		if o.requiresWrapper(file.syntax, ignored) {
			return true, nil
		}
	}
	return false, nil
}

// Imports and legacy directives enable validation even when this file
// does not need a runtime import.
func (o *Overlay) requiresWrapper(f *ast.File, ignored map[*ast.Comment]bool) bool {
	for _, g := range f.Comments {
		for _, c := range g.List {
			if ignored[c] {
				continue
			}
			kind, _ := aopcomments.Split(c.Text)
			switch kind {
			case "annotation":
				o.UsesAOP = true
				return true
			case "before", "aspect", "after", "repeat":
				o.UsesAOP = true
			}
		}
	}
	for _, imp := range f.Imports {
		if path, _ := strconv.Unquote(imp.Path.Value); path != RuntimePath {
			continue
		}
		o.UsesAOP = true
		alias := "aop"
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		if hasBinding(f, alias) {
			return true
		}
	}
	return false
}

func hasBinding(f *ast.File, alias string) bool {
	for _, call := range bindingCalls(f) {
		fn, _ := unwrapInstantiation(call.Fun)
		if sel, ok := fn.(*ast.SelectorExpr); ok {
			id, ok := sel.X.(*ast.Ident)
			if !ok || id.Name != alias {
				continue
			}
			fn = sel.Sel
		} else if alias != "." {
			continue
		}
		id, ok := fn.(*ast.Ident)
		if !ok {
			continue
		}
		switch id.Name {
		case "Weave", "OnAnnotation":
			return true
		case "Require":
			// Only Require(Weave(...), ...) needs the new runtime.
			// Injecting it for Require(Bind(...)) would obscure the
			// migration diagnostic with a missing-package error.
			for _, arg := range call.Args {
				rule, ok := ast.Unparen(arg).(*ast.CallExpr)
				if !ok {
					continue
				}
				if name := callee(rule.Fun); name != nil && name.Name == "Weave" {
					return true
				}
			}
		}
	}
	return false
}
