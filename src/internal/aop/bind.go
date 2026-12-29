package aop

import (
	"fmt"
	"go/types"
	"slices"
)

var errorType = types.Universe.Lookup("error").Type()

func named(t types.Type, path, name string) bool {
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == path && n.Obj().Name() == name
}

func hasContext(s *types.Signature) bool {
	return s.Params().Len() > 0 && named(s.Params().At(0).Type(), "context", "Context")
}

func hasError(s *types.Signature) bool {
	n := s.Results().Len()
	return n > 0 && types.Identical(s.Results().At(n-1).Type(), errorType)
}

func businessResults(s *types.Signature) int {
	n := s.Results().Len()
	if hasError(s) {
		return n - 1
	}
	return n
}

func pointType(t types.Type) string {
	for _, name := range []string{"Point", "BeforePoint", "AfterPoint"} {
		if named(t, RuntimePath, name) {
			return name
		}
	}
	return ""
}

// pointParam returns the index of a point in [context.Context,] Point,
// optionally followed by hook options.
func pointParam(s *types.Signature) int {
	if businessResults(s) != 0 {
		return -1
	}
	index := 0
	if hasContext(s) {
		index = 1
	}
	params := s.Params()
	if params.Len() <= index || pointType(params.At(index).Type()) == "" {
		return -1
	}
	return index
}

type binding struct {
	ann         *annotation
	lazy        bool
	index       int
	address     bool
	option      string
	form        optionForm
	literal     string
	withMeta    bool
	elemType    types.Type
	optFn       *types.Func
	optTypeArgs []types.Type
	prov        *provider
}

func parameterIndex(sig *types.Signature, name string) int {
	if name == "" || name == "_" {
		return -1
	}
	for i := range sig.Params().Len() {
		if sig.Params().At(i).Name() == name {
			return i
		}
	}
	return -1
}

// Typed advice receives a leading context separately. Point access always
// addresses the original signature, including that parameter.
func input(sig *types.Signature, name string) int {
	i := parameterIndex(sig, name)
	if i == 0 && hasContext(sig) {
		return -1
	}
	return i
}

func (u *unit) requireRuntime(h *hook) error {
	for _, pkg := range u.pkg.Imports() {
		if pkg.Path() == RuntimePath {
			if h.replacesContext && h.writesContext && pkg.Scope().Lookup("BeginContext") == nil {
				return fmt.Errorf("using SetArg on the leading context with ProceedContext requires a newer %s runtime", RuntimePath)
			}
			return nil
		}
	}
	return fmt.Errorf("import %q in the target package (a blank import is sufficient)", RuntimePath)
}

func (u *unit) bindAdvice(t target, h *hook) error {
	if h.requireContext && !hasContext(t.declared) {
		return fmt.Errorf("BindWithContext requires first parameter to be context.Context")
	}
	fn := h.fn
	owner := u
	if fn.Pkg() != u.pkg {
		owner = u.deps.source[fn.Pkg().Path()]
	}
	if owner == nil || owner.advice[fn.Origin()] == nil {
		return fmt.Errorf("cannot locate the declaration of %s", h.name)
	}
	advice := owner.advice[fn.Origin()]
	// Advice can be declared later, before its annotation hooks expand.
	if advice.woven() {
		return fmt.Errorf("cannot use woven function as advice: %s", h.name)
	}
	sig, err := adviceSignature(t, fn.Signature())
	if err != nil {
		return err
	}
	if sig.Variadic() {
		return fmt.Errorf("advice must be non-variadic")
	}
	pointIdx := pointParam(fn.Signature())
	if h.kind == "aspect" && pointIdx < 0 {
		return fmt.Errorf("Around requires aop.Point; use p.Proceed() or p.ProceedContext(ctx)")
	}
	opts, err := u.optionBindings(t.declared, sig, h, pointIdx)
	if err != nil {
		return err
	}
	if pointIdx < 0 {
		if err := bindTyped(t, sig, h, opts); err != nil {
			return err
		}
		if slices.ContainsFunc(h.bindings, binding.needsRuntime) {
			return u.requireRuntime(h)
		}
		return nil
	}
	switch pointType(fn.Signature().Params().At(pointIdx).Type()) {
	case "BeforePoint":
		if h.kind != "before" {
			return fmt.Errorf("BeforePoint requires Before or //hyperf:before")
		}
		if hasError(sig) {
			h.kind = "guard"
		}
	case "AfterPoint":
		if h.kind != "after" {
			return fmt.Errorf("AfterPoint requires After")
		}
		if sig.Results().Len() != 0 {
			return fmt.Errorf("after must return nothing")
		}
	case "Point":
		if h.kind != "aspect" {
			return fmt.Errorf("Point advice requires Around or //hyperf:aspect")
		}
		h.kind = "point"
	}
	if hasError(sig) && !hasError(t.declared) {
		return fmt.Errorf("last result must be error")
	}
	h.phasePoint = h.kind != "point"
	for i := pointIdx + 1; i < sig.Params().Len(); i++ {
		name := sig.Params().At(i).Name()
		b, ok := opts[name]
		if !ok {
			return fmt.Errorf("missing option %q", name)
		}
		h.bindings = append(h.bindings, b)
	}
	// The body uses the original parameter object even on instantiated methods.
	point := fn.Origin().Signature().Params().At(pointIdx)
	if err := owner.bindPoint(t, h, advice.decl.Body, point); err != nil {
		return err
	}
	return u.requireRuntime(h)
}

func bindTyped(t target, sig *types.Signature, h *hook, opts map[string]binding) error {
	target := t.declared
	switch h.kind {
	case "after":
		if sig.Results().Len() != 0 {
			return fmt.Errorf("after must return nothing")
		}
	case "before":
		if sig.Results().Len() != 0 {
			if sig.Results().Len() != 1 || !hasError(sig) || !hasError(target) {
				return fmt.Errorf("before must return nothing or a compatible error")
			}
			h.kind = "guard"
		}
	}
	seenContext := false
	for i := range sig.Params().Len() {
		p := sig.Params().At(i)
		if b, ok := opts[p.Name()]; ok {
			h.bindings = append(h.bindings, b)
			continue
		}
		// A named business slot wins even when its concrete type is Context.
		// Only an explicitly declared Context can request the implicit first argument.
		slot := input(target, p.Name())
		switch {
		case slot < 0 && named(h.fn.Signature().Params().At(i).Type(), "context", "Context"):
			if seenContext {
				return fmt.Errorf("multiple context.Context bindings are ambiguous")
			}
			seenContext = true
			if !hasContext(target) {
				return fmt.Errorf("missing context.Context")
			}
			h.bindings = append(h.bindings, binding{index: 0})
		default:
			if slot < 0 {
				return fmt.Errorf("missing parameter %q or option of that name", p.Name())
			}
			actual := t.sig.Params().At(slot).Type()
			address := !types.Identical(p.Type(), actual)
			if address && !types.Identical(p.Type(), types.NewPointer(actual)) {
				return fmt.Errorf("parameter %q is %s, cannot bind to %s", p.Name(), actual, p.Type())
			}
			h.bindings = append(h.bindings, binding{index: slot, address: address})
		}
	}
	return nil
}
