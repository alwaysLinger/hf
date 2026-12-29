package main

import (
	"fmt"
	"go/ast"
	"slices"
	"sort"
	"strings"
)

type operation struct {
	name            string
	inputs, outputs []string
	hooks           []hook
}

func (s *source) operations() ([]operation, error) {
	var ops []operation
	for _, field := range s.service.Methods.List {
		f, ok := field.Type.(*ast.FuncType)
		if !ok || len(field.Names) != 1 {
			return nil, s.at(field, "embedded interfaces are unsupported")
		}
		args, out := fields(f.Params), fields(f.Results)
		if slices.Contains(args, "") || slices.Contains(out, "") {
			return nil, s.at(field, "expected named, pointer or context.Context types")
		}
		ops = append(ops, operation{field.Names[0].Name, args, out, nil})
	}
	return ops, nil
}

func (s *source) implements(result string, ops []operation) bool {
	for _, m := range ops {
		f := s.methods[base(result)][m.name]
		if f == nil || (!strings.HasPrefix(result, "*") && strings.HasPrefix(typeName(f.Recv.List[0].Type), "*")) ||
			!slices.Equal(fields(f.Type.Params), m.inputs) || !slices.Equal(fields(f.Type.Results), m.outputs) {
			return false
		}
	}
	return true
}

type step struct {
	key          string
	p            *provider
	alternatives []*provider
}

// plan walks only dependencies reachable from target. A scoped singleton is
// materialized once per key per factory invocation, not once per process.
func (s *source) plan(opt options, ops []operation) ([]step, error) {
	chosen := map[string]bool{opt.input: true}
	var steps []step
	var visit func(string, []string) error
	visit = func(key string, path []string) error {
		if chosen[key] {
			return nil
		}
		cycle := slices.Contains(path, key)
		path = append(path, key)
		via := strings.Join(path, " -> ")
		if cycle {
			return fmt.Errorf("dependency cycle: %s", via)
		}
		var choices []*provider
		for _, p := range s.providers {
			if p.as == key || (p.as == "" && (p.result == key || (key == opt.target && s.implements(p.result, ops)))) {
				choices = append(choices, p)
			}
		}
		if len(choices) == 0 {
			return fmt.Errorf("missing provider: %s", via)
		}
		sort.SliceStable(choices, func(i, j int) bool { return choices[i].priority > choices[j].priority })
		winner := choices[0]
		if len(choices) > 1 && choices[1].priority == winner.priority {
			var all []string
			for _, p := range choices {
				if p.priority == winner.priority {
					all = append(all, fmt.Sprintf("%s at %s", p.fn.Name, s.fset.Position(p.fn.Pos())))
				}
			}
			return fmt.Errorf("ambiguous provider: %s, priority %d: %s", via, winner.priority, strings.Join(all, ", "))
		}
		for _, need := range winner.needs {
			if err := visit(need, path); err != nil {
				return s.at(winner.fn, "%s: %v", winner.fn.Name, err)
			}
		}
		chosen[key] = true
		steps = append(steps, step{key, winner, choices[1:]})
		return nil
	}
	if opt.input == opt.target {
		return nil, fmt.Errorf("external input and service must differ")
	}
	err := visit(opt.target, nil)
	return steps, err
}

func (s *source) bindHooks(root *provider, ops []operation) error {
	if !s.implements(root.result, ops) {
		return s.at(root.fn, "root must return a concrete local implementation")
	}
	found := 0
	for i := range ops {
		op := &ops[i]
		method := s.methods[base(root.result)][op.name]
		op.hooks = s.hooks[method]
		sort.SliceStable(op.hooks, func(i, j int) bool { return op.hooks[i].priority > op.hooks[j].priority })
		for _, h := range op.hooks {
			f := s.functions[h.name]
			if f == nil {
				return s.at(method, "missing hook %s for %s", h.name, op.name)
			}
			if !hookMatches(f.Type, *op) {
				return s.at(f, "hook %s signature does not match %s", h.name, op.name)
			}
			found++
		}
	}
	// Never drop a marker silently if an annotated method ceases to be
	// exposed by the service or the selected implementation changes.
	for _, file := range s.files {
		for _, decl := range file.Decls {
			f, ok := decl.(*ast.FuncDecl)
			if ok && len(s.hooks[f]) != 0 && !slices.ContainsFunc(ops, func(op operation) bool {
				return s.methods[base(root.result)][op.name] == f
			}) {
				return s.at(f, "unreachable around directive on %s", f.Name)
			}
		}
	}
	if found == 0 {
		return s.at(root.fn, "no protected method: expected //hf:around on service implementation")
	}
	return nil
}

func hookMatches(f *ast.FuncType, m operation) bool {
	if f.TypeParams != nil || len(f.Params.List) == 0 {
		return false
	}
	n := len(f.Params.List) - 1
	next, ok := f.Params.List[n].Type.(*ast.FuncType)
	if !ok || len(f.Params.List[n].Names) > 1 {
		return false
	}
	prefix := fields(&ast.FieldList{List: f.Params.List[:n]})
	return slices.Equal(prefix, m.inputs) && slices.Equal(fields(f.Results), m.outputs) &&
		slices.Equal(fields(next.Params), m.inputs) && slices.Equal(fields(next.Results), m.outputs)
}
