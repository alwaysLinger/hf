package aop

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

// A provider captures an initializer in its declaring file. A method receiver
// can be shared by multiple phases and targets without evaluating it again.
type provider struct {
	owner       *types.Package
	call        *ast.CallExpr
	spec        *ast.ValueSpec
	expr        ast.Expr
	replace     *ast.Expr // receiver position, otherwise the last call argument
	key         string    // identity of a bound receiver
	name        string
	slotRuntime string // generated runtime import for a shared static annotation
}

// Recognize the runtime package's actual symbols, not user-defined functions
// with the same spelling. Every marker must be part of a static declaration.
func (u *unit) marker(id *ast.Ident) string {
	fn, ok := u.info.Uses[id].(*types.Func)
	if !ok || fn.Pkg() == nil || fn.Pkg().Path() != RuntimePath {
		return ""
	}
	switch fn.Name() {
	case "Require", "Annotate", "Tag", "Bind", "BindWithContext", "Match", "Exclude", "Before", "After", "Around", "Use", "With", "WithFunc", "WithMetaFunc":
		return fn.Name()
	}
	return ""
}

func (u *unit) declarations(all []*target, targets map[types.Object]*target) error {
	used := map[*ast.Ident]bool{}
	u.required = map[*ast.ValueSpec]*ast.CallExpr{}
	if err := u.definitions(used); err != nil {
		return err
	}
	for _, file := range u.files {
		if u.external != "" && file.path != u.external {
			continue
		}
		for _, decl := range file.syntax.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, s := range gen.Specs {
				spec := s.(*ast.ValueSpec)
				if len(spec.Names) != 1 || spec.Names[0].Name != "_" || len(spec.Values) != 1 {
					continue
				}
				call, ok := ast.Unparen(spec.Values[0]).(*ast.CallExpr)
				if !ok {
					continue
				}
				id := callee(call.Fun)
				bindKind := u.marker(id)
				required := bindKind == "Require"
				if required {
					used[id] = true
					inner, ok := ast.Unparen(call.Args[0]).(*ast.CallExpr)
					if !ok || (u.marker(callee(inner.Fun)) != "Bind" && u.marker(callee(inner.Fun)) != "BindWithContext") {
						return u.errorf(id.Pos(), "Require needs a direct Bind or BindWithContext")
					}
					u.required[spec] = inner
					call = inner
					id = callee(call.Fun)
					bindKind = u.marker(id)
				}
				if bindKind != "Bind" && bindKind != "BindWithContext" {
					continue
				}
				used[id] = true
				if len(call.Args) < 2 || call.Ellipsis.IsValid() {
					return u.errorf(id.Pos(), "%s needs at least one static hook", bindKind)
				}
				selected, err := u.selectTargets(call.Args[0], used, all, targets)
				if err != nil {
					return err
				}
				requireCtx := bindKind == "BindWithContext"
				for _, expr := range call.Args[1:] {
					a, err := u.attachment(spec, expr, used)
					if err != nil {
						return err
					}
					if a != nil {
						if required && a.spec == nil {
							return u.errorf(id.Pos(), "Require accepts advice only; declare Tag separately")
						}

						for _, s := range selected {
							entry := *a
							entry.required = required
							entry.patterns = s.patterns
							entry.excluded = s.excluded
							entry.requireContext = requireCtx
							s.target.annotations = append(s.target.annotations, &entry)
						}
						continue
					}
					hooks, err := u.hooks(spec, expr, used)
					if err != nil {
						return u.errorf(expr.Pos(), "%v", err)
					}
					for _, s := range selected {
						for _, h := range hooks {
							h.requireContext = requireCtx
							h.patterns = s.patterns
							h.excluded = s.excluded
							s.target.hooks = append(s.target.hooks, h)
						}
					}
				}
			}
		}
		for n := range ast.Preorder(file.syntax) {
			if id, ok := n.(*ast.Ident); ok && !used[id] {
				if obj, ok := u.info.Uses[id].(*types.Var); ok && named(obj.Type(), RuntimePath, "AnnotationSpec") {
					return u.errorf(id.Pos(), "annotation specs are read-only and must be used directly in Bind")
				}
			}
			if id, ok := n.(*ast.Ident); ok && !used[id] && u.marker(id) != "" {
				return u.errorf(id.Pos(), "use %s in a package-level var _ = aop.Bind(...) declaration", id)
			}
		}
	}
	return nil
}

func (u *unit) selectTargets(expr ast.Expr, used map[*ast.Ident]bool, all []*target, targets map[types.Object]*target) ([]selection, error) {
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
	t := u.boundTarget(arg, targets)
	if t == nil {
		return nil, u.errorf(arg.Pos(), "Bind target must be a local function or method expression, or Match(...)")
	}
	return []selection{{target: t}}, nil
}

// Peel only direct calls on a Hook. Stored values and method expressions
// do not describe a static binding at the declaration site.
func (u *unit) hookExpr(spec *ast.ValueSpec, expr ast.Expr, used map[*ast.Ident]bool) (hook, error) {
	call, ok := ast.Unparen(expr).(*ast.CallExpr)
	if !ok {
		return hook{}, fmt.Errorf("expected Before, After, Around or Use")
	}
	id := callee(call.Fun)
	marker := u.marker(id)
	used[id] = true
	if marker != "With" && marker != "WithFunc" && marker != "WithMetaFunc" {
		return u.nativeHook(spec, call, marker)
	}
	target, explicitTypeArg := unwrapInstantiation(call.Fun)
	sel, ok := target.(*ast.SelectorExpr)
	if !ok || len(call.Args) != 2 || u.info.Selections[sel] == nil || u.info.Selections[sel].Kind() != types.MethodVal {
		return hook{}, fmt.Errorf("use %s directly on a hook", marker)
	}
	h, err := u.hookExpr(spec, sel.X, used)
	if err != nil {
		return h, err
	}
	key := u.info.Types[call.Args[0]].Value
	if key == nil {
		return h, fmt.Errorf("%s needs a constant option name", marker)
	}
	name := constant.StringVal(key)
	var o option
	switch marker {
	case "With":
		o, err = u.constantOption(name, call.Args[1], explicitTypeArg)
	case "WithFunc":
		o, err = u.funcOption(spec, call, name, false)
	case "WithMetaFunc":
		o, err = u.funcOption(spec, call, name, true)
	}
	if err != nil {
		return h, err
	}
	err = h.addOption(o)
	return h, err
}

func (u *unit) constantOption(name string, arg ast.Expr, explicitTypeArg bool) (option, error) {
	v := u.info.Types[arg]
	if v.Value == nil {
		return option{}, fmt.Errorf("With needs a constant value for %q", name)
	}
	// Inferred With[T] / With(any) defaults untyped constants. Recover the
	// untyped constant type while keeping the target-sized value, unless the
	// caller explicitly pinned T via With[T](...).
	if !explicitTypeArg {
		info := types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
		if err := types.CheckExpr(u.fset, u.pkg, arg.Pos(), arg, &info); err == nil {
			raw := info.Types[arg]
			v.Type = raw.Type
			// Avoid double rounding a precise untyped float via float64. Only
			// use this precision when it agrees with the target computation.
			if raw.Type == types.Typ[types.UntypedFloat] {
				a, _ := constant.Float64Val(raw.Value)
				b, _ := constant.Float64Val(v.Value)
				if a == b {
					v.Value = raw.Value
				}
			}
		}
	}
	return option{name: name, kind: optConst, value: v.Value, typ: v.Type}, nil
}

func (u *unit) isNilExpr(expr ast.Expr) bool {
	expr = ast.Unparen(expr)
	if u.info.Types[expr].IsNil() {
		return true
	}
	if call, ok := expr.(*ast.CallExpr); ok && len(call.Args) == 1 && u.info.Types[call.Fun].IsType() {
		return u.isNilExpr(call.Args[0])
	}
	return false
}

func (u *unit) funcOption(spec *ast.ValueSpec, call *ast.CallExpr, name string, withMeta bool) (option, error) {
	arg := call.Args[1]
	label, want, kind := "WithFunc", "func() T", optFunc
	if withMeta {
		label, want, kind = "WithMetaFunc", "func(aop.Meta) T", optMetaFunc
	}
	if u.isNilExpr(arg) {
		return option{}, fmt.Errorf("%s for %q requires a non-nil %s", label, name, want)
	}
	tv := u.info.Types[arg]
	sig, ok := tv.Type.Underlying().(*types.Signature)
	validParams := ok && ((!withMeta && sig.Params().Len() == 0) ||
		(withMeta && sig.Params().Len() == 1 && named(sig.Params().At(0).Type(), RuntimePath, "Meta")))
	if !validParams || sig.TypeParams().Len() != 0 || sig.Variadic() || sig.Results().Len() != 1 {
		return option{}, fmt.Errorf("%s for %q requires %s, got %s", label, name, want, tv.Type)
	}
	o := option{
		name:   name,
		kind:   kind,
		typ:    tv.Type,
		result: sig.Results().At(0).Type(),
		prov:   &provider{spec: spec, call: call, expr: arg},
	}
	if fn := u.function(arg, false); fn != nil && fn.Signature().Recv() == nil {
		o.fn = fn
		if inst := u.info.Instances[callee(arg)].TypeArgs; inst != nil {
			for t := range inst.Types() {
				o.typeArgs = append(o.typeArgs, t)
			}
		}
	}
	return o, nil
}

// Do not evaluate expressions. In particular, a bound method captures a
// receiver at initialization, which is unrelated to the invocation receiver.
func (u *unit) function(expr ast.Expr, method bool) *types.Func {
	var id *ast.Ident
	switch x := ast.Unparen(expr).(type) {
	case *ast.Ident:
		id = x
	case *ast.SelectorExpr:
		if sel := u.info.Selections[x]; sel != nil {
			if !method || sel.Kind() != types.MethodExpr || len(sel.Index()) != 1 {
				return nil
			}
		}
		id = x.Sel
	}
	fn, _ := u.info.Uses[id].(*types.Func)
	return fn
}

func (u *unit) nativeHook(spec *ast.ValueSpec, call *ast.CallExpr, marker string) (hook, error) {
	h := hook{pos: call.Pos()}
	args := call.Args
	switch marker {
	case "Before":
		h.kind = "before"
	case "After":
		h.kind = "after"
	case "Around":
		h.kind = "aspect"
	case "Use":
		return h, fmt.Errorf("Use takes no hook options; bind the method directly")
	default:
		return h, fmt.Errorf("expected Before, After, Around or Use")
	}
	if err := u.parsePriority(&h, call); err != nil {
		return h, err
	}
	if sel, ok := ast.Unparen(args[0]).(*ast.SelectorExpr); ok && u.info.Selections[sel] != nil {
		return u.method(h, spec, call, sel)
	}
	h.fn = u.function(args[0], false)
	if h.fn == nil || h.fn.Signature().Recv() != nil {
		return h, fmt.Errorf("%s requires a package function or method value", marker)
	}
	h.name = h.fn.Name()
	if h.fn.Pkg() != u.pkg {
		qualifier := h.fn.Pkg().Name()
		if sel, ok := ast.Unparen(args[0]).(*ast.SelectorExpr); ok {
			if alias, ok := ast.Unparen(sel.X).(*ast.Ident); ok {
				qualifier = alias.Name
			}
		}
		h.name = qualifier + "." + h.name
	}
	return h, nil
}

func (u *unit) parsePriority(h *hook, call *ast.CallExpr) error {
	args := call.Args[1:]
	if len(args) > 1 || call.Ellipsis.IsValid() {
		return fmt.Errorf("expected at most one constant priority")
	}
	if len(args) == 1 {
		value := u.info.Types[args[0]].Value
		if value == nil {
			return fmt.Errorf("expected a constant priority")
		}
		n, ok := constant.Int64Val(constant.ToInt(value))
		if !ok || int64(int(n)) != n {
			return fmt.Errorf("priority out of range")
		}
		h.priority = int(n)
	}
	return nil
}
