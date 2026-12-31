package aopcompiler

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
)

// Preserve the declaration as one initialization step. Even "var x, y = f(), g()"
// lets Go initialize y before x if f depends on a later variable.
func (u *unit) hoist(src *source, entries *[]byte) bool {
	groups := make(map[ast.Spec][]*provider)
	for _, p := range u.providers {
		if p.file == src {
			groups[p.spec] = append(groups[p.spec], p)
		}
	}
	if len(groups) == 0 {
		return false
	}
	for _, decl := range src.syntax.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for i, spec := range slices.Backward(gen.Specs) {
			if group := groups[spec]; len(group) != 0 {
				init := u.initializer(group, entries)
				gen.Specs = slices.Insert(gen.Specs, i, ast.Spec(init))
			}
		}
	}
	return true
}

func (u *unit) initializer(group []*provider, entries *[]byte) *ast.ValueSpec {
	spec := new(ast.ValueSpec)
	for _, p := range group {
		*p.replace = ast.NewIdent(p.name)
		name := p.name
		if p.nullable {
			// Keep the exact inferred type (including named functions or slices)
			// and validate it once, before the first use, even in an initializer.
			name += "Raw"
			pos := u.fset.Position(p.expr.Pos())
			msg := fmt.Sprintf("%s:%d: nil %s %s", filepath.Base(pos.Filename), pos.Line, p.kind, types.ExprString(p.expr))
			*entries = fmt.Appendf(*entries, `
var %[1]s = %[1]sCheck(%[2]s, %[2]s == nil)
func %[1]sCheck[T interface{}](v T, missing bool) T {
 if missing { panic(%[3]q) }
 return v
}
`, p.name, name, msg)
		}
		spec.Names = append(spec.Names, ast.NewIdent(name))
		spec.Values = append(spec.Values, p.expr)
	}
	var deps []ast.Expr
	for _, v := range u.initializerVars(group[0].spec) {
		deps = append(deps, &ast.UnaryExpr{Op: token.AND, X: ast.NewIdent(v.Name())})
	}
	if len(group) == 1 && len(deps) == 0 {
		return spec
	}
	// Let Go infer every concrete type, including private constructor results.
	var names, params, typs []string
	for i := range group {
		x, t := fmt.Sprintf("x%d", i), fmt.Sprintf("T%d", i)
		names = append(names, x)
		typs = append(typs, t)
		params = append(params, x+" "+t)
	}
	list := strings.Join(typs, ", ")
	helper := group[0].name + "Init"
	*entries = fmt.Appendf(*entries, "\nfunc %s[%s interface{}](%s, _ ...interface{}) (%s) { return %s }\n",
		helper, list, strings.Join(params, ", "), list, strings.Join(names, ", "))
	spec.Values = []ast.Expr{&ast.CallExpr{Fun: ast.NewIdent(helper), Args: append(spec.Values, deps...)}}
	return spec
}

// The marker also references its target and named aspects. Preserve their
// package-variable dependencies without referring back to a wrapper that
// depends on the values being initialized (including recursive targets).
func (u *unit) initializerVars(spec *ast.ValueSpec) []*types.Var {
	var deps []*types.Var
	for _, obj := range u.initializerRefs(spec) {
		if v, ok := obj.(*types.Var); ok {
			deps = append(deps, v)
		}
	}
	return deps
}

// Follow local functions by declaration identity, stopping at package variables.
func (u *unit) initializerRefs(root ast.Node) []types.Object {
	var refs []types.Object
	seen := make(map[types.Object]bool)
	var visit func(ast.Node)
	visit = func(tree ast.Node) {
		for node := range ast.Preorder(tree) {
			id, ok := node.(*ast.Ident)
			if !ok {
				continue
			}
			obj := u.info.Uses[id]
			if fn, ok := obj.(*types.Func); ok {
				obj = fn.Origin()
			}
			if obj == nil || obj.Pkg() != u.pkg || seen[obj] {
				continue
			}
			seen[obj] = true
			if t := u.advice[obj]; t != nil && t.decl.Body != nil {
				refs = append(refs, obj)
				visit(t.decl.Body)
			} else if v, ok := obj.(*types.Var); ok && v.Parent() == u.pkg.Scope() {
				refs = append(refs, v)
			}
		}
	}
	// A direct call may itself be woven. Keep the callee as well as the
	// references in its original body so the graph can follow its wrapper.
	if fn, ok := root.(*ast.FuncDecl); ok {
		refs = append(refs, u.info.Defs[fn.Name])
		root = fn.Body
	}
	visit(root)
	return refs
}
