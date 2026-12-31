package aopcompiler

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path"
	"strings"
)

type selection struct {
	target   *target
	patterns []string
	excluded []string
}

// Match each name component separately: a star must never cross the dot
// between a receiver and a method, or match methods in a function-only rule.
func (u *unit) match(call *ast.CallExpr, declarations []*target) ([]selection, error) {
	if len(call.Args) == 0 || call.Ellipsis.IsValid() {
		return nil, u.errorf(call.Pos(), "Match needs at least one pattern, supplied directly")
	}
	hits := make(map[*target][]string)
	for _, arg := range call.Args {
		value := u.info.Types[arg].Value
		if value == nil {
			return nil, u.errorf(arg.Pos(), "Match needs a constant string pattern")
		}
		raw := constant.StringVal(value)
		recv, method, qualified := strings.Cut(raw, ".")
		if !validPattern(recv) || qualified && !validPattern(method) {
			return nil, u.errorf(arg.Pos(), "invalid pattern %q: expected function or Type.method with optional *", raw)
		}
		count := 0
		for _, t := range declarations {
			if qualified != (t.sig.Recv() != nil) {
				continue
			}
			name := t.decl.Name.Name
			if name == "_" || !qualified && name == "init" {
				continue
			}
			if qualified {
				if !matchesName(recv, receiverName(t.sig.Recv())) || !matchesName(method, name) {
					continue
				}
			} else if !matchesName(recv, name) {
				continue
			}
			hits[t] = append(hits[t], raw)
			count++
		}
		if count == 0 {
			return nil, u.errorf(arg.Pos(), "no targets for pattern %q in %s", raw, u.pkg.Path())
		}
	}
	var result []selection
	for _, t := range declarations {
		if patterns := hits[t]; len(patterns) > 0 {
			result = append(result, selection{target: t, patterns: patterns})
		}
	}
	return result, nil
}

func validPattern(part string) bool {
	return part != "_" && token.IsIdentifier(strings.ReplaceAll(part, "*", "_"))
}

func matchesName(pattern, name string) bool {
	ok, _ := path.Match(pattern, name) // validPattern excludes all other glob syntax.
	return ok
}

func receiverName(recv *types.Var) string {
	t := types.Unalias(recv.Type())
	if ptr, ok := t.(*types.Pointer); ok {
		t = types.Unalias(ptr.Elem())
	}
	if recv, ok := t.(*types.Named); ok {
		return recv.Obj().Name()
	}
	return fmt.Sprint(t)
}
