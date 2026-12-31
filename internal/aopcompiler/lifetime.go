package aopcompiler

import (
	"fmt"
	"go/ast"
	"go/types"
)

// A method expression passes its receiver as an extra leading argument.
func (u *unit) paramIndex(call *ast.CallExpr, arg int) int {
	base, _ := unwrapInstantiation(call.Fun)
	if sel, ok := base.(*ast.SelectorExpr); ok {
		if selection := u.info.Selections[sel]; selection != nil && selection.Kind() == types.MethodExpr {
			return arg - 1
		}
	}
	return arg
}

// A function argument need not run before its caller returns. Only accept a
// captured Point when the callback is invoked directly in the callee's body,
// or is the synchronous loader of HF's concrete cache.Store.
func (u *unit) synchronousCallback(call *ast.CallExpr, lit *ast.FuncLit) bool {
	index := exprIndex(call.Args, lit)
	if index < 0 {
		return false
	}
	var body *ast.BlockStmt
	var sig *types.Signature
	if f, ok := ast.Unparen(call.Fun).(*ast.FuncLit); ok {
		body = f.Body
		sig, _ = u.info.TypeOf(f).(*types.Signature)
	} else {
		f, ok := u.info.Uses[callee(call.Fun)].(*types.Func)
		if !ok {
			return false
		}
		index = u.paramIndex(call, index)
		sig = f.Origin().Signature()
		if sig.Recv() != nil && f.Name() == "Remember" && index == 3 {
			if ptr, ok := types.Unalias(sig.Recv().Type()).(*types.Pointer); ok && named(ptr.Elem(), "github.com/hyperf/hf/cache", "Store") {
				return true
			}
		}
		if helper := u.advice[f.Origin()]; helper != nil && !helper.woven() {
			body = helper.decl.Body
		}
	}
	if sig == nil || body == nil || index < 0 || index >= sig.Params().Len() || (sig.Variadic() && index == sig.Params().Len()-1) {
		return false
	}
	param := sig.Params().At(index)
	if _, ok := param.Type().Underlying().(*types.Signature); !ok {
		return false
	}
	safe := true
	ast.PreorderStack(body, nil, func(n ast.Node, stack []ast.Node) bool {
		if !safe {
			return false
		}
		id, ok := n.(*ast.Ident)
		if !ok || u.info.Uses[id] != param {
			return true
		}
		// A nil check cannot publish a callback. Go only permits
		// comparisons of a function value with nil.
		parent, _ := enclosing(stack)
		if _, ok := parent.(*ast.BinaryExpr); ok {
			return true
		}
		direct := directCall(id, stack)
		if direct == nil {
			safe = false
			return false
		}
		for _, node := range stack {
			switch s := node.(type) {
			case *ast.FuncLit:
				safe = false
			case *ast.GoStmt:
				if s.Call == direct {
					safe = false
				}
			case *ast.DeferStmt:
				if s.Call == direct {
					safe = false
				}
			}
		}
		return safe
	})
	return safe
}

// Opaque calls can use full slots while Process runs. Deferred code, however,
// must be proven read-only. Load the actual helper body for imported functions
// and check it without inferring slots from another package's type identities.
func (b *pointBinder) checkDeferredHelper(call *ast.CallExpr, index int, outer substitution) error {
	id := callee(call.Fun)
	fn, ok := b.u.info.Uses[id].(*types.Func)
	if !ok || fn.Pkg() == nil || fn.Pkg() == b.u.pkg || fn.Signature().Recv() != nil || !advicePackage(fn.Pkg().Path()) {
		return fmt.Errorf("only proven read-only helpers are allowed")
	}
	path := fn.Pkg().Path()
	deps := b.u.deps
	owner := deps.source[path]
	if owner == nil {
		owner = deps.helpers[path]
	}
	if owner == nil {
		pkg := deps.listed[path]
		if pkg == nil {
			pkgs, err := listImports(deps.dir, deps.flags, path)
			if err != nil {
				return err
			}
			deps.add(pkgs)
			pkg = deps.listed[path]
		}
		if pkg == nil {
			return fmt.Errorf("no source for %s", path)
		}
		files, err := pkg.sources()
		if err != nil {
			return err
		}
		owner = &unit{fset: b.u.fset, files: files, dependency: !pkg.local, binding: pkg.bindingFile()}
		if err := owner.check(path, deps); err != nil {
			return err
		}
		deps.helpers[path] = owner
	}
	if owner.advice == nil {
		if _, err := owner.collect(); err != nil {
			return err
		}
	}
	helper := owner.advice[owner.pkg.Scope().Lookup(fn.Name())]
	if helper == nil || helper.decl.Body == nil || helper.woven() || len(helper.annotations) > 0 || len(helper.instances) > 0 || index >= helper.sig.Params().Len() {
		return fmt.Errorf("cannot verify helper body")
	}
	param := helper.sig.Params().At(index)
	if !named(param.Type(), RuntimePath+"/runtime", "Point") {
		return fmt.Errorf("expected an explicit Point parameter")
	}
	// The imported signature and the rechecked source can have distinct
	// type parameters. Bind the caller's arguments to the source parameters.
	subst := b.helperSubstitution(id, fn, helper.sig, outer)
	nested := newPointBinder(owner, nil, &hook{})
	return nested.bind(helper.decl.Body, param, subst, true)
}
