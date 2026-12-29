package main

import (
	"go/ast"
	"go/types"
)

// guard is a local lint pass. No external package is loaded. Ignore unrelated
// type errors (including references to not-yet-generated code) here; only the
// Go compiler can certify the full package after generation.
func (s *source) guard(root *provider, ops []operation, strict bool) error {
	info := &types.Info{
		Uses:       map[*ast.Ident]types.Object{},
		Defs:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	cfg := types.Config{Error: func(error) {}}
	pkg, _ := cfg.Check("hfgen/local", s.fset, s.files, info)
	raw := pkg.Scope().Lookup(base(root.result))
	if raw == nil {
		return s.at(root.fn, "missing local type %s", root.result)
	}
	protected := map[types.Object]string{}
	for _, op := range ops {
		if len(op.hooks) == 0 {
			continue
		}
		f := s.methods[base(root.result)][op.name]
		protected[info.Defs[f.Name]] = op.name
	}
	ctors := map[types.Object]bool{}
	for _, p := range s.providers {
		if base(p.result) == raw.Name() {
			ctors[info.Defs[p.fn.Name]] = true
		}
	}

	for _, file := range s.files {
		for _, decl := range file.Decls {
			var receiver *ast.FieldList
			var ctor bool
			if f, ok := decl.(*ast.FuncDecl); ok {
				receiver = f.Recv
				ctor = ctors[info.Defs[f.Name]]
				if strict && receiver != nil && base(typeName(receiver.List[0].Type)) == raw.Name() {
					if err := s.strictReceiver(f, info); err != nil {
						return err
					}
				}
			}
			var err error
			ast.Inspect(decl, func(n ast.Node) bool {
				if n == nil || n == receiver || err != nil {
					return false
				}
				switch x := n.(type) {
				case *ast.Ident:
					obj := info.Uses[x]
					if obj == nil {
						return true
					}
					if ctors[obj] {
						err = s.at(x, "raw constructor %s bypasses service interception; use the generated factory", obj.Name())
					}
					if obj == raw && !ctor {
						err = s.at(x, "raw type %s bypasses service interception; inject the service interface", raw.Name())
					}
				case *ast.SelectorExpr:
					if sel := info.Selections[x]; sel != nil {
						if method, ok := protected[sel.Obj()]; ok {
							err = s.at(x, "raw call or self-call to %s.%s bypasses the decorator", raw.Name(), method)
						}
					}
				}
				return err == nil
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// strictReceiver applies to every method on the protected implementation,
// including unannotated methods. It checks lexical uses, not pointer escape.
// Closure captures are visited and local variables with the same name are
// distinguished by object identity. A local alias is conservatively rejected.
func (s *source) strictReceiver(f *ast.FuncDecl, info *types.Info) error {
	r := f.Recv.List[0]
	if len(r.Names) == 0 || r.Names[0].Name == "_" || f.Body == nil {
		return nil
	}
	obj := info.Defs[r.Names[0]]
	if obj == nil {
		return s.at(f, "strict: cannot resolve receiver of %s", f.Name)
	}
	selectors := map[*ast.Ident]bool{}
	for n := range ast.Preorder(f.Body) {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := ast.Unparen(x.X).(*ast.Ident); ok {
				selectors[id] = true
			}
		case *ast.Ident:
			if info.Uses[x] == obj && !selectors[x] {
				return s.at(x, "strict: raw receiver %s used as a value in %s; pass a decorated service instead", x.Name, f.Name)
			}
		}
	}
	return nil
}
