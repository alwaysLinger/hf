package compiler

import (
	"fmt"
	"strings"
)

// Explain follows resolved edges, including the exact source of each
// constructor. Do not call providers or manufacture a second resolution plan.
func (p *Plan) Explain(query string) (string, error) {
	var root *item
	for _, a := range p.Entries {
		if a.Symbol != query && a.Binding != query && (a.Kind != "command" || a.Arguments[0] != query) && (a.Kind != "route" || strings.Join(a.Arguments, " ") != query) {
			continue
		}
		if root != nil {
			return "", fmt.Errorf("ambiguous declaration %q", query)
		}
		root = a
	}
	if root == nil {
		return "", fmt.Errorf("unknown declaration %q", query)
	}
	var buf strings.Builder
	seen := map[*item]bool{}
	var visit func(*item)
	visit = func(a *item) {
		if seen[a] {
			return
		}
		seen[a] = true
		kind := a.Kind
		switch {
		case a.Scoped:
			kind = "scoped"
		case a.Lazy:
			kind = "lazy"
		case kind == "provide" || kind == "bind":
			kind = "shared"
		}
		fmt.Fprintf(&buf, "%s %s", kind, a.Symbol)
		if a.Source != "" {
			fmt.Fprintf(&buf, " (%s)", a.Source)
		}
		if a.bound != nil {
			fmt.Fprintf(&buf, " binds %s", a.Binding)
		}
		fmt.Fprintln(&buf)
		for _, input := range a.Inputs {
			fmt.Fprintf(&buf, "  %s\n", input)
		}
		for _, dep := range a.deps {
			visit(dep)
		}
	}
	visit(root)
	return buf.String(), nil
}
