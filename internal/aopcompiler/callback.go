package aopcompiler

import (
	"go/ast"
	"go/token"
	"go/types"
)

// Follow single-assignment local function values, including copies. Resolve
// only bodies that can be checked in this unit. Imported and mutable function
// values stay opaque, as do indexed calls and interface dispatch.
func (u *unit) localCallback(body *ast.BlockStmt, fun ast.Expr) ast.Expr {
	seen := make(map[*types.Var]bool)
	for {
		id, ok := ast.Unparen(fun).(*ast.Ident)
		if !ok {
			return nil
		}
		v, ok := u.info.Uses[id].(*types.Var)
		if !ok || v.Kind() != types.LocalVar || seen[v] || v.Pos() < body.Pos() || v.Pos() > body.End() {
			return nil
		}
		seen[v] = true
		fun = u.callbackValue(body, v)
		if fun == nil {
			return nil
		}
		if _, ok := ast.Unparen(fun).(*ast.FuncLit); ok {
			return fun
		}
		if fn, ok := u.info.Uses[callee(fun)].(*types.Func); ok && fn.Pkg() == u.pkg {
			return fun
		}
	}
}

func (u *unit) callbackValue(body *ast.BlockStmt, v *types.Var) ast.Expr {
	isVar := func(expr ast.Expr) bool {
		id, ok := ast.Unparen(expr).(*ast.Ident)
		return ok && u.info.ObjectOf(id) == v
	}
	var value ast.Expr
	for n := range ast.Preorder(body) {
		switch s := n.(type) {
		case *ast.ValueSpec:
			for i, id := range s.Names {
				if isVar(id) && len(s.Values) != 0 {
					if len(s.Names) != len(s.Values) {
						return nil
					}
					value = s.Values[i]
				}
			}
		case *ast.AssignStmt:
			for i, lhs := range s.Lhs {
				if isVar(lhs) {
					if value != nil || len(s.Lhs) != len(s.Rhs) {
						return nil
					}
					value = s.Rhs[i]
				}
			}
		case *ast.RangeStmt:
			if isVar(s.Key) || isVar(s.Value) {
				return nil
			}
		case *ast.UnaryExpr:
			if s.Op == token.AND && isVar(s.X) {
				return nil
			}
		case *ast.SelectorExpr:
			// A method on a named function type may take its address.
			if isVar(s.X) {
				return nil
			}
		}
	}
	return value
}
