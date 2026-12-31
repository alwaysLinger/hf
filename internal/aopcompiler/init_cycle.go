package aopcompiler

import (
	"go/ast"
	"go/token"
	"go/types"
)

// Only the new wrapper references can close a cycle in a package that
// already passed go/types. All providers in a marker initialize together.
func (u *unit) checkInitializers(targets []target) error {
	if len(targets) == 0 {
		return nil
	}
	edges := make(map[types.Object][]ast.Node)
	for _, init := range u.info.InitOrder {
		for _, v := range init.Lhs {
			if v.Name() != "_" {
				edges[v] = []ast.Node{init.Rhs}
			}
		}
	}
	groups := make(map[*ast.ValueSpec][]ast.Node)
	for _, p := range u.providers {
		groups[p.spec] = append(groups[p.spec], p.expr)
	}
	// The generated initializer preserves the marker's package dependencies.
	for spec := range groups {
		for _, v := range u.initializerVars(spec) {
			groups[spec] = append(groups[spec], edges[v]...)
		}
	}
	for _, t := range targets {
		fn := u.info.Defs[t.decl.Name]
		for _, v := range t.variants() {
			for _, h := range v.hooks {
				edges[fn] = append(edges[fn], u.hookDependencies(v, h, groups)...)
			}
		}
	}

	refs := make(map[ast.Node][]types.Object)
	for _, t := range targets {
		fn := u.info.Defs[t.decl.Name]
		if pos := u.initCycle(fn, edges, refs); pos.IsValid() {
			return u.errorf(pos, "initialization cycle through woven %s at %s; remove the package-level reference to this target", t.name(), u.at(t.decl.Pos()))
		}
	}
	return nil
}

func (u *unit) hookDependencies(t *target, h hook, groups map[*ast.ValueSpec][]ast.Node) []ast.Node {
	var deps []ast.Node
	if impl := u.advice[h.fn.Origin()]; impl != nil {
		deps = append(deps, impl.decl)
	}
	if h.value != nil {
		deps = append(deps, groups[h.value.spec]...)
	}
	for _, a := range t.boundAnnotations(h) {
		if a.value != nil {
			deps = append(deps, groups[a.value.spec]...)
		} else if a.factory != nil {
			if impl := u.advice[u.info.Uses[a.factory]]; impl != nil && impl.decl.Body != nil {
				deps = append(deps, impl.decl)
			}
		}
	}
	return deps
}

// Recursive calls are legal. A cycle must pass through at least one
// package initializer (an expression) rather than just function bodies.
func (u *unit) initCycle(fn types.Object, edges map[types.Object][]ast.Node, refs map[ast.Node][]types.Object) token.Pos {
	type step struct {
		node       ast.Node
		throughVar bool
	}
	seen := make(map[step]bool)
	var visit func(types.Object, token.Pos) token.Pos
	visit = func(obj types.Object, init token.Pos) token.Pos {
		if obj == fn && init.IsValid() {
			return init
		}
		for _, node := range edges[obj] {
			pos := init
			if _, variable := node.(ast.Expr); variable && !pos.IsValid() {
				pos = node.Pos()
			}
			key := step{node, pos.IsValid()}
			if seen[key] {
				continue
			}
			seen[key] = true
			if _, ok := refs[node]; !ok {
				refs[node] = u.initializerRefs(node)
			}
			for _, ref := range refs[node] {
				if cycle := visit(ref, pos); cycle.IsValid() {
					return cycle
				}
			}
		}
		return token.NoPos
	}
	return visit(fn, token.NoPos)
}
