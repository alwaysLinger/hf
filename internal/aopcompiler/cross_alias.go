package aopcompiler

import (
	"go/token"
	"go/types"
	"slices"
)

// When removing aliases, preserve the name as well as the type of an
// embedded field. struct{User} and struct{Item} are distinct even when
// type User = Item. Adding a public User to the target changes its API.
func (d crossDecl) movedAlias(b *crossBundle, pos token.Pos, alias *types.Alias, embedded bool) (types.Type, error) {
	var err error
	preserve := func(name string, src, dst types.Type) types.Type {
		if err != nil {
			return dst
		}
		if t := d.embeddedType(b.targetPkg, name, src, dst); t != nil {
			err = d.checkMovedType(b, pos, t)
			return t
		}
		err = d.errorf(pos, "cannot preserve embedded field %s in %s: no equivalent type with this name", name, b.targetPkg)
		return dst
	}
	mapper := movedUnaliaser
	mapper.embedded = func(f *types.Var, dst types.Type) types.Type {
		return preserve(f.Name(), f.Type(), dst)
	}
	moved := mapper.apply(alias)
	if embedded {
		moved = preserve(alias.Obj().Name(), alias, moved)
	}
	return moved, err
}

func (d crossDecl) embeddedType(target, name string, src, dst types.Type) types.Type {
	elem := dst
	ptr, pointer := dst.(*types.Pointer)
	if pointer {
		elem = ptr.Elem()
	}
	if t, ok := elem.(*types.Named); ok && t.Obj().Name() == name {
		return dst
	}
	// An existing alias in the target can express the exact field.
	for _, pkg := range d.pkg.Imports() {
		if pkg.Path() != target {
			continue
		}
		obj, ok := pkg.Scope().Lookup(name).(*types.TypeName)
		if !ok {
			continue
		}
		t := obj.Type()
		if a, ok := t.(*types.Alias); ok && a.TypeParams().Len() != 0 {
			base, ok := elem.(*types.Named)
			if !ok || base.TypeArgs().Len() != a.TypeParams().Len() {
				continue
			}
			var err error
			t, err = types.Instantiate(nil, a, slices.Collect(base.TypeArgs().Types()), true)
			if err != nil {
				continue
			}
		}
		if types.Identical(t, dst) {
			return t
		}
		if pointer && types.Identical(t, elem) {
			return types.NewPointer(t)
		}
	}
	// Retain an imported alias when it already spells the field name.
	var star bool
	if p, ok := src.(*types.Pointer); ok {
		src, star = p.Elem(), true
	}
	for a, ok := src.(*types.Alias); ok; a, ok = a.Rhs().(*types.Alias) {
		if obj := a.Obj(); obj.Name() == name && obj.Pkg() != d.pkg && a.TypeArgs().Len() == 0 {
			if star {
				return types.NewPointer(a)
			}
			return a
		}
	}
	return nil
}
