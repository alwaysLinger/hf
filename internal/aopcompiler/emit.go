package aopcompiler

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/printer"
	"go/types"
	"go/version"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Only compiler inputs are rewritten. The extracted bodies stay in their
// original files so their imports, line numbers and local names still apply.
func (u *unit) emit(dir string, args *[]string, targets []target) error {
	data, _, err := u.entries(targets)
	if err != nil {
		return err
	}
	for _, src := range u.files {
		changed := slices.ContainsFunc(targets, func(t target) bool { return t.file == src })
		// Match by declaration identity. Rewriting a trailing typed Require
		// adds a positionless literal and can change the file's End().
		for spec, outer := range bindingCalls(src.syntax) {
			if inners, ok := u.required[spec]; ok {
				// Keep the original qualifier and any declared type expression live.
				typ := spec.Type
				spec.Type = nil
				n := 1 + len(inners)
				if typ != nil {
					n++
				}
				spec.Names = make([]*ast.Ident, n)
				spec.Values = make([]ast.Expr, n)
				spec.Names[0], spec.Values[0] = ast.NewIdent("_"), outer.Fun
				for i, inner := range inners {
					spec.Names[i+1], spec.Values[i+1] = ast.NewIdent("_"), inner
				}
				if typ != nil {
					spec.Names[n-1] = ast.NewIdent("_")
					spec.Values[n-1] = &ast.FuncLit{
						Type: &ast.FuncType{Params: &ast.FieldList{List: []*ast.Field{{Type: typ}}}},
						Body: &ast.BlockStmt{},
					}
				}
				changed = true
			}
		}
		if !u.hoist(src, &data) && !changed {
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

// Preview and the real build use the same generated names and imports.
func (u *unit) entries(targets []target) ([]byte, []*provider, error) {
	g := newGenerator(u)
	for i, p := range u.providers {
		p.name = fmt.Sprintf("%sfn%d", g.prefix, i)
	}
	for i, t := range targets {
		name := fmt.Sprintf("%sbody%d", g.prefix, i)
		if err := g.wrapper(t, name); err != nil {
			return nil, nil, err
		}
	}
	// A private listener and its provider stay in the registering package.
	// Forward directly, without a registry or an interface dispatch.
	for _, l := range u.listeners {
		for _, h := range l.hooks {
			aop := g.importAs(RuntimePath)
			g.line("func %s(%sctx %s.%s, %sp %s.Point) error {return %s(%sctx, %sp)}",
				h.bridge, g.prefix, aop, bridgeContext, g.prefix, aop, g.aspect(h), g.prefix, g.prefix)
		}
	}
	if g.needLazy {
		g.line("func %slazy[R interface{}](f func() R) func() R { return f }", g.prefix)
	}
	if g.needLazyMeta {
		rt := g.importAs(RuntimePath + "/runtime")
		g.line("func %slazyMeta[R interface{}](f func(%s.Meta) R, m %s.Meta) func() R { return func() R { return f(m) } }", g.prefix, rt, rt)
	}
	var file bytes.Buffer
	// A go1.27-tagged file can declare a generic method in a go 1.26
	// module. Its wrapper needs the same language feature.
	if slices.ContainsFunc(targets, func(t target) bool { return genericMethod(t.sig) }) {
		file.WriteString("//go:build go1.27\n\n")
	} else if u.lang != "" && version.Compare(u.lang, "go1.26") < 0 {
		// Generated wrappers use generics even for pre-module dependencies.
		file.WriteString("//go:build go1.26\n\n")
	}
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
	return data, u.providers, nil
}

type dependency struct{ path, alias string }
type generator struct {
	u            *unit
	prefix       string
	imports      []dependency
	meta         bytes.Buffer
	body         bytes.Buffer
	static       map[*annotation]string
	needLazy     bool
	needLazyMeta bool
}

func newGenerator(u *unit) *generator {
	// Include type parameters and imports in addition to package symbols.
	prefix := "hf_"
	for _, file := range u.files {
		for n := range ast.Preorder(file.syntax) {
			if id, ok := n.(*ast.Ident); ok {
				for strings.HasPrefix(id.Name, prefix) {
					prefix += "_"
				}
			}
		}
	}
	return &generator{u: u, prefix: prefix, static: make(map[*annotation]string)}
}

func (g *generator) importAs(path string) string {
	for _, imp := range g.imports {
		if imp.path == path {
			return imp.alias
		}
	}
	alias := fmt.Sprintf("%spkg%d", g.prefix, len(g.imports))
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
	args, results     []string
	receiver          string
	bodyName          string
	rt, ctx, metaName string
	names             substitution
}

func (g *generator) wrapper(t target, name string) error {
	w := wrapper{generator: g, target: t, bodyName: name, metaName: name + "Meta", names: g.typeNames(t.sig)}
	var recv string
	if r := t.sig.Recv(); r != nil {
		w.receiver = g.prefix + "recv"
		recv = fmt.Sprintf("(%s %s) ", w.receiver, w.localType(r.Type()))
	}
	var params []string
	for i := range t.sig.Params().Len() {
		arg := fmt.Sprintf("%sarg%d", g.prefix, i)
		typ := t.sig.Params().At(i).Type()
		if t.sig.Variadic() && i == t.sig.Params().Len()-1 {
			params = append(params, arg+" ..."+w.localType(typ.(*types.Slice).Elem()))
		} else {
			params = append(params, arg+" "+w.localType(typ))
		}
		w.args = append(w.args, arg)
	}
	for v := range t.sig.Results().Variables() {
		w.results = append(w.results, w.localType(v.Type()))
	}
	var ret string
	if len(w.results) > 0 {
		ret = "(" + strings.Join(w.results, ", ") + ")"
	}
	pos := g.u.fset.Position(t.decl.Name.Pos())
	g.line("//line %s:%d", pos.Filename, pos.Line)
	g.line("func %s%s%s(%s) %s {", recv, t.decl.Name, w.typeParams(), strings.Join(params, ", "), ret)
	w.dispatch()
	g.line("}")
	return g.extract(t, name, w.names)
}
