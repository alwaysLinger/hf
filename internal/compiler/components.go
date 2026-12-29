package compiler

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/mod/module"
)

func belowModules(root, dir string) bool {
	rel, err := filepath.Rel(root, dir)
	return err == nil && (rel == "modules" || strings.HasPrefix(filepath.ToSlash(rel), "modules/"))
}

// Follow only marked imports reachable from active application packages.
// Explicit roots keep their duplicate checks. Shared dependencies (including
// a direct root reached again through another component) are scanned once.
// The Go build graph has already rejected import cycles and excluded inactive files.
func components(root string, units []unit) (map[string]string, error) {
	origins := map[string]string{}
	available := make(map[string]unit, len(units))
	var pending []unit
	for _, u := range units {
		available[u.ImportPath] = u
		if belowModules(root, u.Dir) {
			pending = append(pending, u)
		}
	}
	for len(pending) != 0 {
		u := pending[0]
		pending = pending[1:]
		local := belowModules(root, u.Dir)
		seen := map[string]bool{}
		for _, file := range u.GoFiles {
			path := filepath.Join(u.Dir, file)
			fs := token.NewFileSet()
			f, err := parser.ParseFile(fs, path, nil, parser.ParseComments|parser.ImportsOnly)
			if err != nil {
				return nil, err
			}
			for _, d := range f.Decls {
				g, ok := d.(*ast.GenDecl)
				if !ok || g.Tok != token.IMPORT || g.Doc == nil {
					continue
				}
				for _, c := range g.Doc.List {
					if c.Text != marker+"component" {
						continue
					}
					rel := filepath.Join(u.ImportPath, file)
					if local {
						rel, _ = filepath.Rel(root, path)
					}
					source := filepath.ToSlash(rel) + ":" + strconv.Itoa(fs.Position(c.Pos()).Line)
					if len(g.Specs) != 1 {
						return nil, fmt.Errorf("%s: component requires one blank import", source)
					}
					spec := g.Specs[0].(*ast.ImportSpec)
					id, e := strconv.Unquote(spec.Path.Value)
					if e != nil || spec.Name == nil || spec.Name.Name != "_" || module.CheckImportPath(id) != nil {
						return nil, fmt.Errorf("%s: component requires one blank import", source)
					}
					if prev, ok := origins[id]; ok {
						if !local && !seen[id] {
							seen[id] = true
							continue
						}
						return nil, fmt.Errorf("%s: duplicate component %s, first %s", source, id, prev)
					}
					dep, ok := available[id]
					if !ok || dep.Dir == "" {
						return nil, fmt.Errorf("%s: missing component %s", source, id)
					}
					if belowModules(root, dep.Dir) {
						return nil, fmt.Errorf("%s: component %s is already scanned under modules/", source, id)
					}
					seen[id] = true
					origins[id] = source
					pending = append(pending, dep)
				}
			}
		}
	}
	return origins, nil
}

// Bindings name a package-local interface (or alias to an imported contract).
// Store the canonical type to make aliases and imports resolve identically.
func (a *item) contract(pkg *types.Package) error {
	if len(a.Arguments) == 2 && a.Arguments[1] == "separate" {
		a.Separate = true
	} else if len(a.Arguments) != 1 {
		return fmt.Errorf("bind requires one exported interface and optional separate")
	}
	if !token.IsExported(a.Arguments[0]) {
		return fmt.Errorf("bind requires one exported interface")
	}
	obj, ok := pkg.Scope().Lookup(a.Arguments[0]).(*types.TypeName)
	if !ok {
		return fmt.Errorf("unknown interface %s", a.Arguments[0])
	}
	t, ok := types.Unalias(obj.Type()).(*types.Named)
	if !ok || t.TypeParams().Len() != 0 || !t.Obj().Exported() {
		return fmt.Errorf("bind requires a named, exported, non-generic interface")
	}
	iface, ok := t.Underlying().(*types.Interface)
	if !ok || !iface.IsMethodSet() || iface.NumMethods() == 0 {
		return fmt.Errorf("bind requires a nonempty interface")
	}
	if types.IsInterface(a.typ) || !types.Implements(a.typ, iface) {
		return fmt.Errorf("%s does not implement %s", key(a.typ), key(t))
	}
	a.bound = t
	a.Binding = key(t)
	return nil
}
