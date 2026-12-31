package aopcompiler

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path"
	"slices"
	"strings"
)

type selection struct {
	target    *target
	patterns  []string
	excluded  []string
	ambiguous token.Pos // defer the diagnostic until after Exclude
}

// Match each name component separately: a star must never cross the dot
// between a receiver and a method, or match methods in a function-only rule.
func (u *unit) match(call *ast.CallExpr, declarations []*target) ([]selection, error) {
	if len(call.Args) == 0 || call.Ellipsis.IsValid() {
		return nil, u.errorf(call.Pos(), "Match needs at least one pattern, supplied directly")
	}
	hits := make(map[*target]selection)
	for _, arg := range call.Args {
		value := u.info.Types[arg].Value
		if value == nil {
			return nil, u.errorf(arg.Pos(), "Match needs a constant string pattern")
		}
		raw := constant.StringVal(value)
		recv, method, qualified := strings.Cut(raw, ".")
		if !validPattern(recv) || qualified && !validPattern(method) {
			return nil, u.errorf(arg.Pos(), "invalid pattern %q: expected function or Type.method with optional *", raw)
		}
		count := 0
		for _, t := range declarations {
			if qualified != (t.sig.Recv() != nil) {
				continue
			}
			name := t.decl.Name.Name
			if name == "_" || !qualified && name == "init" {
				continue
			}
			if qualified {
				if !matchesName(recv, receiverName(t.sig.Recv())) || !matchesName(method, name) {
					continue
				}
			} else if !matchesName(recv, name) {
				continue
			}
			hit := hits[t]
			if hit.target == nil && qualified {
				switch u.processAspect(t) {
				case isAspect:
					continue
				case unknownAspect:
					hit.ambiguous = arg.Pos()
				}
			}
			hit.target = t
			hit.patterns = append(hit.patterns, raw)
			hits[t] = hit
			count++
		}
		if count == 0 {
			return nil, u.errorf(arg.Pos(), "no targets for pattern %q in %s", raw, u.pkg.Path())
		}
	}
	var result []selection
	for _, t := range declarations {
		if hit, ok := hits[t]; ok {
			result = append(result, hit)
		}
	}
	return result, nil
}

func validPattern(part string) bool {
	return part != "_" && token.IsIdentifier(strings.ReplaceAll(part, "*", "_"))
}

func matchesName(pattern, name string) bool {
	ok, _ := path.Match(pattern, name) // validPattern excludes all other glob syntax.
	return ok
}

func receiverName(recv *types.Var) string {
	t := types.Unalias(recv.Type())
	if ptr, ok := t.(*types.Pointer); ok {
		t = types.Unalias(ptr.Elem())
	}
	if recv, ok := t.(*types.Named); ok {
		return recv.Obj().Name()
	}
	return fmt.Sprint(t)
}

func (u *unit) selectTargets(expr ast.Expr, used map[*ast.Ident]bool, all []*target) ([]selection, error) {
	arg := ast.Unparen(expr)
	if call, ok := arg.(*ast.CallExpr); ok && u.marker(callee(call.Fun)) == "Exclude" {
		sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if !ok {
			return nil, u.errorf(call.Pos(), "Exclude requires Match")
		}
		base, ok := ast.Unparen(sel.X).(*ast.CallExpr)
		if !ok || u.marker(callee(base.Fun)) != "Match" {
			return nil, u.errorf(call.Pos(), "Exclude requires Match")
		}
		used[sel.Sel] = true
		used[callee(base.Fun)] = true
		selected, err := u.match(base, all)
		if err != nil {
			return nil, err
		}
		var subset []*target
		for _, s := range selected {
			subset = append(subset, s.target)
		}
		excluded, err := u.match(call, subset)
		if err != nil {
			return nil, err
		}
		skip := map[*target]bool{}
		var names []string
		for _, s := range excluded {
			skip[s.target] = true
			names = append(names, s.target.name())
		}
		keep := selected[:0]
		for _, s := range selected {
			if !skip[s.target] {
				s.excluded = names
				keep = append(keep, s)
			}
		}
		if len(keep) == 0 {
			return nil, u.errorf(call.Pos(), "Exclude removes all targets")
		}
		return keep, nil
	}
	if call, ok := arg.(*ast.CallExpr); ok && u.marker(callee(call.Fun)) == "Match" {
		used[callee(call.Fun)] = true
		return u.match(call, all)
	}
	t, err := u.directTarget(arg)
	if err != nil {
		return nil, err
	}
	return []selection{{target: t}}, nil
}

// Keep the declaration signature even for exact instances. Instantiating T
// with error or context.Context must not change a parameter or result's role.
func (u *unit) directTarget(arg ast.Expr) (*target, error) {
	id := callee(arg)
	fn, _ := u.info.Uses[id].(*types.Func)
	if fn == nil || u.advice[fn.Origin()] == nil {
		return nil, u.errorf(arg.Pos(), "Weave target must be a local function or method expression, or Match(...)")
	}
	t := u.advice[fn.Origin()]
	base, _ := unwrapInstantiation(arg)
	if selector, ok := base.(*ast.SelectorExpr); ok && u.info.Selections[selector] != nil {
		sel := u.info.Selections[selector]
		if len(sel.Index()) != 1 {
			return nil, u.errorf(arg.Pos(), "promoted method %s: select its declaring receiver", id)
		}
		if sel.Kind() != types.MethodExpr {
			return nil, u.errorf(arg.Pos(), "use a method expression such as (*Service).Run instead of a method value")
		}
		if fn.Name() == "Process" && pointAdvice(fn.Signature()) {
			return nil, u.errorf(arg.Pos(), "unsupported target Aspect.Process")
		}
		sig := fn.Signature()
		args := receiverArgs(sig)
		if inst, ok := u.info.Instances[id]; ok {
			// Instantiate the declared method, not the selection: (*S).M
			// may refer to a value receiver S, which is what Point sees.
			methodArgs := slices.Collect(inst.TypeArgs.Types())
			typ, _ := types.Instantiate(nil, sig, methodArgs, false)
			sig = typ.(*types.Signature)
			args = append(args, methodArgs...)
		}
		if len(args) > 0 {
			t = t.instance(sig, args)
		}
	} else if inst, ok := u.info.Instances[id]; ok {
		t = t.instance(inst.Type.(*types.Signature), slices.Collect(inst.TypeArgs.Types()))
	}
	return t, nil
}

func receiverArgs(sig *types.Signature) []types.Type {
	typ := types.Unalias(sig.Recv().Type())
	if ptr, ok := typ.(*types.Pointer); ok {
		typ = types.Unalias(ptr.Elem())
	}
	if n, ok := typ.(*types.Named); ok {
		return slices.Collect(n.TypeArgs().Types())
	}
	return nil
}

func (t *target) instance(sig *types.Signature, args []types.Type) *target {
	for _, inst := range t.instances {
		if slices.EqualFunc(inst.typeArgs, args, types.Identical) {
			return inst
		}
	}
	inst := &target{file: t.file, decl: t.decl, original: t.sig, sig: sig, typeArgs: args}
	t.instances = append(t.instances, inst)
	return inst
}
