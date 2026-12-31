package aopcompiler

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

// pointParam classifies Point advice signatures:
//
//	func(p aop.Point, opts...) [error]
//	func(ctx context.Context, p aop.Point, opts...) [error]
//
// A typed Around can still bind a business parameter of type Point if it
// declares a "next" parameter.
func pointParam(s *types.Signature) (index int, hasCtx, returnsErr, ok bool) {
	switch s.Results().Len() {
	case 0:
		returnsErr = false
	case 1:
		if !hasError(s) {
			return 0, false, false, false
		}
		returnsErr = true
	default:
		return 0, false, false, false
	}
	switch {
	case s.Params().Len() >= 1 && named(s.Params().At(0).Type(), RuntimePath, "Point"):
		index, hasCtx = 0, false
	case s.Params().Len() >= 2 && hasContext(s) && named(s.Params().At(1).Type(), RuntimePath, "Point"):
		index, hasCtx = 1, true
	default:
		return 0, false, false, false
	}
	for i := index + 1; i < s.Params().Len(); i++ {
		if s.Params().At(i).Name() == "next" {
			return 0, false, false, false
		}
	}
	return index, hasCtx, returnsErr, true
}

func pointAdvice(s *types.Signature) bool {
	_, _, _, ok := pointParam(s)
	return ok
}

type binding struct {
	ann         *annotation
	lazy        bool
	index       int
	address     bool
	next        bool
	option      string
	form        optionForm
	literal     string
	withMeta    bool
	elemType    types.Type
	optFn       *types.Func
	optTypeArgs []types.Type
	prov        *provider
}

func input(sig *types.Signature, name string) int {
	if name == "" || name == "_" {
		return -1
	}
	for i := range sig.Params().Len() {
		p := sig.Params().At(i)
		if p.Name() == name && !(i == 0 && hasContext(sig)) {
			return i
		}
	}
	return -1
}

func (u *unit) requireRuntime() error {
	if !slices.ContainsFunc(u.pkg.Imports(), func(p *types.Package) bool { return p.Path() == RuntimePath }) {
		return fmt.Errorf("import %q in the target package (a blank import is sufficient)", RuntimePath)
	}
	return nil
}

func (u *unit) bindAdvice(t target, h *hook) error {
	if h.requireContext && !hasContext(t.sig) {
		return fmt.Errorf("BindWithContext requires first parameter to be context.Context")
	}
	fn := h.fn
	owner := u
	if fn.Pkg() != u.pkg {
		owner = u.deps.source[fn.Pkg().Path()]
	}
	if owner == nil || owner.advice[fn] == nil {
		return fmt.Errorf("cannot locate the declaration of %s", h.name)
	}
	advice := owner.advice[fn]
	if len(advice.hooks) > 0 {
		return fmt.Errorf("cannot use woven function as advice: %s", h.name)
	}
	sig := fn.Signature()
	if sig.TypeParams().Len() != 0 || sig.Variadic() {
		return fmt.Errorf("advice must be non-generic and non-variadic")
	}
	pointIdx, pointHasCtx, pointReturnsErr, point := pointParam(sig)
	opts, err := u.optionBindings(t.sig, sig, h, point, pointIdx)
	if err != nil {
		return err
	}
	if h.ann != nil {
		if opts == nil {
			opts = map[string]binding{}
		}
		for p := range sig.Params().Variables() {
			typ := p.Type()
			elem, lazy := lazyElem(typ)
			if lazy {
				typ = elem
			}
			if !types.Identical(typ, h.ann.typ) {
				continue
			}
			if p.Name() == "" || p.Name() == "_" || p.Name() == "next" || input(t.sig, p.Name()) >= 0 || opts[p.Name()].option != "" {
				return fmt.Errorf("annotation would hide parameter %q", p.Name())
			}
			opts[p.Name()] = binding{option: p.Name(), ann: h.ann, lazy: lazy}
		}
	}
	if point {
		if h.kind != "aspect" {
			return fmt.Errorf("Point advice requires Around or //hyperf:aspect")
		}
		if pointHasCtx && !hasContext(t.sig) {
			return fmt.Errorf("first parameter must be context.Context")
		}
		if pointReturnsErr && !hasError(t.sig) {
			return fmt.Errorf("last result must be error")
		}
		if err := u.requireRuntime(); err != nil {
			return err
		}
		h.kind = "point"
		h.pointHasCtx = pointHasCtx
		h.pointVoid = !pointReturnsErr
		for i := pointIdx + 1; i < sig.Params().Len(); i++ {
			name := sig.Params().At(i).Name()
			b, ok := opts[name]
			if !ok {
				return fmt.Errorf("missing option %q", name)
			}
			h.bindings = append(h.bindings, b)
		}
		return owner.bindPoint(t.sig, h, advice.decl.Body, sig.Params().At(pointIdx))
	}
	if h.kind == "aspect" || h.needsRuntime {
		if err := u.requireRuntime(); err != nil {
			return err
		}
	}
	return bindTyped(t.sig, sig, h, opts)
}

func bindTyped(target, sig *types.Signature, h *hook, opts map[string]binding) error {
	if h.kind == "before" {
		if sig.Results().Len() != 0 {
			if sig.Results().Len() != 1 || !hasError(sig) || !hasError(target) {
				return fmt.Errorf("before must return nothing or a compatible error")
			}
			h.kind = "guard"
		}
	} else if !types.Identical(sig.Results(), target.Results()) {
		return fmt.Errorf("Around results must match target results")
	}
	seenNext, seenContext := false, false
	for p := range sig.Params().Variables() {
		if b, ok := opts[p.Name()]; ok {
			h.bindings = append(h.bindings, b)
			continue
		}
		switch {
		case named(p.Type(), "context", "Context"):
			if seenContext {
				return fmt.Errorf("multiple context.Context bindings are ambiguous")
			}
			seenContext = true
			if !hasContext(target) {
				return fmt.Errorf("missing context.Context")
			}
			h.bindings = append(h.bindings, binding{index: 0})
		case h.kind == "aspect" && p.Name() == "next":
			next, ok := p.Type().Underlying().(*types.Signature)
			if !ok || next.Variadic() || !types.Identical(next.Results(), target.Results()) {
				return fmt.Errorf("next must accept () or (context.Context) and return the target results")
			}
			switch {
			case next.Params().Len() == 0:
				h.nextContext = false
			case next.Params().Len() == 1 && hasContext(next):
				if !hasContext(target) {
					return fmt.Errorf("next(context.Context) requires first target parameter to be context.Context")
				}
				h.nextContext = true
			default:
				return fmt.Errorf("next must accept () or (context.Context) and return the target results")
			}
			h.bindings = append(h.bindings, binding{next: true})
			seenNext = true
		default:
			i := input(target, p.Name())
			if i < 0 {
				return fmt.Errorf("missing parameter %q or option of that name", p.Name())
			}
			actual := target.Params().At(i).Type()
			address := !types.Identical(p.Type(), actual)
			if address && !types.Identical(p.Type(), types.NewPointer(actual)) {
				return fmt.Errorf("parameter %q is %s, cannot bind to %s", p.Name(), actual, p.Type())
			}
			h.bindings = append(h.bindings, binding{index: i, address: address})
		}
	}
	if h.kind == "aspect" && !seenNext {
		return fmt.Errorf("Around advice needs a next parameter or Point")
	}
	return nil
}
