package aopcompiler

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
)

// One generated file owns the public and private entry points. Extracting
// bodies into ordinary functions never adds methods to a receiver's method set.
func (u *unit) emit(dir string, args *[]string, targets []target) error {
	data, usedProviders, err := u.entries(targets)
	if err != nil {
		return err
	}
	for _, src := range u.files {
		hasTarget := slices.ContainsFunc(targets, func(t target) bool { return t.file == src })
		var owned []*provider
		for _, p := range usedProviders {
			if p.file == src {
				owned = append(owned, p)
			}
		}
		// Disarm only the validated declarations in the temporary compiler input.
		for spec, inner := range u.required {
			if spec.Pos() >= src.syntax.Pos() && spec.End() <= src.syntax.End() {
				spec.Values[0] = inner
				hasTarget = true
			}
		}
		if !hasTarget && len(owned) == 0 {
			continue
		}
		// Insert providers immediately before their Bind, including inside
		// grouped var declarations. Appending them to the file reorders
		// side effects relative to unrelated initializers.
		before := make(map[ast.Spec][]ast.Spec)
		for _, p := range owned {
			p.call.Args[len(p.call.Args)-1] = ast.NewIdent(p.name)
			before[p.spec] = append(before[p.spec], &ast.ValueSpec{
				Names:  []*ast.Ident{ast.NewIdent(p.name)},
				Values: []ast.Expr{p.expr},
			})
		}
		for _, decl := range src.syntax.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR || len(before) == 0 {
				continue
			}
			for i, spec := range slices.Backward(gen.Specs) {
				if vars := before[spec]; len(vars) > 0 {
					gen.Specs = slices.Insert(gen.Specs, i, vars...)
					delete(before, spec)
				}
			}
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
	usedProviders := g.nameProviders(targets)
	for i, t := range targets {
		name := g.prefix + "body" + fmt.Sprint(i)
		g.wrapper(t, name)
		extract(t.decl, name)
	}
	var file bytes.Buffer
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
	for _, t := range targets {
		for _, a := range t.annotations {
			if !seen[a.value] {
				seen[a.value] = true
				used = append(used, a.value)
			}
		}
		for _, h := range t.hooks {
			for _, b := range h.bindings {
				if b.prov != nil && b.prov.owner == nil && !seen[b.prov] {
					seen[b.prov] = true
					used = append(used, b.prov)
				}
			}
		}
	}
	// Preserve source declaration order so hoisted package-level var
	// initializers run in the exact order written by the user.
	slices.SortFunc(used, func(a, b *provider) int {
		return cmp.Compare(a.call.Pos(), b.call.Pos())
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
	u       *unit
	prefix  string
	imports []dependency
	meta    bytes.Buffer
	body    bytes.Buffer
}

func newGenerator(u *unit) *generator {
	prefix := "hf_"
	reserve := func(scope *types.Scope) {
		for _, name := range scope.Names() {
			for strings.HasPrefix(name, prefix) {
				prefix += "_"
			}
		}
	}
	pkg := u.pkg.Scope()
	reserve(pkg)
	for child := range pkg.Children() {
		reserve(child) // imports, including explicit aliases
	}
	return &generator{u: u, prefix: prefix}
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
	var params []string
	for i := range t.sig.Params().Len() {
		arg := g.prefix + "arg" + fmt.Sprint(i)
		w.args = append(w.args, arg)
		params = append(params, arg+" "+g.typeName(t.sig.Params().At(i).Type()))
	}
	for v := range t.sig.Results().Variables() {
		w.results = append(w.results, g.typeName(v.Type()))
	}
	pos := g.u.fset.Position(t.decl.Name.Pos())
	g.line("//line %s:%d", pos.Filename, pos.Line)
	g.line("func %s%s(%s) %s {", recv, t.decl.Name, strings.Join(params, ", "), w.returns())
	w.chain(t.hooks, nil)
	g.line("}")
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
			args := make([]string, len(b.optTypeArgs))
			for i, t := range b.optTypeArgs {
				args[i] = w.typeName(t)
			}
			expr += "[" + strings.Join(args, ", ") + "]"
		}
		return expr
	}
	if b.prov.owner != nil && b.prov.owner != w.u.pkg {
		return w.importAs(b.prov.owner.Path()) + "." + b.prov.name
	}
	return b.prov.name
}

// A typed continuation returns the original tuple. Inside Point advice only
// the error flows back through Proceed. Values live in the shared frame.
func (w *wrapper) chain(hooks []hook, frame *resultFrame) {
	for i, h := range hooks {
		if h.fn != nil && h.fn.Pkg() != w.u.pkg {
			name := h.fn.Name()
			if !h.fn.Exported() {
				name = bridgeName(h.fn)
			}
			h.name = w.importAs(h.fn.Pkg().Path()) + "." + name
		}
		switch h.kind {
		case "before":
			w.line("%s(%s)", h.name, w.arguments(h, ""))
		case "guard":
			errName := w.prefix + "err"
			w.line("if %s := %s(%s); %s != nil {", errName, h.name, w.arguments(h, ""), errName)
			if frame != nil {
				w.line("return %s", errName)
			} else {
				w.returnError(errName)
			}
			w.line("}")
		case "point":
			w.point(h, hooks[i+1:], frame)
			return
		case "aspect":
			w.typed(h, hooks[i+1:], frame)
			return
		}
	}
	args := w.args
	if w.sig.Recv() != nil {
		args = append([]string{w.receiver}, args...)
	}
	w.finish(w.bodyName, strings.Join(args, ", "), frame)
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

func (w *wrapper) arguments(h hook, next string) string {
	var values []string
	for _, b := range h.bindings {
		if b.option != "" {
			values = append(values, w.optionExpr(b))
			continue
		}
		if b.next {
			values = append(values, next)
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
	for i, typ := range w.results[:businessResults(w.sig)] {
		name := w.prefix + "out" + fmt.Sprint(i)
		w.line("var %s %s", name, typ)
		vars = append(vars, name)
	}
	w.line("return %s", strings.Join(append(vars, err), ", "))
}

func (w *wrapper) typed(h hook, tail []hook, frame *resultFrame) {
	rt := w.importAs(RuntimePath)
	gate, next := w.prefix+"gate", w.prefix+"next"
	w.line("var %s %s.Gate", gate, rt)
	w.line("defer %s.Close()", gate)
	if h.nextContext {
		w.line("%s := func(%s %s) %s {", next, w.args[0], w.typeName(w.sig.Params().At(0).Type()), w.returns())
	} else {
		w.line("%s := func() %s {", next, w.returns())
	}
	w.line("if !%s.Enter() {", gate)
	if hasError(w.sig) {
		w.returnError(rt + ".ErrNextCalled")
	} else {
		w.line("panic(%s.ErrNextCalled)", rt)
	}
	w.line("}")
	w.chain(tail, nil)
	w.line("}")
	w.finish(h.name, w.arguments(h, next), frame)
}

type resultFrame struct {
	values  []string
	written string
}

func (w *wrapper) newFrame() *resultFrame {
	name := w.prefix + "result"
	frame := &resultFrame{written: name + ".written"}
	w.line("var %s struct {", name)
	w.line("point %s.PointFrame", w.importAs(RuntimePath))
	for i, typ := range w.results[:businessResults(w.sig)] {
		w.line("v%d %s", i, typ)
		frame.values = append(frame.values, fmt.Sprintf("%s.v%d", name, i))
	}
	w.line("written [%d]bool", len(frame.values))
	w.line("}")
	return frame
}

// Only a real Go return supplies every value, even when it includes an error.
// A rejected guard never reaches this assignment.
func (w *wrapper) finish(fn, args string, frame *resultFrame) {
	switch {
	case frame == nil:
		if len(w.results) == 0 {
			w.line("%s(%s)", fn, args)
		} else {
			w.line("return %s(%s)", fn, args)
		}
	case !hasError(w.sig):
		if len(frame.values) == 0 {
			w.line("%s(%s)", fn, args)
		} else {
			w.line("%s = %s(%s)", strings.Join(frame.values, ", "), fn, args)
			for i := range frame.values {
				w.line("%s[%d] = true", frame.written, i)
			}
		}
		w.line("return nil")
	case len(frame.values) == 0:
		w.line("return %s(%s)", fn, args)
	default:
		errName := w.prefix + "err"
		w.line("var %s error", errName)
		w.line("%s = %s(%s)", strings.Join(append(slices.Clone(frame.values), errName), ", "), fn, args)
		for i := range frame.values {
			w.line("%s[%d] = true", frame.written, i)
		}
		w.line("return %s", errName)
	}
}

func (w *wrapper) point(h hook, tail []hook, frame *resultFrame) {
	rt := w.importAs(RuntimePath)
	errName := w.prefix + "err"
	first := frame == nil
	prefix := "return "
	if first {
		frame = w.newFrame()
		prefix = errName + " := "
	}
	meta := w.metaLiteral()
	if first {
		rt = w.prefix + "result.point"
		meta = "&" + meta
	}
	targetCtx := hasContext(w.sig)
	switch {
	case targetCtx && h.pointVoid:
		w.line("%s%s.InvokeContextVoid(%s,", prefix, rt, w.args[0])
	case targetCtx:
		w.line("%s%s.InvokeContext(%s,", prefix, rt, w.args[0])
	case h.pointVoid:
		w.line("%s%s.InvokeVoid(", prefix, rt)
	default:
		w.line("%s%s.Invoke(", prefix, rt)
	}
	w.line("%s,", meta)
	rt = w.importAs(RuntimePath)
	recv := "nil"
	if len(h.receivers) > 0 {
		recv = w.receiver
	}
	w.line("%s,%s[:],", recv, frame.written)
	w.pointAdviceArg(h, targetCtx)
	if targetCtx {
		w.line("func(%s %s) error {", w.args[0], w.typeName(w.sig.Params().At(0).Type()))
	} else {
		w.line("func() error {")
	}
	w.chain(tail, frame)
	w.line("},")
	for _, typ := range h.reads {
		for _, a := range w.annotations {
			if types.Identical(typ, a.typ) {
				w.line("%s.Ann(%s),", rt, w.annotationExpr(a, false))
			}
		}
	}
	for _, slot := range h.slots {
		if slot.name != "" {
			w.line("%s.Input(%q,&%s),", rt, slot.name, w.args[slot.index])
		} else {
			w.line("%s.Output(%d,&%s),", rt, slot.index, frame.values[slot.index])
		}
	}
	w.line(")")
	if !first {
		return
	}
	if hasError(w.sig) {
		w.line("return %s", strings.Join(append(slices.Clone(frame.values), errName), ", "))
		return
	}
	w.line("if %s != nil {", errName)
	w.line("panic(%s)", errName)
	w.line("}")
	if len(frame.values) > 0 {
		w.line("return %s", strings.Join(frame.values, ", "))
	}
}

func (w *wrapper) pointAdviceArg(h hook, targetCtx bool) {
	if len(h.bindings) == 0 && (!targetCtx || h.pointHasCtx) {
		w.line("%s,", h.name)
		return
	}
	rt := w.importAs(RuntimePath)
	p := w.prefix + "point"
	ret := " error"
	callPrefix := "return "
	if h.pointVoid {
		ret = ""
		callPrefix = ""
	}
	var callArgs []string
	if targetCtx {
		ctxName := "_"
		if h.pointHasCtx {
			ctxName = w.prefix + "ctx"
			callArgs = append(callArgs, ctxName)
		}
		w.line("func(%s %s, %s %s.Point)%s {", ctxName, w.typeName(w.sig.Params().At(0).Type()), p, rt, ret)
	} else {
		w.line("func(%s %s.Point)%s {", p, rt, ret)
	}
	callArgs = append(callArgs, p)
	if opts := w.arguments(h, ""); opts != "" {
		callArgs = append(callArgs, opts)
	}
	w.line("%s%s(%s)", callPrefix, h.name, strings.Join(callArgs, ", "))
	w.line("},")
}
