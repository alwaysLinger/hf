package aopcompiler

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

// typeSuggestion formats a copy-pasteable accessor suggestion in the aspect
// file's own lexical scope, or explains why the target type is not directly visible.
func (u *unit) typeSuggestion(call *ast.CallExpr, op string, actual types.Type) string {
	var file *source
	for _, f := range u.files {
		if call.Pos() >= f.syntax.Pos() && call.Pos() <= f.syntax.End() {
			file = f
			break
		}
	}
	expr, err := u.formatTypeInScope(call.Pos(), file, actual)
	if err != nil {
		if unaliased := types.Unalias(actual); unaliased != actual {
			if alt, altErr := u.formatTypeInScope(call.Pos(), file, unaliased); altErr == nil {
				expr, err = alt, nil
			}
		}
	}
	if err != nil {
		return err.Error()
	}
	var prefix string
	base, _ := unwrapInstantiation(call.Fun)
	if sel, ok := base.(*ast.SelectorExpr); ok {
		if id, ok := ast.Unparen(sel.X).(*ast.Ident); ok {
			prefix = id.Name + "."
		}
	}
	return fmt.Sprintf("use %s%s[%s]", prefix, op, expr)
}

func (u *unit) formatTypeInScope(pos token.Pos, file *source, actual types.Type) (string, error) {
	scope := u.pkg.Scope().Innermost(pos)
	aliases := make(map[*types.Package]string)
	lookup := func(name string) types.Object {
		if scope == nil {
			return nil
		}
		_, obj := scope.LookupParent(name, pos)
		return obj
	}
	if err := walkType(actual, func(cur types.Type) error {
		switch x := cur.(type) {
		case *types.TypeParam:
			return fmt.Errorf("type depends on target type parameter %s; bind an exact generic instance", x.Obj().Name())
		case *types.Basic:
			if x.Kind() == types.Invalid || x.Kind() == types.UnsafePointer {
				return nil
			}
			if lookup(x.Name()) != types.Universe.Lookup(x.Name()) {
				return fmt.Errorf("predeclared type %s is shadowed at this call", x.Name())
			}
			return nil
		case *types.Struct:
			for f := range x.Fields() {
				if !f.Exported() && f.Pkg() != nil && f.Pkg() != u.pkg {
					return fmt.Errorf("anonymous struct has unexported field %s in %s", f.Name(), f.Pkg().Path())
				}
			}
			return nil
		case *types.Interface:
			for m := range x.ExplicitMethods() {
				if !m.Exported() && m.Pkg() != nil && m.Pkg() != u.pkg {
					return fmt.Errorf("anonymous interface has unexported method %s in %s", m.Name(), m.Pkg().Path())
				}
			}
			return nil
		case interface{ Obj() *types.TypeName }:
			obj := x.Obj()
			pkg := obj.Pkg()
			if pkg == nil {
				if lookup(obj.Name()) != types.Universe.Lookup(obj.Name()) {
					return fmt.Errorf("predeclared type %s is shadowed at this call", obj.Name())
				}
				return nil
			}
			if pkg == u.pkg {
				if lookup(obj.Name()) != obj {
					return fmt.Errorf("local type %s is shadowed at this call", obj.Name())
				}
				return nil
			}
			if !obj.Exported() {
				return fmt.Errorf("type %s is unexported in %s", obj.Name(), pkg.Path())
			}
			if _, ok := aliases[pkg]; ok {
				return nil
			}
			imported, shadowed := false, false
			if file != nil {
				for _, spec := range file.syntax.Imports {
					imp := u.info.PkgNameOf(spec)
					if imp == nil || imp.Name() == "_" || imp.Imported() != pkg {
						continue
					}
					imported = true
					if imp.Name() == "." {
						if lookup(obj.Name()) == obj {
							aliases[pkg] = "."
							return nil
						}
						shadowed = true
						continue
					}
					if lookup(imp.Name()) == imp {
						aliases[pkg] = imp.Name()
						return nil
					}
					shadowed = true
				}
			}
			if imported && shadowed {
				return fmt.Errorf("import of %s is shadowed at this call", pkg.Path())
			}
			return fmt.Errorf("import %q to reference %s.%s", pkg.Path(), pkg.Name(), obj.Name())
		}
		return nil
	}); err != nil {
		return "", err
	}
	return types.TypeString(actual, func(pkg *types.Package) string {
		if pkg == u.pkg {
			return ""
		}
		if name := aliases[pkg]; name != "." {
			return name
		}
		return ""
	}), nil
}
