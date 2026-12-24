package weaving

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"slices"
	"strconv"
	"strings"
)

// A rule belongs to the advice method's receiver. Only explicitly opted-in
// wrappers on that exact type are considered, never legacy declarations.
type methodRule struct {
	method   *ast.FuncDecl
	priority int64
	patterns []string
}

func parseRule(fn *ast.FuncDecl, fields []string) (methodRule, error) {
	if len(fields) < 2 {
		return methodRule{}, fmt.Errorf("expected %s rule priority MethodPattern [...]", marker)
	}
	priority, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return methodRule{}, fmt.Errorf("invalid rule priority %q", fields[0])
	}
	for _, p := range fields[1:] {
		if !token.IsIdentifier(strings.ReplaceAll(p, "*", "x")) {
			return methodRule{}, fmt.Errorf("invalid method pattern %q", p)
		}
	}
	return methodRule{fn, priority, fields[1:]}, nil
}

func (rule methodRule) matches(name string) bool {
	for _, pattern := range rule.patterns {
		// Like aspect.BindRules, only identifiers and '*' wildcards are legal.
		if matched, _ := path.Match(pattern, name); matched {
			return true
		}
	}
	return false
}

func receiver(info *types.Info, method *ast.FuncDecl) types.Type {
	if fn, ok := info.Defs[method.Name].(*types.Func); ok && fn.Signature().Recv() != nil {
		return fn.Signature().Recv().Type()
	}
	return nil
}

// Resolve before rendering so a typo cannot silently emit an unprotected
// method. The generated file contains typed method values, not runtime globs.
func (u *unit) resolveRules(info *types.Info) ([]target, error) {
	out := slices.Clone(u.targets)
	used := make([]bool, len(u.rules))
	for i := range out {
		t := &out[i]
		if !t.rules {
			continue
		}
		recv := receiver(info, t.method)
		for j, rule := range u.rules {
			candidate := receiver(info, rule.method)
			if recv == nil || candidate == nil || !types.Identical(recv, candidate) || !rule.matches(t.public) {
				continue
			}
			used[j] = true
			t.chain = append(t.chain, advice{"self." + rule.method.Name.Name, rule.priority})
		}
		if len(t.chain) == 0 {
			return nil, fmt.Errorf("%s: no matching receiver rule for %s", u.fset.Position(t.method.Name.Pos()), t.public)
		}
		sortChain(t.chain)
	}
	for j, rule := range u.rules {
		if !used[j] {
			return nil, fmt.Errorf("%s: unused receiver rule %s", u.fset.Position(rule.method.Name.Pos()), rule.method.Name.Name)
		}
	}
	return out, nil
}
