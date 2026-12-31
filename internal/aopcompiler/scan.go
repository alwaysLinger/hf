package aopcompiler

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"github.com/hyperf/hf/internal/aopcomments"
)

type target struct {
	file          *source
	decl          *ast.FuncDecl
	sig, original *types.Signature
	hooks         []hook
	annotations   []*annotation
	guards        []guard
	instances     []*target
	typeArgs      []types.Type
}

type hook struct {
	spec                         *ast.ValueSpec
	fn                           *types.Func
	name, bridge                 string
	pos                          token.Pos
	symbol                       types.Object
	typeArgs                     []types.Type
	value                        *provider
	priority                     int
	explicit                     bool
	requireContext, requireError bool
	patterns, excluded           []string
	ann                          *annotation

	// Accesses inferred from the concrete Process or function body.
	slots                      []slot
	reads                      []*annotation
	receivers                  []types.Type
	proceedContext, setContext bool
	dynamic                    bool
	dynamicReason              string
}

func (h *hook) markDynamic(reason string) {
	if !h.dynamic {
		h.dynamic = true
		h.dynamicReason = reason
	}
}

func (u *unit) processAspect(t *target) aspectMatch {
	if t.decl.Recv == nil || t.decl.Name.Name != "Process" {
		return notAspect
	}
	return u.matchAspect(t.original)
}

// variants includes the declaration and every explicitly selected instance.
func (t *target) variants() []*target {
	return append([]*target{t}, t.instances...)
}

func (t target) woven() bool {
	return len(t.hooks) > 0 || slices.ContainsFunc(t.instances, func(i *target) bool { return len(i.hooks) > 0 })
}

func wovenTargets(targets []target) []target {
	return slices.DeleteFunc(targets, func(t target) bool { return !t.woven() })
}

func (u *unit) collect() ([]*target, error) {
	// Keep declaration order deterministic even when a Weave appears in
	// another file or before its target.
	var declarations []*target
	byFunc := make(map[types.Object]*target)
	for _, f := range u.files {
		attached := map[*ast.CommentGroup]*target{}
		for _, d := range f.syntax.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			obj, ok := u.info.Defs[fn.Name].(*types.Func)
			if !ok {
				continue
			}
			t := &target{file: f, decl: fn, sig: obj.Signature(), original: obj.Signature()}
			byFunc[obj] = t
			declarations = append(declarations, t)
			if fn.Doc != nil {
				attached[fn.Doc] = t
			}
		}
		if u.dependency && u.binding == "" {
			continue
		}
		ignored, err := aopcomments.Scan(u.fset, f.syntax)
		if err != nil {
			return nil, err
		}
		if u.dependency && f.path != u.binding {
			continue
		}
		for _, group := range f.syntax.Comments {
			if ignored[group.List[0]] {
				continue
			}
			t := attached[group]
			if err := u.directives(group, t); err != nil {
				return nil, err
			}
		}
	}
	u.advice = byFunc
	if err := u.declarations(declarations); err != nil {
		return nil, err
	}
	// An exact instance inherits declaration-wide rules, independently of
	// whether those rules appeared earlier or later in the package.
	for _, t := range declarations {
		for _, inst := range t.instances {
			inst.hooks = slices.Concat(t.hooks, inst.hooks)
			inst.annotations = slices.Concat(t.annotations, inst.annotations)
		}
	}
	return declarations, nil
}

// Resolve the effective hooks before analyzing any bodies. Deferred helpers
// must see the same listeners and instance-specific rules as the wrapper.
func (u *unit) resolveTargets() ([]*target, error) {
	declarations, err := u.collect()
	if err != nil {
		return nil, err
	}
	// Imported declarations are initially known through gc export data.
	// Resolve their source once, then share type identity with the target.
	if err := u.loadAdvice(declarations); err != nil {
		return nil, err
	}
	if len(u.deps.source) > 0 {
		if err := u.typecheck(u.pkg.Path()); err != nil {
			return nil, err
		}
		declarations, err = u.collect()
		if err != nil {
			return nil, err
		}
	}
	if err := u.expandTargets(declarations); err != nil {
		return nil, err
	}
	return declarations, nil
}

func (u *unit) plan() ([]target, error) {
	declarations, err := u.resolveTargets()
	if err != nil {
		return nil, err
	}
	// A listener is an aspect declaration even without local subscribers.
	if len(u.listeners) > 0 {
		if err := u.checkPredeclared("error"); err != nil {
			return nil, err
		}
	}
	for _, l := range u.listeners {
		for i := range l.hooks {
			if err := u.checkAspect(&l.hooks[i], nil); err != nil {
				return nil, u.errorf(l.pos, "OnAnnotation[%s]: %v", l.typ, err)
			}
		}
	}
	for _, p := range u.providers {
		if p.nullable {
			for _, name := range []string{"panic", "nil", "bool"} {
				if err := u.checkPredeclared(name); err != nil {
					return nil, err
				}
			}
			break
		}
	}
	var targets []target
	for _, t := range declarations {
		if !t.woven() && len(t.annotations) == 0 && len(t.instances) == 0 {
			continue
		}
		if err := u.validateTarget(t); err != nil {
			return nil, err
		}
		for _, inst := range t.variants() {
			if err := u.bindChain(inst); err != nil {
				return nil, err
			}
		}
		targets = append(targets, *t)
	}
	if err := u.checkInitializers(targets); err != nil {
		return nil, err
	}
	return targets, nil
}

func (u *unit) validateTarget(t *target) error {
	fn := t.decl
	unsupported := fn.Body == nil || fn.Name.Name == "_" || fn.Name.Name == "init" && fn.Recv == nil
	if !unsupported && (len(t.hooks) > 0 || len(t.annotations) > 0) {
		switch u.processAspect(t) {
		case isAspect:
			unsupported = true
		case unknownAspect:
			return u.errorf(fn.Pos(), "cannot determine whether %s implements aop.Aspect; choose an exact instance", t.name())
		}
	}
	if unsupported {
		return u.errorf(fn.Pos(), "unsupported target %s; choose a directly declared Go body other than Aspect.Process", t.name())
	}
	if err := u.checkBody(fn); err != nil {
		return err
	}
	if !t.woven() {
		return nil
	}
	if err := u.checkEmittedType(t.sig); err != nil {
		return err
	}
	names := []string{"nil", "error", "bool", "true", "false"}
	if !hasError(t.sig) {
		names = append(names, "panic")
	}
	if len(t.instances) > 0 {
		names = append(names, "any")
	}
	for _, name := range names {
		if err := u.checkPredeclared(name); err != nil {
			return err
		}
	}
	return nil
}

func (u *unit) bindChain(t *target) error {
	slices.SortStableFunc(t.hooks, func(a, b hook) int {
		return cmp.Or(cmp.Compare(b.priority, a.priority), cmp.Compare(a.pos, b.pos))
	})
	seen := make(map[types.Object][]*hook)
	for i := range t.hooks {
		h := &t.hooks[i]
		if h.symbol != nil {
			// A generic function's origin is shared by all instantiations.
			for _, prev := range seen[h.symbol] {
				if slices.EqualFunc(prev.typeArgs, h.typeArgs, types.Identical) {
					return u.errorf(h.pos, "duplicate aspect %s on %s; first bound at %s", h.name, t.name(), u.at(prev.pos))
				}
			}
			seen[h.symbol] = append(seen[h.symbol], h)
		}
		if err := u.bindAdvice(*t, h); err != nil {
			return u.errorf(h.pos, "%s on %s (declared at %s): %v", h.name, t.name(), u.at(t.decl.Name.Pos()), err)
		}
	}
	return nil
}

func (u *unit) checkPredeclared(name string) error {
	if obj := u.pkg.Scope().Lookup(name); obj != nil {
		return u.errorf(obj.Pos(), "package declaration shadows predeclared %s needed by the wrapper", name)
	}
	return nil
}

// checkEmittedType verifies that a type printed into hf_entries.go is neither
// shadowed by a package declaration nor an unexported symbol from another package.
func (u *unit) checkEmittedType(t types.Type) error {
	return walkType(t, func(cur types.Type) error {
		switch x := cur.(type) {
		case *types.Basic:
			if x.Kind() == types.Invalid || x.Kind() == types.UnsafePointer {
				return nil
			}
			return u.checkPredeclared(x.Name())
		case interface{ Obj() *types.TypeName }:
			obj := x.Obj()
			if obj.Pkg() == nil {
				return u.checkPredeclared(obj.Name())
			}
			if obj.Pkg() != u.pkg && !obj.Exported() {
				return fmt.Errorf("type %s is unexported and cannot be referenced in generated wrapper", t)
			}
		}
		return nil
	})
}

// walkType visits every type node printed directly by types.TypeString,
// without descending into named definitions or Signature.Recv.
func walkType(t types.Type, visit func(types.Type) error) error {
	if t == nil {
		return nil
	}
	if err := visit(t); err != nil {
		return err
	}
	switch x := t.(type) {
	case interface {
		Obj() *types.TypeName
		TypeArgs() *types.TypeList
	}:
		for arg := range x.TypeArgs().Types() {
			if err := walkType(arg, visit); err != nil {
				return err
			}
		}
	case *types.Map:
		if err := walkType(x.Key(), visit); err != nil {
			return err
		}
		return walkType(x.Elem(), visit)
	case interface{ Elem() types.Type }:
		return walkType(x.Elem(), visit)
	case *types.Struct:
		for f := range x.Fields() {
			if err := walkType(f.Type(), visit); err != nil {
				return err
			}
		}
	case *types.Tuple:
		for v := range x.Variables() {
			if err := walkType(v.Type(), visit); err != nil {
				return err
			}
		}
	case *types.Signature:
		// types.TypeString never emits Recv(), and unnamed interface methods
		// point Recv() back to the interface itself.
		if err := walkType(x.Params(), visit); err != nil {
			return err
		}
		return walkType(x.Results(), visit)
	case *types.Interface:
		for emb := range x.EmbeddedTypes() {
			if err := walkType(emb, visit); err != nil {
				return err
			}
		}
		for m := range x.ExplicitMethods() {
			if err := walkType(m.Type(), visit); err != nil {
				return err
			}
		}
	case *types.Union:
		for term := range x.Terms() {
			if err := walkType(term.Type(), visit); err != nil {
				return err
			}
		}
	}
	return nil
}

// Extracting a deferred function's body adds a stack frame between the
// deferred call and recover. Nested function literals have their own frame.
func (u *unit) checkBody(fn *ast.FuncDecl) error {
	var err error
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			id, ok := ast.Unparen(x.Fun).(*ast.Ident)
			if ok && u.info.Uses[id] == types.Universe.Lookup("recover") {
				err = u.errorf(x.Pos(), "direct recover in %s would change semantics after weaving", fn.Name)
			}
		}
		return err == nil
	})
	return err
}
