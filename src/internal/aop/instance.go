package aop

import (
	"go/ast"
	"go/types"
	"slices"
	"strconv"
	"strings"
)

// Let go/types resolve aliases, constraints and the method's actual receiver.
// A method value or a promoted method must never select a broader declaration.
func (u *unit) boundTarget(expr ast.Expr, targets map[types.Object]*target) *target {
	base, indexed := unwrapInstantiation(expr)
	fn := u.function(base, true)
	if fn == nil {
		return nil
	}
	t := targets[fn.Origin()]
	if t == nil || typeParams(t.sig).Len() == 0 {
		return t
	}
	var args *types.TypeList
	sig := fn.Signature()
	if recv := sig.Recv(); recv != nil {
		args = receiverArgs(recv)
	} else if indexed {
		inst := u.info.Instances[callee(base)]
		args = inst.TypeArgs
		sig, _ = inst.Type.(*types.Signature)
	}
	if sig == nil || args.Len() != typeParams(t.sig).Len() {
		return nil
	}
	concrete := slices.Collect(args.Types())
	for _, v := range t.instances {
		if slices.EqualFunc(v.concrete, concrete, types.Identical) {
			return v
		}
	}
	v := &target{file: t.file, decl: t.decl, sig: sig, declared: t.sig, concrete: concrete}
	v.suffix = "[" + u.instanceNames(expr, concrete) + "]"
	t.instances = append(t.instances, v)
	return v
}

// A receiver alias can hide a whole list of arguments. Choose one file
// where they can all be named, preferring the binding's own imports.
func (u *unit) instanceNames(expr ast.Expr, args []types.Type) string {
	var fallback string
	for _, file := range u.files {
		binding := file.syntax.Pos() <= expr.Pos() && expr.Pos() < file.syntax.End()
		if !binding && fallback != "" {
			continue
		}
		complete := true
		qualify := func(pkg *types.Package) string {
			if pkg == u.pkg {
				return ""
			}
			for _, spec := range file.syntax.Imports {
				imp := u.info.PkgNameOf(spec)
				if imp != nil && imp.Imported() == pkg && imp.Name() != "_" {
					return strings.TrimPrefix(imp.Name(), ".")
				}
			}
			complete = false
			return pkg.Name()
		}
		names := typeNames(args, func(t types.Type) string { return types.TypeString(t, qualify) })
		if complete {
			if binding {
				return names
			}
			fallback = names
		}
	}
	if fallback != "" {
		return fallback
	}
	return typeNames(args, func(t types.Type) string { return types.TypeString(t, types.RelativeTo(u.pkg)) })
}

// Inherit declaration-wide advice before validation. Each instance needs
// independent binding slots and annotation overrides, but shared providers.
func (t *target) inherit(base *target) {
	t.hooks = append(slices.Clone(base.hooks), t.hooks...)
	for _, a := range base.annotations {
		copy := *a
		t.annotations = append(t.annotations, &copy)
	}
}

// Planning and inspection see each concrete chain. Code generation
// still emits exactly one entry point for each original declaration.
func withInstances(targets []target) []target {
	all := slices.Clip(targets)
	for _, t := range targets {
		for _, v := range t.instances {
			all = append(all, *v)
		}
	}
	return all
}

// This check is also used before annotation specs have expanded into hooks.
func (t *target) woven() bool {
	return len(t.hooks) > 0 ||
		slices.ContainsFunc(t.annotations, func(a *annotation) bool { return a.spec != nil }) ||
		slices.ContainsFunc(t.instances, (*target).woven)
}

// The weaver validates generic advice both for the declaration and
// for each exact binding. Use the same arguments in both phases.
func (t target) typeArgs() []types.Type {
	if t.concrete != nil {
		return t.concrete
	}
	var args []types.Type
	for p := range typeParams(t.sig).TypeParams() {
		args = append(args, p)
	}
	return args
}

func typeNames(args []types.Type, name func(types.Type) string) string {
	var names []string
	for _, arg := range args {
		names = append(names, name(arg))
	}
	return strings.Join(names, ", ")
}

func (w *wrapper) typeArguments() string {
	if args := w.target.typeArgs(); len(args) > 0 {
		return "[" + typeNames(args, w.typeName) + "]"
	}
	return ""
}

// The zero-size marker compares the complete type argument list, including
// parameters that never appear in the signature. Keep the body call direct
// so the compiler can still see its escape summary.
func (w *wrapper) dispatch() {
	if len(w.instances) == 0 {
		return
	}
	w.line("switch interface{}([0]func(%s){}).(type) {", typeNames(w.target.typeArgs(), w.typeName))
	for _, t := range w.instances {
		if len(t.hooks) == 0 {
			continue
		}
		w.line("case [0]func(%s):", typeNames(t.concrete, w.typeName))
		w.instance(t)
	}
	w.line("}")
}

// A type switch does not narrow T in Go. Assert the address of each
// changed parameter/result to preserve typed nils and interface values.
func (w *wrapper) instance(t *target) {
	inner := *w
	inner.target = *t
	inner.results = nil
	var names, values []string
	for i := range t.sig.Results().Len() {
		typ := t.sig.Results().At(i).Type()
		inner.results = append(inner.results, w.typeName(typ))
		name := w.prefix + "out" + strconv.Itoa(i)
		names = append(names, name)
		if !types.Identical(w.sig.Results().At(i).Type(), typ) {
			name = "*interface{}(&" + name + ").(*" + w.results[i] + ")"
		}
		values = append(values, name)
	}
	lhs := ""
	if len(names) > 0 {
		lhs = strings.Join(names, ", ") + " := "
	}
	w.line("%sfunc() %s {", lhs, inner.returns())
	if recv := t.sig.Recv(); recv != nil {
		w.line("%s := *interface{}(&%s).(*%s)", w.receiver, w.receiver, w.typeName(recv.Type()))
	}
	for i, name := range w.args {
		typ := t.sig.Params().At(i).Type()
		if !types.Identical(w.sig.Params().At(i).Type(), typ) {
			w.line("%s := *interface{}(&%s).(*%s)", name, name, w.typeName(typ))
		}
	}
	inner.entry()
	w.metaName = inner.metaName
	w.line("}()")
	w.line("return %s", strings.Join(values, ", "))
}
