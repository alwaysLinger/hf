package aopcompiler

import (
	"go/ast"
	"go/types"
)

// An old bundled or pinned runtime still exports no-op binding markers.
// Resolve their actual Go symbols before parsing any current declarations:
// Match and Require exist in both APIs, and Annotate may initialize a named var.
func (u *unit) checkLegacyBindings(file *ast.File) error {
	for _, spec := range file.Imports {
		imp := u.info.PkgNameOf(spec)
		if imp == nil {
			continue
		}
		pkg := imp.Imported()
		if pkg.Path() != RuntimePath || pkg.Scope().Lookup("Weave") != nil {
			continue
		}
		for n := range ast.Preorder(file) {
			id, ok := n.(*ast.Ident)
			if !ok {
				continue
			}
			fn, ok := u.info.Uses[id].(*types.Func)
			if !ok || fn.Pkg() != pkg {
				continue
			}
			switch fn.Name() {
			case "Bind", "BindWithContext", "Before", "Around", "Annotate", "Tag", "Match", "Require":
				return u.errorf(id.Pos(), "legacy aop.%s requires the matching older CLI. To use this CLI, upgrade the HF runtime and migrate to aop.Weave or aop.OnAnnotation", id.Name)
			}
		}
	}
	return nil
}
