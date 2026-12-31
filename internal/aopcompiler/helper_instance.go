package aopcompiler

import "go/types"

// Match the same receiver and function arguments as wrapper.dispatch. A
// different specialization must not disqualify a statically read-only call.
// Keep unresolved parameters conservative until a caller supplies their type.
func (t *target) wovenFor(subst substitution) bool {
	if len(t.hooks) != 0 || len(t.instances) == 0 {
		return len(t.hooks) != 0
	}
	params := bodyParams(t.original)
next:
	for _, inst := range t.instances {
		if len(inst.hooks) == 0 {
			continue
		}
		for i, p := range params {
			if arg := subst[p]; arg != nil && !hasFreeParameter(arg) && !sameHelperType(arg, inst.typeArgs[i]) {
				continue next
			}
		}
		return true
	}
	return false
}

// Export data and a rechecked package can represent the same declaration
// with different objects. Share package-scope origins, keeping local types
// distinct even when they shadow a declaration with the same name.
func sameHelperType(a, b types.Type) bool {
	if types.Identical(a, b) {
		return true
	}
	type key struct{ path, name string }
	seen := make(map[key]*types.Named)
	m := typeMapper{origin: func(t *types.Named) *types.Named {
		obj := t.Obj()
		pkg := obj.Pkg()
		if pkg == nil || obj.Parent() != pkg.Scope() {
			return t
		}
		k := key{pkg.Path(), obj.Name()}
		if prev := seen[k]; prev != nil {
			return prev
		}
		seen[k] = t
		return t
	}}
	return types.Identical(m.apply(a), m.apply(b))
}
