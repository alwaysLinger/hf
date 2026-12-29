package aop

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ast/astutil"
)

// Named types and aliases can both carry type arguments.
type declaredType interface {
	Obj() *types.TypeName
	TypeArgs() *types.TypeList
}

func receiverArgs(recv *types.Var) *types.TypeList {
	t := types.Unalias(recv.Type())
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	return t.(*types.Named).TypeArgs()
}

// Go declares type parameters on either a function or its receiver.
func typeParams(sig *types.Signature) *types.TypeParamList {
	if sig.Recv() != nil {
		return sig.RecvTypeParams()
	}
	return sig.TypeParams()
}

func (u *unit) checkTypeParams(t *target) error {
	params := typeParams(t.sig)
	for p := range params.TypeParams() {
		if p.Obj().Name() == "_" {
			return u.errorf(p.Obj().Pos(), "name the blank type parameter before weaving")
		}
	}
	// Constraints from a receiver's type declaration will be printed in
	// the method file. A parameter there must not hide a constraint name.
	for p := range t.sig.RecvTypeParams().TypeParams() {
		if err := u.checkShadow(params, p.Constraint()); err != nil {
			return err
		}
	}
	// A shadowed case type could turn an exact binding into a match for all T.
	for _, v := range t.instances {
		for _, arg := range v.concrete {
			if err := u.checkEmittedType(arg); err != nil {
				return err
			}
			if err := u.checkShadow(params, arg); err != nil {
				return err
			}
		}
	}
	return nil
}

// Types emitted inside a generic wrapper must retain their package meaning.
func (u *unit) checkShadow(params *types.TypeParamList, typ types.Type) error {
	return walkType(typ, func(node types.Type) error {
		var name string
		switch x := node.(type) {
		case *types.Basic:
			name = x.Name()
		case declaredType:
			if obj := x.Obj(); obj.Pkg() == nil || obj.Pkg() == u.pkg {
				name = obj.Name()
			}
		}
		for p := range params.TypeParams() {
			if p.Obj().Name() == name {
				return u.errorf(p.Obj().Pos(), "type parameter %s shadows its constraint or a bound type", name)
			}
		}
		return nil
	})
}

func (g *generator) typeParameters(sig *types.Signature) string {
	if sig.TypeParams().Len() == 0 {
		return ""
	}
	var fields []string
	for p := range sig.TypeParams().TypeParams() {
		fields = append(fields, p.Obj().Name()+" "+g.typeName(p.Constraint()))
	}
	return "[" + strings.Join(fields, ", ") + "]"
}

// A method borrows constraints from its receiver type. Its extracted body
// is a free function in the original file, which may import different packages.
func (g *generator) receiverParams(t target) error {
	params := t.sig.RecvTypeParams()
	if params.Len() == 0 {
		return nil
	}
	qualify := func(pkg *types.Package) string {
		if pkg == g.u.pkg {
			return ""
		}
		// An existing import may be blank, dotted or shadowed by the
		// receiver. Share one private alias per package across methods.
		name := g.constraints[pkg]
		if name == "" {
			name = g.prefix + "constraint" + strconv.Itoa(len(g.constraints))
			g.constraints[pkg] = name
		}
		astutil.AddNamedImport(g.u.fset, t.file.syntax, name, pkg.Path())
		return name
	}
	fields := &ast.FieldList{}
	for param := range params.TypeParams() {
		constraint, err := parser.ParseExprFrom(g.u.fset, t.file.path, types.TypeString(param.Constraint(), qualify), parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("constraint on %s: %w", t.name(), err)
		}
		fields.List = append(fields.List, &ast.Field{Names: []*ast.Ident{ast.NewIdent(param.Obj().Name())}, Type: constraint})
	}
	t.decl.Type.TypeParams = fields
	return nil
}

// Generic advice follows declaration order. Asking go/types to validate the
// instantiation also checks constraints that refer to other type parameters.
func adviceSignature(t target, advice *types.Signature) (*types.Signature, error) {
	n := advice.TypeParams().Len()
	if n == 0 {
		return advice, nil
	}
	args := t.typeArgs()
	if n != len(args) {
		return nil, fmt.Errorf("advice has %d type parameters, target has %d", n, len(args))
	}
	typ, err := types.Instantiate(nil, advice, args, true)
	if err != nil {
		return nil, err
	}
	return typ.(*types.Signature), nil
}

// A generic function's instantiated signature does not include types in
// its body. Ask go/types to resolve accessor types in a temporary scope
// where each advice parameter names the corresponding target parameter.
func accessType(t types.Type, advice *types.Func, target target) (types.Type, error) {
	params := typeParams(advice.Origin().Signature())
	if params.Len() == 0 || !dependsOnParams(t) {
		return t, nil
	}
	args := target.typeArgs()
	if recv := advice.Signature().Recv(); recv != nil {
		args = slices.Collect(receiverArgs(recv).Types())
	}
	pkg, err := accessScope(t, advice.Origin(), args)
	if err != nil {
		return nil, err
	}
	expr := types.TypeString(t, func(imported *types.Package) string {
		if imported == advice.Pkg() {
			return ""
		}
		scope := pkg.Scope()
		name := "pkg" + strconv.Itoa(scope.Len())
		for scope.Lookup(name) != nil {
			name += "_"
		}
		scope.Insert(types.NewPkgName(token.NoPos, pkg, name, imported))
		return name
	})
	tv, err := types.Eval(token.NewFileSet(), pkg, token.NoPos, expr)
	return tv.Type, err
}

// Preserve local type identity even when the package has a homonym.
func accessScope(t types.Type, advice *types.Func, args []types.Type) (*types.Package, error) {
	owner := advice.Pkg()
	pkg := types.NewPackage(owner.Path(), owner.Name())
	scope := pkg.Scope()
	for p := range typeParams(advice.Signature()).TypeParams() {
		scope.Insert(types.NewTypeName(token.NoPos, pkg, p.Obj().Name(), args[p.Index()]))
	}
	err := walkType(t, func(node types.Type) error {
		n, ok := node.(declaredType)
		if !ok || n.Obj().Pkg() != owner {
			return nil
		}
		if prev := scope.Insert(n.Obj()); prev != nil && prev != n.Obj() {
			return fmt.Errorf("ambiguous type name %s in Point accessor", n.Obj().Name())
		}
		return nil
	})
	return pkg, err
}

func dependsOnParams(t types.Type) bool {
	found := false
	walkType(t, func(t types.Type) error {
		if _, ok := t.(*types.TypeParam); ok {
			found = true
		}
		return nil
	})
	return found
}
