package aop

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"github.com/hyperf/hf/src/internal/aopcomments"
)

type target struct {
	file        *source
	decl        *ast.FuncDecl
	sig         *types.Signature // Concrete slot types after instantiation.
	declared    *types.Signature // Only declared context and error slots are special.
	concrete    []types.Type
	suffix      string
	instances   []*target
	hooks       []hook
	annotations []*annotation
}

type hook struct {
	ann             *annotation
	reads           []types.Type
	kind            string
	name            string
	priority        int
	pos             token.Pos
	fn              *types.Func
	receiver        *provider // advice instance captured at binding, distinct from the target receiver
	options         []option
	patterns        []string
	excluded        []string
	receivers       []types.Type
	bindings        []binding
	slots           []slot
	phasePoint      bool
	requireContext  bool
	usesError       bool
	replacesContext bool
	writesContext   bool
}

func (u *unit) collect() ([]*target, error) {
	// Keep declaration order deterministic even when a Bind appears in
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
			t := &target{file: f, decl: fn, sig: obj.Signature(), declared: obj.Signature()}
			byFunc[obj] = t
			declarations = append(declarations, t)
			if fn.Doc != nil {
				attached[fn.Doc] = t
			}
		}
		if u.external != "" && f.path != u.external {
			continue
		}
		ignored, err := aopcomments.Filter(f.syntax)
		if err != nil {
			return nil, u.errorf(f.syntax.Pos(), "%v", err)
		}
		for _, group := range f.syntax.Comments {
			if ignored[group.List[0]] {
				continue
			}
			t := attached[group]
			hooks, err := u.directives(group, t)
			if err != nil {
				return nil, err
			}
			if len(hooks) > 0 {
				t.hooks = hooks
			}
		}
	}
	if err := u.declarations(declarations, byFunc); err != nil {
		return nil, err
	}
	for _, t := range declarations {
		for i := range t.hooks {
			h := &t.hooks[i]
			if h.fn == nil {
				var err error
				h.fn, err = u.resolve(t.file, h.name)
				if err != nil {
					return nil, u.errorf(h.pos, "%s on %s: %v", h.name, t.decl.Name, err)
				}
			}
		}
		for _, v := range t.instances {
			v.inherit(t)
			declarations = append(declarations, v)
		}
	}
	u.advice = byFunc
	return declarations, nil
}

func (u *unit) plan() ([]target, error) {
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
	var targets []target
	for _, t := range declarations {
		if err := u.prepare(t); err != nil {
			return nil, err
		}
		if t.concrete == nil && (len(t.annotations) > 0 || len(t.hooks) > 0 || len(t.instances) > 0) {
			targets = append(targets, *t)
		}
	}
	return targets, nil
}

func (u *unit) prepare(t *target) error {
	if err := u.expand(t); err != nil {
		return err
	}
	if !t.woven() {
		return nil
	}
	if t.concrete == nil {
		if err := u.checkTypeParams(t); err != nil {
			return err
		}
	}
	if err := u.checkEmittedType(t.sig); err != nil {
		return err
	}
	if len(t.hooks) == 0 {
		return nil
	}
	fn := t.decl
	bound := t.hooks[0].pos
	if fn.Body == nil || fn.Name.Name == "_" || (fn.Name.Name == "init" && fn.Recv == nil) {
		return u.errorf(bound, "unsupported target %s at %s", t.name(), u.at(fn.Pos()))
	}
	if err := u.checkBody(fn); err != nil {
		return u.errorf(bound, "%s: %v", t.name(), err)
	}
	slices.SortStableFunc(t.hooks, func(a, b hook) int {
		return cmp.Or(cmp.Compare(b.priority, a.priority), cmp.Compare(a.pos, b.pos))
	})
	seen := map[string]bool{}
	for i := range t.hooks {
		h := &t.hooks[i]
		key := h.identity()
		if seen[key] {
			return u.errorf(h.pos, "duplicate advice %s on %s", h.name, t.name())
		}
		seen[key] = true
		if err := u.bindAdvice(*t, h); err != nil {
			return u.errorf(h.pos, "%s on %s: %v", h.name, t.name(), err)
		}
		if err := u.checkBuiltins(*t, *h); err != nil {
			return err
		}
	}
	return nil
}

func (u *unit) resolve(file *source, name string) (*types.Func, error) {
	qualifier, member, qualified := strings.Cut(name, ".")
	if !qualified {
		fn, ok := u.pkg.Scope().Lookup(name).(*types.Func)
		if !ok {
			return nil, fmt.Errorf("expected a different function in the same package")
		}
		return fn, nil
	}
	var found *types.Package
	for _, spec := range file.syntax.Imports {
		obj := u.info.Implicits[spec]
		if spec.Name != nil {
			obj = u.info.Defs[spec.Name]
		}
		imp, ok := obj.(*types.PkgName)
		if !ok {
			continue
		}
		if imp.Name() != qualifier && !(imp.Name() == "_" && imp.Imported().Name() == qualifier) {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("ambiguous import %q", qualifier)
		}
		found = imp.Imported()
	}
	if found == nil {
		return nil, fmt.Errorf("import %q in the target file or use aop.Bind", qualifier)
	}
	fn, ok := found.Scope().Lookup(member).(*types.Func)
	if !ok || !fn.Exported() {
		return nil, fmt.Errorf("expected exported package function %s", name)
	}
	return fn, nil
}

func (u *unit) checkBuiltins(t target, h hook) error {
	var names []string
	switch {
	case h.kind == "guard" || h.phasePoint && h.kind == "before":
		names = []string{"nil"}
		if h.phasePoint && h.kind == "guard" {
			names = append(names, "error")
		}
	case h.kind == "point" || h.phasePoint:
		names = []string{"nil", "error", "bool", "true"}
		if !hasError(t.declared) {
			names = append(names, "panic")
		}
	}
	// A type parameter can turn an advice call into a valid type conversion.
	params := typeParams(t.declared)
	if params.Len() > 0 {
		for _, b := range h.bindings {
			if b.lazy {
				if err := u.checkShadow(params, b.ann.typ); err != nil {
					return err
				}
			}
			if b.form == optFormLazyValue || b.withMeta {
				if err := u.checkShadow(params, b.elemType); err != nil {
					return err
				}
			}
			for _, arg := range b.optTypeArgs {
				if err := u.checkShadow(params, arg); err != nil {
					return err
				}
			}
		}
	}
	for param := range params.TypeParams() {
		name := param.Obj().Name()
		if h.receiver == nil && h.fn.Pkg() == u.pkg && h.fn.Name() == name {
			return u.errorf(param.Obj().Pos(), "type parameter %s shadows advice", name)
		}
		for _, b := range h.bindings {
			if b.optFn != nil && b.optFn.Pkg() == u.pkg && b.optFn.Name() == name {
				return u.errorf(param.Obj().Pos(), "type parameter %s shadows option provider", name)
			}
		}
		if slices.Contains(names, name) {
			return u.errorf(param.Obj().Pos(), "type parameter shadows predeclared %s needed by the wrapper", name)
		}
	}
	for _, name := range names {
		if err := u.checkPredeclared(name); err != nil {
			return err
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
	case declaredType:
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

func (u *unit) directives(group *ast.CommentGroup, t *target) ([]hook, error) {
	var hooks []hook
	for _, comment := range group.List {
		text, ok := strings.CutPrefix(comment.Text, "//hyperf:")
		if !ok {
			continue
		}
		kind, rest := field(text)
		if kind == "repeat" {
			return nil, u.errorf(comment.Pos(), "use //hyperf:aspect instead of //hyperf:repeat")
		}
		if kind != "before" && kind != "aspect" {
			// Ignore other HF directives such as provide, route, command, weave.
			continue
		}
		pos := comment.Pos()
		if t == nil || t.decl.Body == nil {
			return nil, u.errorf(pos, "//hyperf:%s directive must precede a function or method body", kind)
		}
		h, err := u.hook(pos, kind, rest)
		if err != nil {
			return nil, err
		}
		hooks = append(hooks, h)
	}
	return hooks, nil
}

func (u *unit) hook(pos token.Pos, kind, rest string) (hook, error) {
	h := hook{kind: kind, pos: pos}
	h.name, rest = field(rest)
	if !functionName(h.name) {
		return h, u.errorf(pos, "//hyperf:%s needs a package function name", kind)
	}
	if err := h.parseOptions(rest); err != nil {
		return h, u.errorf(pos, "%s: %v", h.name, err)
	}
	return h, nil
}

func functionName(name string) bool {
	pkg, fn, qualified := strings.Cut(name, ".")
	return token.IsIdentifier(pkg) && pkg != "_" && (!qualified || token.IsIdentifier(fn) && fn != "_")
}
