package aopcompiler

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

type annotation struct {
	typ                                types.Type
	spec                               *types.Var
	value                              *provider
	mode                               string
	pos                                token.Pos
	patterns, excluded                 []string
	required, requireContext, override bool
}

func annotationType(t types.Type) bool {
	_, namedType := types.Unalias(t).(*types.Named)
	_, iface := t.Underlying().(*types.Interface)
	return namedType && !iface
}

func (u *unit) definitions(used map[*ast.Ident]bool) error {
	u.specs = map[*types.Var][]hook{}
	u.exports = nil
	for _, file := range u.files {
		for _, decl := range file.syntax.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, raw := range gen.Specs {
				v := raw.(*ast.ValueSpec)
				if len(v.Names) != 1 || len(v.Values) != 1 || v.Names[0].Name == "_" {
					continue
				}
				c, ok := ast.Unparen(v.Values[0]).(*ast.CallExpr)
				if !ok || u.marker(callee(c.Fun)) != "Annotate" {
					continue
				}
				id := callee(c.Fun)
				used[id] = true
				obj := u.info.Defs[v.Names[0]].(*types.Var)
				if !named(obj.Type(), RuntimePath, "AnnotationSpec") || !annotationType(u.info.Instances[id].TypeArgs.At(0)) || len(c.Args) == 0 || c.Ellipsis.IsValid() {
					return u.errorf(c.Pos(), "Annotate requires a named non-interface type and static hooks")
				}
				for _, arg := range c.Args {
					h, err := u.hookExpr(file, arg, used)
					if err != nil {
						return u.errorf(arg.Pos(), "%v", err)
					}
					for i := range h.options {
						opt := &h.options[i]
						if obj.Exported() && opt.kind != optConst {
							if opt.prov == nil {
								opt.prov = opt.original
								opt.fn = nil
							}
							opt.prov.owner = u.pkg
							opt.prov.name = fmt.Sprintf("HF_AOP_Provider_%s_%d_%d", obj.Name(), len(u.specs[obj]), i)
							u.exports = append(u.exports, opt.prov)
						}
						if opt.prov != nil {
							opt.prov.spec = v
						}
					}
					u.specs[obj] = append(u.specs[obj], h)
				}
			}
		}
	}
	return nil
}

func (u *unit) attachment(file *source, v *ast.ValueSpec, expr ast.Expr, used map[*ast.Ident]bool) (*annotation, error) {
	c, ok := ast.Unparen(expr).(*ast.CallExpr)
	if !ok || len(c.Args) != 1 {
		return nil, nil
	}
	id := callee(c.Fun)
	mode := u.marker(id)
	a := &annotation{mode: mode, pos: c.Pos(), value: &provider{file: file, spec: v, call: c, expr: c.Args[0]}}
	switch mode {
	case "Tag":
		a.typ = u.info.Instances[id].TypeArgs.At(0)
	case "With", "WithFunc", "WithMetaFunc":
		sel, ok := ast.Unparen(c.Fun).(*ast.SelectorExpr)
		if !ok || !named(u.info.TypeOf(sel.X), RuntimePath, "AnnotationSpec") {
			return nil, nil
		}
		ref := callee(sel.X)
		obj, ok := u.info.Uses[ref].(*types.Var)
		if !ok || obj.Pkg() == nil || obj.Parent() != obj.Pkg().Scope() || !named(obj.Type(), RuntimePath, "AnnotationSpec") {
			return nil, u.errorf(c.Pos(), "expected package-level annotation spec")
		}
		used[ref] = true
		a.spec = obj
		a.typ = types.Unalias(obj.Type()).(*types.Named).TypeArgs().At(0)
		if mode != "With" && u.isNilExpr(c.Args[0]) {
			return nil, u.errorf(c.Pos(), "nil annotation provider")
		}
	default:
		return nil, nil
	}
	if err := u.checkEmittedType(a.typ); err != nil {
		return nil, err
	}
	if !annotationType(a.typ) {
		return nil, u.errorf(c.Pos(), "annotation requires named non-interface type")
	}
	used[id] = true
	return a, nil
}

// Reject conflicts at each level before applying explicit overrides.
func (u *unit) expand(t *target) error {
	var merged []*annotation
	for i, a := range t.annotations {
		for _, prev := range t.annotations[:i] {
			if types.Identical(a.typ, prev.typ) && (len(a.patterns) == 0) == (len(prev.patterns) == 0) {
				return u.errorf(a.pos, "duplicate annotation %s", a.typ)
			}
		}
		j := slices.IndexFunc(merged, func(b *annotation) bool { return types.Identical(a.typ, b.typ) })
		if j < 0 {
			merged = append(merged, a)
			continue
		}
		if a.required && len(a.patterns) > 0 || merged[j].required && len(merged[j].patterns) > 0 {
			return u.errorf(a.pos, "cannot override a required annotation")
		}
		if len(a.patterns) == 0 {
			merged[j] = a
		}
		merged[j].override = true
	}
	t.annotations = merged
	for _, a := range merged {
		if a.requireContext && !hasContext(t.sig) {
			return u.errorf(a.pos, "BindWithContext requires first parameter to be context.Context")
		}
		if a.spec == nil {
			continue
		}
		owner := u
		if a.spec.Pkg() != u.pkg {
			owner = u.deps.source[a.spec.Pkg().Path()]
		}
		if owner == nil || len(owner.specs[a.spec]) == 0 {
			return u.errorf(a.pos, "missing Annotate definition for %s", a.spec.Name())
		}
		for _, h := range owner.specs[a.spec] {
			h.ann = a
			h.pos = a.pos
			h.patterns = a.patterns
			h.excluded = a.excluded
			if owner != u {
				if h.fn.Pkg() != owner.pkg {
					return u.errorf(a.pos, "imported annotation advice must be declared in its defining package")
				}
				h.name = owner.pkg.Name() + "." + h.fn.Name()
			}
			t.hooks = append(t.hooks, h)
		}
	}
	return nil
}

func (a *annotation) detail() string {
	source := "explicit"
	if len(a.patterns) > 0 {
		source = "match=" + strings.Join(a.patterns, "|")
	} else if a.override {
		source = "explicit overrides Match"
	}
	return fmt.Sprintf("annotation=%s (%s)", a.typ, source)
}

// A private advice function stays private in source. Its defining package
// supplies a compiler-only alias for consumers of exported specs.
func bridgeName(fn *types.Func) string { return "HF_AOP_Advice_" + fn.Name() }
func (u *unit) bridges() []*types.Func {
	var out []*types.Func
	for _, name := range u.pkg.Scope().Names() {
		v, ok := u.pkg.Scope().Lookup(name).(*types.Var)
		if !ok || !v.Exported() {
			continue
		}
		for _, h := range u.specs[v] {
			if h.fn.Pkg() == u.pkg && !h.fn.Exported() && !slices.Contains(out, h.fn) {
				out = append(out, h.fn)
			}
		}
	}
	return out
}

func (w *wrapper) annotationExpr(a *annotation, lazy bool) string {
	expr := a.value.name
	switch a.mode {
	case "WithFunc":
		expr += "()"
	case "WithMetaFunc":
		expr += "(" + w.metaLiteral() + ")"
	}
	if lazy {
		return fmt.Sprintf("%s.LazyOf(func() %s {return %s})", w.importAs(RuntimePath), w.typeName(a.typ), expr)
	}
	return expr
}
