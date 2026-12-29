package aop

import (
	"bytes"
	"cmp"
	"fmt"
	"go/ast"
	"go/format"
	"go/printer"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/tools/go/ast/astutil"
)

// A standalone var initializer loses the argument type of With("…")
// or Tag[Role]("…"). Infer it from the original method value so the
// initializer stays in its file, even with aliased or private types.
func (u *unit) annotationHelper(targets []target) string {
	base := newGenerator(u).prefix + "annotation"
	var plain, slot string
	for _, t := range targets {
		for _, a := range t.annotations {
			if !a.static() {
				continue
			}
			p := a.value
			helper := base
			if rt := p.slotRuntime; rt != "" {
				// Both values must be ready before a later initializer can
				// reach this target through an interface call.
				helper += "Slot"
				slot = fmt.Sprintf("\nfunc %s[T,R interface{}](_ func(T) R,v T) (T,%s.Slot) { return v,%s.Ann(v) }\n", helper, rt, rt)
			} else {
				plain = fmt.Sprintf("\nfunc %s[T,R interface{}](_ func(T) R,v T) T {return v}\n", helper)
			}
			p.expr = &ast.CallExpr{Fun: ast.NewIdent(helper), Args: []ast.Expr{p.call.Fun, p.call.Args[0]}}
		}
	}
	return plain + slot
}

// Rewrite only validated package variables. Inserting each provider just
// before its binding preserves initialization order even in a var group.
func (u *unit) rewriteBindings(file *ast.File, providers map[*ast.ValueSpec][]*provider) bool {
	if len(u.required) == 0 && len(providers) == 0 {
		return false
	}
	changed := false
	astutil.Apply(file, func(c *astutil.Cursor) bool {
		switch n := c.Node().(type) {
		case *ast.File:
			return true
		case *ast.GenDecl:
			return n.Tok == token.VAR
		case *ast.ValueSpec:
			if bind := u.required[n]; bind != nil {
				n.Values[0] = bind
				changed = true
			}
			for _, p := range providers[n] {
				c.InsertBefore(p.declaration())
				changed = true
			}
		}
		return false
	}, nil)
	return changed
}

func (p *provider) declaration() *ast.ValueSpec {
	if p.replace != nil {
		*p.replace = ast.NewIdent(p.name)
	} else {
		p.call.Args[len(p.call.Args)-1] = ast.NewIdent(p.name)
	}
	names := []*ast.Ident{ast.NewIdent(p.name)}
	if p.slotRuntime != "" {
		names = append(names, ast.NewIdent(p.name+"Slot"))
	}
	return &ast.ValueSpec{Names: names, Values: []ast.Expr{p.expr}}
}

// One generated file owns the public and private entry points. Extracting
// bodies into ordinary functions never adds methods to a receiver's method set.
func (u *unit) emit(dir string, args *[]string, targets []target) error {
	data, usedProviders, err := u.entries(targets)
	if err != nil {
		return err
	}
	data = append(data, u.annotationHelper(withInstances(targets))...)
	providers := make(map[*ast.ValueSpec][]*provider)
	for _, p := range usedProviders {
		providers[p.spec] = append(providers[p.spec], p)
	}
	for _, src := range u.files {
		changed := u.rewriteBindings(src.syntax, providers)
		if !changed && !slices.ContainsFunc(targets, func(t target) bool { return t.file == src }) {
			continue
		}
		var b bytes.Buffer
		cfg := printer.Config{Mode: printer.SourcePos, Tabwidth: 8}
		if err := cfg.Fprint(&b, u.fset, src.syntax); err != nil {
			return err
		}
		path := filepath.Join(dir, fmt.Sprintf("%d_%s", src.index, filepath.Base(src.path)))
		if err := os.WriteFile(path, b.Bytes(), 0600); err != nil {
			return err
		}
		(*args)[src.index] = path
	}
	path := filepath.Join(dir, "hf_entries.go")
	if err := os.WriteFile(path, data, 0600); err != nil {
		return err
	}
	*args = append(*args, path)
	return nil
}

// entries builds the actual compiler input, retaining the extracted bodies
// in the original syntax trees. Preview uses identical names and imports.
func (u *unit) entries(targets []target) ([]byte, []*provider, error) {
	g := newGenerator(u)
	usedProviders := g.nameProviders(withInstances(targets))
	for i, t := range targets {
		name := g.prefix + "body" + fmt.Sprint(i)
		g.wrapper(t, name)
		if err := g.receiverParams(t); err != nil {
			return nil, nil, err
		}
		extract(t.decl, name)
	}
	for _, h := range u.bridges() {
		g.bridge(h)
	}
	var file bytes.Buffer
	// A dependency may declare a pre-generics language version. Only the
	// generated file needs the language level of the HF runtime.
	file.WriteString("//go:build go1.26\n\n")
	fmt.Fprintf(&file, "package %s\n", u.pkg.Name())
	for _, imp := range g.imports {
		fmt.Fprintf(&file, "import %s %q\n", imp.alias, imp.path)
	}
	file.Write(g.meta.Bytes())
	file.Write(g.body.Bytes())
	data, err := format.Source(file.Bytes())
	if err != nil {
		return nil, nil, fmt.Errorf("generated invalid Go in %s: %w", u.pkg.Path(), err)
	}
	return data, usedProviders, nil
}

func (g *generator) nameProviders(targets []target) []*provider {
	used := slices.Clone(g.u.exports)
	seen := map[*provider]bool{}
	add := func(p *provider) {
		if p != nil && p.owner == nil && !seen[p] {
			seen[p] = true
			used = append(used, p)
		}
	}
	for _, t := range targets {
		for _, a := range t.annotations {
			add(a.value)
		}
		for _, h := range t.hooks {
			add(h.receiver)
			for _, b := range h.bindings {
				add(b.prov)
			}
		}
	}
	// Chained WithFunc calls share Pos(). Each opening parenthesis
	// identifies the provider's source order, independent of advice parameters.
	slices.SortFunc(used, func(a, b *provider) int {
		return cmp.Compare(a.call.Lparen, b.call.Lparen)
	})
	for i, p := range used {
		if p.owner != nil {
			continue
		}
		p.name = g.prefix + "fn" + fmt.Sprint(i)
	}
	return used
}

func extract(fn *ast.FuncDecl, name string) {
	fn.Name.Name = name
	if fn.Recv == nil {
		return
	}
	// Go forbids mixing named and anonymous parameters in a function.
	fn.Type.Params.List = append(fn.Recv.List, fn.Type.Params.List...)
	for _, field := range fn.Type.Params.List {
		if len(field.Names) == 0 {
			field.Names = []*ast.Ident{ast.NewIdent("_")}
		}
	}
	fn.Recv = nil
}

type dependency struct{ path, alias string }
type generator struct {
	u             *unit
	prefix        string
	imports       []dependency
	constraints   map[*types.Package]string
	directPoint   bool
	contextBridge bool
	meta          bytes.Buffer
	body          bytes.Buffer
}

func newGenerator(u *unit) *generator {
	prefix := "hf_"
	reserve := func(name string) {
		for strings.HasPrefix(name, prefix) {
			prefix += "_"
		}
	}
	pkg := u.pkg.Scope()
	for _, name := range pkg.Names() {
		reserve(name)
	}
	for child := range pkg.Children() {
		for _, name := range child.Names() {
			reserve(name) // imports, including explicit aliases
		}
	}
	for _, obj := range u.info.Defs {
		if name, ok := obj.(*types.TypeName); ok {
			reserve(name.Name()) // type parameters are in scope throughout the wrapper
		}
	}
	g := &generator{u: u, prefix: prefix, constraints: make(map[*types.Package]string)}
	for _, pkg := range u.pkg.Imports() {
		if pkg.Path() == RuntimePath {
			g.directPoint = pkg.Scope().Lookup("BeginFull") != nil
			g.contextBridge = pkg.Scope().Lookup("GeneratedContext") != nil
		}
	}
	return g
}

func (g *generator) importAs(path string) string {
	for _, imp := range g.imports {
		if imp.path == path {
			return imp.alias
		}
	}
	alias := g.prefix + "pkg" + fmt.Sprint(len(g.imports))
	g.imports = append(g.imports, dependency{path, alias})
	return alias
}

func (g *generator) typeName(t types.Type) string {
	return types.TypeString(t, func(p *types.Package) string {
		if p == g.u.pkg {
			return ""
		}
		return g.importAs(p.Path())
	})
}

func (g *generator) line(format string, args ...any) {
	fmt.Fprintf(&g.body, format+"\n", args...)
}

type wrapper struct {
	*generator
	target
	args         []string
	results      []string
	receiver     string
	receiverType string
	ctx          string
	ctxType      string
	metaName     string
	bodyName     string
}

func (g *generator) wrapper(t target, bodyName string) {
	w := wrapper{generator: g, target: t, bodyName: bodyName, receiver: "nil"}
	var recv string
	if r := t.sig.Recv(); r != nil {
		w.receiver = g.prefix + "recv"
		w.receiverType = receiverName(r)
		if _, ok := types.Unalias(r.Type()).(*types.Pointer); ok {
			w.receiverType = "*" + w.receiverType
		}
		recv = fmt.Sprintf("(%s %s) ", w.receiver, g.typeName(r.Type()))
	}
	params := w.signature(t.sig)
	pos := g.u.fset.Position(t.decl.Name.Pos())
	g.line("//line %s:%d", pos.Filename, pos.Line)
	g.line("func %s%s%s(%s) %s {", recv, t.decl.Name, g.typeParameters(t.sig), strings.Join(params, ", "), w.returns())
	w.dispatch()
	w.entry()
	g.line("}")
}

// The continuation parameter shadows this context only for its attempt.
// A context-free target keeps all its business arguments, including arg0.
func (w *wrapper) entry() {
	if hasContext(w.declared) {
		w.ctx = w.args[0]
		w.ctxType = w.typeName(w.sig.Params().At(0).Type())
	} else if slices.ContainsFunc(w.hooks, func(h hook) bool {
		return h.replacesContext || pointParam(h.fn.Signature()) == 1
	}) {
		// The compiler's importcfg may not include context. Reference it
		// through the runtime, retaining direct imports for pinned versions.
		path, name := "context", "Context"
		if w.contextBridge {
			path, name = RuntimePath, "GeneratedContext"
		}
		pkg := w.importAs(path)
		w.ctx, w.ctxType = w.prefix+"ctx", pkg+"."+name
		w.line("%s := %s.Background()", w.ctx, pkg)
	}
	w.chain(w.hooks, nil)
}

// A function variable loses the callee's escape summary. Emit a direct
// forwarding call for private advice exposed by exported annotation specs.
func (g *generator) bridge(h hook) {
	sig := h.fn.Signature()
	name := h.fn.Name()
	if h.receiver != nil {
		name = h.receiver.name + "." + name
	}
	if sig.Variadic() || g.u.checkEmittedType(sig) != nil {
		g.line("var %s = %s", h.bridgeName(), name)
		return
	}
	w := wrapper{generator: g}
	params := w.signature(sig)
	ret := ""
	if len(w.results) > 0 {
		ret = "return "
	}
	g.line("func %s(%s) %s { %s%s(%s) }", h.bridgeName(), strings.Join(params, ", "), w.returns(), ret, name, strings.Join(w.args, ", "))
}

func (w *wrapper) signature(sig *types.Signature) []string {
	var params []string
	for i := range sig.Params().Len() {
		arg := w.prefix + "arg" + fmt.Sprint(i)
		w.args = append(w.args, arg)
		typ := sig.Params().At(i).Type()
		if sig.Variadic() && i == sig.Params().Len()-1 {
			params = append(params, arg+" ..."+w.typeName(typ.(*types.Slice).Elem()))
		} else {
			params = append(params, arg+" "+w.typeName(typ))
		}
	}
	for v := range sig.Results().Variables() {
		w.results = append(w.results, w.typeName(v.Type()))
	}
	return params
}

func (w *wrapper) returns() string {
	if len(w.results) == 0 {
		return ""
	}
	return "(" + strings.Join(w.results, ", ") + ")"
}

func (w *wrapper) metaLiteral() string {
	if w.metaName == "" {
		w.metaName = w.bodyName + "Meta"
		fmt.Fprintf(&w.meta, "var %s = %s.Meta{Package:%q,Receiver:%q,Method:%q}\n", w.metaName,
			w.importAs(RuntimePath), w.u.pkg.Path(), w.receiverType, w.decl.Name.Name)
	}
	return w.metaName
}

func (w *wrapper) providerExpr(b binding) string {
	var expr string
	if b.optFn != nil {
		if b.optFn.Pkg() == w.u.pkg {
			expr = b.optFn.Name()
		} else {
			expr = w.importAs(b.optFn.Pkg().Path()) + "." + b.optFn.Name()
		}
		if len(b.optTypeArgs) > 0 {
			expr += "[" + typeNames(b.optTypeArgs, w.typeName) + "]"
		}
		return expr
	}
	if b.prov.owner != nil && b.prov.owner != w.u.pkg {
		return w.importAs(b.prov.owner.Path()) + "." + b.prov.name
	}
	return b.prov.name
}

func (w *wrapper) chain(hooks []hook, frame *resultFrame) {
	for i, h := range hooks {
		if p := h.receiver; p != nil && (p.owner == nil || p.owner == w.u.pkg) {
			h.name = p.name + "." + h.fn.Name()
		} else if h.fn != nil && h.fn.Pkg() != w.u.pkg {
			name := h.fn.Name()
			if h.receiver != nil || !h.fn.Exported() {
				name = h.bridgeName()
			}
			h.name = w.importAs(h.fn.Pkg().Path()) + "." + name
		}
		if h.fn != nil && h.fn.Signature().TypeParams().Len() > 0 {
			h.name += w.typeArguments()
		}
		switch h.kind {
		case "after":
			if h.phasePoint {
				w.point(h, hooks[i+1:], frame)
				return
			}
			// Keep recover in a user hook from consuming a downstream panic.
			w.line("defer func() { %s(%s) }()", h.name, w.arguments(h))
		case "before", "guard":
			w.before(h, frame)
		case "point":
			w.point(h, hooks[i+1:], frame)
			return
		}
	}
	args := w.args
	if w.sig.Recv() != nil {
		args = append([]string{w.receiver}, args...)
	}
	// Advice binds the slice itself. Only the original call expands it.
	actual := strings.Join(args, ", ")
	if w.sig.Variadic() {
		actual += "..."
	}
	w.finish(w.bodyName+w.typeArguments(), actual, frame)
}

func (w *wrapper) before(h hook, frame *resultFrame) {
	var call string
	if h.phasePoint {
		// Construct the frame outside the closure so nested hooks stay on
		// the stack. Close it before entering the next layer, even on panic.
		result, ret := "", ""
		if h.kind == "guard" {
			result, ret = "error", "return "
		}
		w.line("{")
		defer w.line("}")
		point := w.beginPhase(h, nil)
		w.line("%sbefore := func() %s {", w.prefix, result)
		w.line("defer %sframe.Close()", w.prefix)
		w.line("%s%s", ret, w.pointCall(h, point))
		w.line("}")
		call = w.prefix + "before()"
	} else {
		call = h.name + "(" + w.arguments(h) + ")"
	}
	if h.kind == "before" {
		w.line("%s", call)
		return
	}
	errName := w.prefix + "err"
	w.line("if %s := %s; %s != nil {", errName, call, errName)
	if frame != nil {
		w.line("return %s", errName)
	} else {
		w.returnError(errName)
	}
	w.line("}")
}

func (w *wrapper) optionExpr(b binding) string {
	if b.ann != nil {
		return w.annotationExpr(b.ann, b.lazy)
	}
	switch b.form {
	case optFormLiteral:
		return b.literal
	case optFormLazyValue:
		return fmt.Sprintf("%s.LazyValue[%s](%s)", w.importAs(RuntimePath), w.typeName(b.elemType), b.literal)
	case optFormCall:
		fn := w.providerExpr(b)
		if b.withMeta {
			return fmt.Sprintf("%s(%s)", fn, w.metaLiteral())
		}
		return fn + "()"
	case optFormLazyCall:
		rt := w.importAs(RuntimePath)
		fn := w.providerExpr(b)
		if b.withMeta {
			typ := w.typeName(b.elemType)
			return fmt.Sprintf("%s.LazyOf(func() %s { return %s(%s) })", rt, typ, fn, w.metaLiteral())
		}
		return fmt.Sprintf("%s.LazyOf(%s)", rt, fn)
	case optFormFunc:
		return w.providerExpr(b)
	case optFormMetaClosure:
		typ := w.typeName(b.elemType)
		return fmt.Sprintf("func() %s { return %s(%s) }", typ, w.providerExpr(b), w.metaLiteral())
	}
	return b.literal
}

func (w *wrapper) arguments(h hook) string {
	var values []string
	for _, b := range h.bindings {
		if b.option != "" {
			values = append(values, w.optionExpr(b))
			continue
		}
		arg := w.args[b.index]
		if b.address {
			arg = "&" + arg
		}
		values = append(values, arg)
	}
	return strings.Join(values, ", ")
}

func (w *wrapper) returnError(err string) {
	var vars []string
	for i, typ := range w.results[:businessResults(w.declared)] {
		name := w.prefix + "out" + fmt.Sprint(i)
		w.line("var %s %s", name, typ)
		vars = append(vars, name)
	}
	w.line("return %s", strings.Join(append(vars, err), ", "))
}

// Only ProceedContext needs a parameter. Otherwise Proceed captures the arguments.
func (w *wrapper) proceedParams(h hook) string {
	if !h.replacesContext {
		return ""
	}
	return w.ctx + " " + w.ctxType
}

// Only downstream advice can rewrite an argument slot. The body already
// receives Go values by copy, as does a replacement context.
func (w *wrapper) copyArguments(h hook, tail []hook) {
	if len(tail) == 0 {
		return
	}
	args := w.args
	if h.replacesContext && hasContext(w.declared) {
		args = args[1:]
	}
	if len(args) > 0 {
		names := strings.Join(args, ", ")
		w.line("%s := %s", names, names)
	}
}

type resultFrame struct {
	name    string
	values  []string
	written string
}

// Give all Point layers in one chain the same result type. A completed
// attempt can then publish its values and presence bits in one assignment.
func (w *wrapper) declareResults() *resultFrame {
	n := businessResults(w.declared)
	if n == 0 {
		return &resultFrame{}
	}
	w.line("type %sresults struct {", w.prefix)
	for i, typ := range w.results[:n] {
		w.line("v%d %s", i, typ)
	}
	w.line("written [%d]bool", n)
	w.line("}")
	return w.newFrame(w.prefix + "result")
}

func (w *wrapper) newFrame(name string) *resultFrame {
	w.line("var %s %sresults", name, w.prefix)
	frame := &resultFrame{name: name, written: name + ".written"}
	for i := range businessResults(w.declared) {
		frame.values = append(frame.values, fmt.Sprintf("%s.v%d", name, i))
	}
	return frame
}

func (f *resultFrame) withError(name string) string {
	return strings.Join(append(slices.Clone(f.values), name), ", ")
}

// Only a real Go return supplies every value, even when it includes an error.
// A rejected guard never reaches this assignment.
func (w *wrapper) finish(fn, args string, frame *resultFrame) {
	call := fn + "(" + args + ")"
	if len(w.results) == 0 {
		w.line("%s", call)
		if frame != nil {
			w.line("return nil")
		}
		return
	}
	if frame == nil || len(frame.values) == 0 {
		w.line("return %s", call)
		return
	}

	var lhs string
	errName := "nil"
	if hasError(w.declared) {
		errName = w.prefix + "err"
		w.line("var %s error", errName)
		lhs = frame.withError(errName)
	} else {
		lhs = strings.Join(frame.values, ", ")
	}
	w.line("%s = %s", lhs, call)
	for i := range frame.values {
		w.line("%s[%d] = true", frame.written, i)
	}
	w.line("return %s", errName)
}

func (w *wrapper) pointSlots(h hook, frame *resultFrame) []string {
	rt := w.importAs(RuntimePath)
	var slots []string
	for _, typ := range h.reads {
		for _, a := range w.annotations {
			if !types.Identical(typ, a.typ) {
				continue
			}
			if a.static() {
				a.value.slotRuntime = rt
				slots = append(slots, a.value.name+"Slot")
			} else {
				slots = append(slots, fmt.Sprintf("%s.Ann(%s)", rt, w.annotationExpr(a, false)))
			}
		}
	}
	for _, slot := range h.slots {
		if slot.name != "" {
			slots = append(slots, fmt.Sprintf("%s.Input(%q,&%s)", rt, slot.name, w.args[slot.index]))
		} else {
			slots = append(slots, fmt.Sprintf("%s.Output(%d,&%s)", rt, slot.index, frame.values[slot.index]))
		}
	}
	return slots
}

// Nested Point layers return only an error to Proceed. The outermost
// layer restores the target's original signature.
func (w *wrapper) point(h hook, tail []hook, frame *resultFrame) {
	if frame != nil {
		if h.kind == "after" {
			w.after(h, tail, frame)
		} else {
			w.line("return %s", w.invokePoint(h, tail, frame))
		}
		return
	}
	frame = w.declareResults()
	errName := w.prefix + "err"
	if h.kind == "after" {
		w.line("%s := func() error {", errName)
		w.after(h, tail, frame)
		w.line("}()")
	} else {
		w.line("%s := %s", errName, w.invokePoint(h, tail, frame))
	}
	if hasError(w.declared) {
		w.line("return %s", frame.withError(errName))
		return
	}
	w.line("if %s != nil {", errName)
	w.line("panic(%s)", errName)
	w.line("}")
	if len(frame.values) > 0 {
		w.line("return %s", strings.Join(frame.values, ", "))
	}
}

func (w *wrapper) pointCall(h hook, point string) string {
	args := point
	if hasContext(h.fn.Signature()) {
		args = w.ctx + ", " + args
	}
	if opts := w.arguments(h); opts != "" {
		args += ", " + opts
	}
	return h.name + "(" + args + ")"
}

func (w *wrapper) pointBody(tail []hook, frame *resultFrame) {
	if len(frame.values) == 0 {
		w.chain(tail, frame)
		return
	}
	w.line("%s = %sresults{}", frame.name, w.prefix)
	if len(tail) == 0 {
		// Go assigns the tuple only after the body returns normally.
		w.chain(nil, frame)
		return
	}
	// Inner advice can panic even after the body wrote its results.
	// Keep those writes private until the entire attempt returns.
	attempt := w.newFrame(frame.name + "Try")
	w.line("%serr := func() error {", w.prefix)
	w.chain(tail, attempt)
	w.line("}()")
	w.line("%s = %s", frame.name, attempt.name)
	w.line("return %serr", w.prefix)
}

func (f *resultFrame) presence() string {
	if len(f.values) == 0 {
		return "nil"
	}
	return f.written + "[:]"
}

func (w *wrapper) pointReceiver(h hook) string {
	if len(h.receivers) > 0 {
		return w.receiver
	}
	return "nil"
}

func (w *wrapper) beginPhase(h hook, frame *resultFrame) string {
	ctor := "BeginBefore"
	args := []string{"&" + w.metaLiteral(), w.pointReceiver(h)}
	if h.kind == "after" {
		ctor = "BeginAfter"
		args = append(args, frame.presence(), w.prefix+"err", w.prefix+"returned")
	}
	args = append(args, w.pointSlots(h, frame)...)
	name, point := w.prefix+"frame", w.prefix+"point"
	w.line("%s, %s := %s.%s(%s)", name, point, w.importAs(RuntimePath), ctor, strings.Join(args, ", "))
	return point
}

// Run After on every exit, but only expose results once every inner defer
// has completed. The outer layer publishes the frame after this hook returns.
func (w *wrapper) after(h hook, tail []hook, frame *resultFrame) {
	w.line("var %serr error", w.prefix)
	w.line("var %sreturned bool", w.prefix)
	w.line("defer func() {")
	point := w.beginPhase(h, frame)
	w.line("defer %sframe.Close()", w.prefix)
	w.line("%s", w.pointCall(h, point))
	w.line("}()")
	w.line("%serr = func() error {", w.prefix)
	w.chain(tail, frame)
	w.line("}()")
	w.line("%sreturned = true", w.prefix)
	w.line("return %serr", w.prefix)
}

func (w *wrapper) invokePoint(h hook, tail []hook, frame *resultFrame) string {
	slots := w.pointSlots(h, frame)
	written, recv := frame.presence(), w.pointReceiver(h)
	w.line("%sproceed := func(%s) error {", w.prefix, w.proceedParams(h))
	w.copyArguments(h, tail)
	w.pointBody(tail, frame)
	w.line("}")
	if !w.directPoint {
		return w.legacyPoint(h, recv, written, slots)
	}

	// Void advice forwards downstream errors. Only an infallible body
	// with no intervening hooks can skip that state.
	void := h.fn.Signature().Results().Len() == 0
	forward := void && (hasError(w.declared) || len(tail) > 0)
	rt := w.importAs(RuntimePath)
	meta, proceed := "&"+w.metaLiteral(), w.prefix+"proceed"
	var ctor string
	var args []string
	switch {
	case h.replacesContext && h.writesContext:
		ctor, args = "BeginContext", []string{meta, recv, written, "&" + w.ctx, proceed}
	case h.replacesContext:
		ctor, args = "BeginFull", []string{meta, recv, written, "nil", w.ctx, proceed}
	case forward || h.usesError || len(h.receivers) > 0:
		ctor, args = "BeginFull", []string{meta, recv, written, proceed, "nil", "nil"}
	default:
		ctor, args = "Begin", []string{meta, written, proceed}
	}
	name := w.prefix + "frame"
	w.line("%s := %s.%s(%s)", name, rt, ctor, strings.Join(append(args, slots...), ", "))
	w.line("defer %s.Close()", name)
	point := name + ".Point()"
	call := w.pointCall(h, point)
	if void {
		w.line("%s", call)
		call = "nil"
		if forward {
			call = rt + ".Error(" + point + ")"
		}
	}
	return name + ".Finish(" + call + ")"
}

// Older applications may pin a runtime that only exports the Invoke bridges.
func (w *wrapper) legacyPoint(h hook, recv, written string, slots []string) string {
	rt := w.importAs(RuntimePath)
	point := w.prefix + "point"
	call := w.pointCall(h, point)
	bridge, params := "Invoke", point+" "+rt+".Point"
	var args []string
	if h.replacesContext {
		bridge += "Context"
		params = w.proceedParams(h) + ", " + params
		args = append(args, w.ctx)
	}
	ret := " error"
	if h.fn.Signature().Results().Len() == 0 {
		bridge += "Void"
		ret = ""
	} else {
		call = "return " + call
	}
	advice := fmt.Sprintf("func(%s)%s { %s }", params, ret, call)
	args = append(args, w.metaLiteral(), recv, written, advice, w.prefix+"proceed")
	return rt + "." + bridge + "(" + strings.Join(append(args, slots...), ", ") + ")"
}
