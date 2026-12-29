package aop

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"slices"
)

// Inputs have a name and a parameter index. Outputs only have a result index.
type slot struct {
	name  string
	index int
}

// Follow the actual parameter object, including uses captured by closures.
// Check every use even if an earlier read already bound the same slot.
func (u *unit) bindPoint(t target, h *hook, body *ast.BlockStmt, point *types.Var) error {
	if body == nil {
		return fmt.Errorf("Point advice needs a Go body")
	}
	var err error
	ast.PreorderStack(body, nil, func(n ast.Node, stack []ast.Node) bool {
		if err != nil {
			return false
		}
		id, ok := n.(*ast.Ident)
		if !ok || u.info.Uses[id] != point {
			return true
		}
		if e := u.pointUse(t, h, id, stack); e != nil {
			err = u.errorf(id.Pos(), "%v", e)
		}
		return false
	})
	return err
}

func (u *unit) pointUse(t target, h *hook, id *ast.Ident, stack []ast.Node) error {
	target := t.declared
	for i, n := range stack {
		if fn, ok := n.(*ast.FuncLit); ok && !directCall(fn, stack[:i]) {
			return fmt.Errorf("a closure capturing Point requires a direct synchronous call or defer")
		}
	}
	parent, outer := enclosing(stack)
	if sel, ok := parent.(*ast.SelectorExpr); ok {
		if !directCall(sel, outer) {
			return fmt.Errorf("Point.%s requires a direct synchronous call or defer", sel.Sel.Name)
		}
		if sel.Sel.Name == "ProceedContext" {
			h.replacesContext = true
		}
		return nil
	}
	call, ok := parent.(*ast.CallExpr)
	if !ok || len(call.Args) == 0 || ast.Unparen(call.Args[0]) != id {
		return fmt.Errorf("use Point directly in an aop accessor, Meta or Proceed")
	}
	if _, async := outer[len(outer)-1].(*ast.GoStmt); async {
		return fmt.Errorf("Point access must be synchronous")
	}
	fn := callee(call.Fun)
	obj, ok := u.info.Uses[fn].(*types.Func)
	args := u.info.Instances[fn].TypeArgs
	if !ok || obj.Pkg() == nil || obj.Pkg().Path() != RuntimePath {
		return fmt.Errorf("use Point directly, pass the extracted value to helpers")
	}
	switch obj.Name() {
	case "SetError", "ClearError", "Error", "Return":
		h.usesError = true
		if !hasError(target) {
			return fmt.Errorf("%s requires last result to be error", obj.Name())
		}
		if obj.Name() != "Return" {
			return nil
		}
	}
	// New runtimes infer the point type after the accessed value type.
	// Existing applications can still pin a single-type-parameter runtime.
	if args.Len() != 1 && args.Len() != 2 {
		return fmt.Errorf("unsupported Point accessor")
	}
	typ, err := accessType(args.At(0), h.fn, t)
	if err != nil {
		return err
	}
	switch obj.Name() {
	case "Value", "SetValue", "Return":
		if businessResults(target) != 1 {
			return fmt.Errorf("%s requires one business result", obj.Name())
		}
		return h.bindAccess(t, "Result", typ, constant.MakeInt64(0))
	}
	if obj.Name() == "Annotation" {
		if !annotationType(typ) {
			return fmt.Errorf("Annotation requires named non-interface type")
		}
		if !slices.ContainsFunc(h.reads, func(t types.Type) bool { return types.Identical(t, typ) }) {
			h.reads = append(h.reads, typ)
		}
		return nil
	}
	if obj.Name() == "Receiver" {
		if !slices.ContainsFunc(h.receivers, func(prev types.Type) bool { return types.Identical(prev, typ) }) {
			h.receivers = append(h.receivers, typ)
		}
		return checkReceiver(t.sig.Recv(), typ)
	}
	if len(call.Args) < 2 {
		return fmt.Errorf("unsupported Point access %s", obj.Name())
	}
	return h.bindAccess(t, obj.Name(), typ, u.info.Types[call.Args[1]].Value)
}

// Ignore parentheses around an expression while retaining the outer stack.
func enclosing(stack []ast.Node) (ast.Node, []ast.Node) {
	for i, s := range slices.Backward(stack) {
		if _, paren := s.(*ast.ParenExpr); !paren {
			return s, stack[:i]
		}
	}
	return nil, nil
}

// A deferred call inside the advice completes before its Point expires.
// A method value or a stored closure could outlive that boundary.
func directCall(expr ast.Expr, stack []ast.Node) bool {
	parent, outer := enclosing(stack)
	call, ok := parent.(*ast.CallExpr)
	if !ok || ast.Unparen(call.Fun) != expr {
		return false
	}
	_, async := outer[len(outer)-1].(*ast.GoStmt)
	return !async
}

func checkReceiver(recv *types.Var, typ types.Type) error {
	if recv == nil {
		return fmt.Errorf("target has no receiver")
	}
	if _, ok := typ.Underlying().(*types.Interface); ok && types.AssignableTo(recv.Type(), typ) {
		return nil
	}
	if !types.Identical(typ, recv.Type()) {
		return fmt.Errorf("receiver has type %s, got %s", recv.Type(), typ)
	}
	return nil
}

func (h *hook) bindAccess(t target, op string, typ types.Type, key constant.Value) error {
	target := t.declared
	var s slot
	switch op {
	case "Arg", "SetArg":
		if key == nil {
			return fmt.Errorf("%s needs a constant parameter name", op)
		}
		s.name = constant.StringVal(key)
		s.index = parameterIndex(target, s.name)
		if s.index < 0 {
			return fmt.Errorf("missing parameter %q", s.name)
		}
		if actual := t.sig.Params().At(s.index).Type(); !types.Identical(actual, typ) {
			return fmt.Errorf("parameter %q has type %s, got %s", s.name, actual, typ)
		}
		if op == "SetArg" && s.index == 0 && hasContext(target) {
			h.writesContext = true
		}
	case "Result", "SetResult":
		if key == nil {
			return fmt.Errorf("%s needs a constant result index", op)
		}
		index, ok := constant.Int64Val(constant.ToInt(key))
		if !ok || index < 0 || index >= int64(businessResults(target)) {
			return fmt.Errorf("business result %s is out of range", key)
		}
		s.index = int(index)
		if actual := t.sig.Results().At(s.index).Type(); !types.Identical(actual, typ) {
			return fmt.Errorf("result %d has type %s, got %s", s.index, actual, typ)
		}
	default:
		return fmt.Errorf("unsupported Point access %s", op)
	}
	if !slices.Contains(h.slots, s) {
		h.slots = append(h.slots, s)
	}
	return nil
}

// unwrapInstantiation strips parentheses and an optional generic
// instantiation (f[T] or f[T1, T2]) so callers can inspect the underlying symbol.
func unwrapInstantiation(expr ast.Expr) (ast.Expr, bool) {
	expr = ast.Unparen(expr)
	switch x := expr.(type) {
	case *ast.IndexExpr:
		return ast.Unparen(x.X), true
	case *ast.IndexListExpr:
		return ast.Unparen(x.X), true
	}
	return expr, false
}

// Both explicit and inferred type arguments are recorded on the function
// identifier, independently of the import alias.
func callee(expr ast.Expr) *ast.Ident {
	expr, _ = unwrapInstantiation(expr)
	if selector, ok := expr.(*ast.SelectorExpr); ok {
		return selector.Sel
	}
	id, _ := expr.(*ast.Ident)
	return id
}
