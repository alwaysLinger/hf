package aop

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
)

// Use expands in place. Register After before entering Before so a rejection
// still unwinds the group. Only hooks after Around are repeated by Proceed.
func (u *unit) hooks(spec *ast.ValueSpec, expr ast.Expr, used map[*ast.Ident]bool) ([]hook, error) {
	call, ok := ast.Unparen(expr).(*ast.CallExpr)
	if !ok || u.marker(callee(call.Fun)) != "Use" {
		h, err := u.hookExpr(spec, expr, used)
		return []hook{h}, err
	}
	used[callee(call.Fun)] = true
	base := hook{pos: call.Pos()}
	if err := u.parsePriority(&base, call); err != nil {
		return nil, err
	}
	arg := call.Args[0]
	typ := u.info.TypeOf(arg)
	if types.IsInterface(typ) || u.isNilExpr(arg) {
		return nil, fmt.Errorf("Use requires a concrete instance, got %s", typ)
	}
	base.receiver = u.capture(spec, call, &call.Args[0])
	var hooks []hook
	for _, phase := range []struct{ method, kind, point string }{
		{"After", "after", "AfterPoint"},
		{"Before", "before", "BeforePoint"},
		{"Around", "aspect", "Point"},
	} {
		obj, index, indirect := types.LookupFieldOrMethod(typ, false, u.pkg, phase.method)
		if obj == nil {
			if index != nil {
				return nil, fmt.Errorf("ambiguous %s.%s", typ, phase.method)
			}
			if indirect {
				return nil, fmt.Errorf("%s has a pointer receiver; pass a pointer to Use", phase.method)
			}
			continue
		}
		fn, ok := obj.(*types.Func)
		if !ok {
			continue // fields are not advice
		}
		sig := fn.Signature()
		if types.IsInterface(sig.Recv().Type()) || pointParam(sig) != 1 || sig.Params().Len() != 2 ||
			pointType(sig.Params().At(1).Type()) != phase.point || phase.kind == "after" && hasError(sig) {
			return nil, fmt.Errorf("Use expects a concrete %s(context.Context, aop.%s) method, got %s", phase.method, phase.point, fn)
		}
		h := base
		h.fn, h.kind = fn, phase.kind
		h.name = types.ExprString(arg) + "." + fn.Name()
		hooks = append(hooks, h)
	}
	if len(hooks) == 0 {
		return nil, fmt.Errorf("Use(%s): no Before, After or Around method", typ)
	}
	return hooks, nil
}

// A package variable refers to the same instance across bindings and import
// aliases. Constructors and literals create a fresh instance at each site.
func (u *unit) capture(spec *ast.ValueSpec, call *ast.CallExpr, arg *ast.Expr) *provider {
	expr := ast.Unparen(*arg)
	pos := u.fset.PositionFor(expr.Pos(), false)
	key := fmt.Sprintf("%s@%s:%d:%d", u.pkg.Path(), filepath.Base(pos.Filename), pos.Line, pos.Column)
	switch expr.(type) {
	case *ast.Ident, *ast.SelectorExpr:
		if v, ok := u.info.Uses[callee(expr)].(*types.Var); ok && !v.IsField() {
			key = v.Pkg().Path() + "." + v.Name()
		}
	}
	return &provider{spec: spec, call: call, expr: expr, replace: arg, key: key}
}

// Keep Go's method-value capture semantics without storing a function value.
// The wrapper can call the concrete method directly, preserving escape analysis.
func (u *unit) method(h hook, spec *ast.ValueSpec, call *ast.CallExpr, sel *ast.SelectorExpr) (hook, error) {
	s := u.info.Selections[sel]
	if s.Kind() != types.MethodVal || len(s.Index()) != 1 || types.IsInterface(s.Recv()) {
		return h, fmt.Errorf("expected a concrete method value, got %s", types.ExprString(sel))
	}
	h.fn = s.Obj().(*types.Func)
	h.name = types.ExprString(sel)
	h.receiver = u.capture(spec, call, &sel.X)
	if !types.Identical(s.Recv(), h.fn.Signature().Recv().Type()) {
		if _, ptr := types.Unalias(s.Recv()).(*types.Pointer); ptr {
			h.receiver.expr = &ast.StarExpr{X: sel.X}
		} else {
			h.receiver.expr = &ast.UnaryExpr{Op: token.AND, X: sel.X}
		}
	}
	return h, nil
}
