package aopcompiler

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"
)

// Alias and named types follow Go's own type identity. Dispatch on all type
// arguments, even if a parameter does not occur in the signature. The zero
// length array carries type information without boxing any application data.
func (w *wrapper) dispatch() {
	var names []string
	for _, p := range bodyParams(w.sig) {
		names = append(names, w.localType(p))
	}
	if len(names) > 0 {
		w.bodyName += "[" + strings.Join(names, ", ") + "]"
	}
	if len(w.instances) == 0 {
		w.chain()
		return
	}
	w.line("switch any([0]func(%s){}).(type) {", strings.Join(names, ", "))
	for i, t := range w.instances {
		w.line("case [0]func(%s):", w.types(t.typeArgs))
		exact := *w
		exact.target = *t
		exact.metaName = fmt.Sprintf("%sCase%dMeta", strings.TrimSuffix(w.metaName, "Meta"), i)
		exact.chain()
	}
	w.line("default:")
	w.chain()
	w.line("}")
}

func (g *generator) types(args []types.Type) string {
	var names []string
	for _, t := range args {
		names = append(names, g.typeName(t))
	}
	return strings.Join(names, ", ")
}

// The extracted function and the dispatch key both use receiver arguments
// first, then the method's own arguments. Each list has its own index zero.
func bodyParams(sig *types.Signature) []*types.TypeParam {
	recv := slices.Collect(sig.RecvTypeParams().TypeParams())
	return slices.AppendSeq(recv, sig.TypeParams().TypeParams())
}

// Rename blank parameters and names that would hide types or imports.
func (g *generator) typeNames(sig *types.Signature) substitution {
	var names substitution
	for i, p := range bodyParams(sig) {
		name := p.Obj().Name()
		if name != "_" && !g.u.shadowed(name) {
			continue
		}
		if names == nil {
			names = make(substitution)
		}
		id := types.NewTypeName(token.NoPos, nil, fmt.Sprintf("%sT%d", g.prefix, i), nil)
		names[p] = types.NewTypeParam(id, p.Constraint())
	}
	return names
}

// Receiver type parameters may also hide imports needed by constraints.
func (u *unit) shadowed(name string) bool {
	if u.pkg.Scope().Lookup(name) != nil || types.Universe.Lookup(name) != nil {
		return true
	}
	for file := range u.pkg.Scope().Children() {
		if file.Lookup(name) != nil {
			return true
		}
	}
	return false
}

func (w *wrapper) localType(t types.Type) string {
	return w.typeName(w.names.apply(t))
}

func (w *wrapper) typeParams() string {
	var params []string
	for p := range w.sig.TypeParams().TypeParams() {
		params = append(params, w.localType(p)+" "+w.localType(p.Constraint()))
	}
	if len(params) == 0 {
		return ""
	}
	return "[" + strings.Join(params, ", ") + "]"
}

// Moving a method body to a package function leaves the receiver's type
// parameters without a declaration. Their constraints may come from a
// different file with an entirely different set of imports.
func (g *generator) extract(t target, name string, names substitution) error {
	fn := t.decl
	fn.Name.Name = name
	if fn.Recv == nil {
		return nil
	}
	// In func (S) M[S any](), the two occurrences of S refer to
	// different objects. Moving the receiver after [S any] hides its type.
	if len(names) > 0 {
		for node := range ast.Preorder(fn) {
			id, ok := node.(*ast.Ident)
			if !ok {
				continue
			}
			if obj, ok := g.u.info.ObjectOf(id).(*types.TypeName); ok {
				param, _ := obj.Type().(*types.TypeParam)
				if replacement := names[param]; replacement != nil {
					id.Name = replacement.String()
				}
			}
		}
	}
	if params := t.sig.RecvTypeParams(); params.Len() != 0 {
		g.unshadowConstraintTypes(t.file.syntax)
		var fields []*ast.Field
		qualify := func(pkg *types.Package) string { return g.constraintImport(t.file.syntax, pkg) }
		for p := range params.TypeParams() {
			constraint, err := parser.ParseExpr(types.TypeString(names.apply(p.Constraint()), qualify))
			if err != nil {
				return err
			}
			id := ast.NewIdent(types.TypeString(names.apply(p), nil))
			fields = append(fields, &ast.Field{Names: []*ast.Ident{id}, Type: constraint})
		}
		if method := fn.Type.TypeParams; method != nil {
			fields = append(fields, method.List...)
		}
		fn.Type.TypeParams = &ast.FieldList{List: fields}
	}
	// Go forbids mixing named and anonymous parameters.
	fn.Type.Params.List = append(fn.Recv.List, fn.Type.Params.List...)
	for _, field := range fn.Type.Params.List {
		if len(field.Names) == 0 {
			field.Names = []*ast.Ident{ast.NewIdent("_")}
		}
	}
	fn.Recv = nil
	return nil
}

// A receiver constraint can introduce a predeclared type such as any or
// int into a file that uses that name for an import. Rename by object
// identity so local variables with the same spelling remain untouched.
func (g *generator) unshadowConstraintTypes(file *ast.File) {
	for _, imp := range file.Imports {
		pkg := g.u.info.PkgNameOf(imp)
		if pkg == nil {
			continue
		}
		if _, ok := types.Universe.Lookup(pkg.Name()).(*types.TypeName); !ok {
			continue
		}
		imp.Name = ast.NewIdent(g.prefix + "import_" + pkg.Name())
		for id, obj := range g.u.info.Uses {
			if obj == pkg {
				id.Name = imp.Name.Name
			}
		}
	}
}

func (g *generator) constraintImport(file *ast.File, pkg *types.Package) string {
	if pkg == g.u.pkg {
		return ""
	}
	alias := func(i int) string { return fmt.Sprintf("%sconstraint%d", g.prefix, i) }
	for i, imp := range file.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		if path != pkg.Path() {
			continue
		}
		if imp.Name == nil {
			return pkg.Name()
		}
		switch imp.Name.Name {
		case ".":
			return ""
		case "_":
			imp.Name.Name = alias(i)
		}
		return imp.Name.Name
	}
	spec := &ast.ImportSpec{Name: ast.NewIdent(alias(len(file.Imports))), Path: &ast.BasicLit{Kind: token.STRING, Value: strconv.Quote(pkg.Path())}}
	file.Imports = append(file.Imports, spec)
	file.Decls = slices.Insert(file.Decls, 0, ast.Decl(&ast.GenDecl{Tok: token.IMPORT, Specs: []ast.Spec{spec}}))
	return spec.Name.Name
}
