package aop

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strconv"
)

// Keep binary imports shared between the target and the source of each
// imported advice. Export data alone does not contain the Point accesses.
type dependencies struct {
	types.Importer
	archives map[string]string
	listed   map[string]*listedPackage
	source   map[string]*unit
	flags    []string
	dir      string
}

func newDependencies(fset *token.FileSet, archives, aliases map[string]string) *dependencies {
	return &dependencies{Importer: archiveImporter(fset, archives, aliases), archives: archives,
		listed: make(map[string]*listedPackage), source: make(map[string]*unit)}
}

func (d *dependencies) Import(path string) (*types.Package, error) {
	if u := d.source[path]; u != nil {
		return u.pkg, nil
	}
	return d.Importer.Import(path)
}

func (d *dependencies) add(pkgs []listedPackage) {
	for i := range pkgs {
		p := &pkgs[i]
		d.listed[p.ImportPath] = p
		if p.Export != "" && d.archives[p.ImportPath] == "" {
			d.archives[p.ImportPath] = p.Export
		}
	}
}

func (u *unit) loadAdvice(targets []*target) error {
	advice := make(map[string]bool)
	add := func(hooks []hook) {
		for _, h := range hooks {
			if h.fn != nil && h.fn.Pkg() != u.pkg {
				advice[h.fn.Pkg().Path()] = true
			}
		}
	}
	for _, t := range targets {
		add(t.hooks)
		for _, a := range t.annotations {
			if a.spec != nil && a.spec.Pkg() != u.pkg {
				advice[a.spec.Pkg().Path()] = true
			} else {
				add(u.specs[a.spec])
			}
		}
	}
	if len(advice) == 0 {
		return nil
	}
	d := u.deps
	var missing []string
	for _, pkg := range u.pkg.Imports() {
		if d.listed[pkg.Path()] == nil && pkg.Path() != "unsafe" {
			missing = append(missing, pkg.Path())
		}
	}
	if len(missing) > 0 {
		pkgs, err := listPackages(d.dir, d.flags, missing...)
		if err != nil {
			return err
		}
		d.add(pkgs)
	}
	// A named type must have one identity in the entire import graph. If
	// package B exposes a type from advice package A, check B from source
	// against that same A, even when B itself supplies no advice.
	visited := map[string]bool{}
	var visit func(string) error
	visit = func(path string) error {
		if visited[path] || path == "unsafe" || path == "C" {
			return nil
		}
		visited[path] = true
		p := d.listed[path]
		if p == nil {
			return fmt.Errorf("missing package information for %s", path)
		}
		needed := advice[path]
		for _, dep := range p.Imports {
			if err := visit(dep); err != nil {
				return err
			}
			if d.source[dep] != nil {
				needed = true
			}
		}
		if !needed {
			return nil
		}
		files, err := p.sources()
		if err != nil {
			return err
		}
		owner := &unit{fset: u.fset, files: files}
		if err := owner.check(path, d); err != nil {
			return err
		}
		if advice[path] {
			if _, err := owner.collect(); err != nil {
				return err
			}
		}
		d.source[path] = owner
		return nil
	}
	for _, pkg := range u.pkg.Imports() {
		if err := visit(pkg.Path()); err != nil {
			return err
		}
	}
	return nil
}

func (u *unit) publicImports(path string, flags []string) error {
	var imports []string
	for _, f := range u.files {
		for _, spec := range f.syntax.Imports {
			name, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if name != "unsafe" && name != "C" && !slices.Contains(imports, name) {
				imports = append(imports, name)
			}
		}
	}
	if len(imports) == 0 {
		return fmt.Errorf("no public imports for %s", path)
	}
	pkgs, err := listPackages("", flags, imports...)
	if err != nil {
		return err
	}
	d := newDependencies(u.fset, map[string]string{}, nil)
	d.flags = flags
	d.add(pkgs)
	u.deps = d
	return u.typecheck(path)
}
