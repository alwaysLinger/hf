package aspect

import (
	"cmp"
	"context"
	"fmt"
	"go/token"
	"path"
	"slices"
	"strings"
)

// Rule selects one advice for a group of method names on a single receiver.
// Each pattern is a Go identifier with optional '*' wildcards (zero or more
// characters). Matching is case sensitive and covers the entire name.
type Rule[In, Out any] struct {
	Methods  []string
	Priority int
	Advice   Around[In, Out]
}

// BindRules selects advice once at wiring time. Higher priority runs outermost,
// ties preserve declaration order. Multiple matches of one rule select it once.
// Like InvokeOnce, each call builds a new chain with one delegation per layer.
// Callers must route each method through the returned entry point explicitly.
func BindRules[In, Out any](name string, body Method[In, Out], rules ...Rule[In, Out]) (Method[In, Out], error) {
	if !token.IsIdentifier(name) || body == nil {
		return nil, fmt.Errorf("aspect: invalid method %q or missing body", name)
	}
	var selected []Rule[In, Out]
	for i, rule := range rules {
		if len(rule.Methods) == 0 || rule.Advice == nil {
			return nil, fmt.Errorf("aspect: rule %d needs a method pattern and advice", i)
		}
		matched := false
		for _, pattern := range rule.Methods {
			if !token.IsIdentifier(strings.ReplaceAll(pattern, "*", "x")) {
				return nil, fmt.Errorf("aspect: invalid method pattern %q in rule %d", pattern, i)
			}
			// Identifiers and '*' cannot contain path separators or character classes.
			ok, _ := path.Match(pattern, name)
			matched = matched || ok
		}
		if matched {
			selected = append(selected, rule)
		}
	}
	if len(selected) == 0 {
		return body, nil
	}
	slices.SortStableFunc(selected, func(a, b Rule[In, Out]) int {
		return cmp.Compare(b.Priority, a.Priority)
	})
	advice := make([]Around[In, Out], len(selected))
	for i, rule := range selected {
		advice[i] = rule.Advice
	}
	return func(ctx context.Context, input In) (Out, error) {
		return InvokeOnce(ctx, name, input, body, advice...)
	}, nil
}
