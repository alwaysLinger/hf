package compiler

import (
	"fmt"
	"strings"
)

// Explain follows resolved edges, including the exact source of each
// constructor. Do not call providers or manufacture a second resolution plan.
func (p *Plan) Explain(query string) (string, error) {
	var root, namedCommand *item
	for _, a := range p.Entries {
		// A typed query such as "job greeting" takes precedence over a
		// command with that name. "command job greeting" selects it explicitly.
		if a.Kind == "command" && a.Arguments[0] == query {
			namedCommand = a
		}
		if !a.matchesQuery(query) {
			continue
		}
		if root != nil {
			return "", fmt.Errorf("ambiguous declaration %q", query)
		}
		root = a
	}
	if root == nil {
		root = namedCommand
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
		if a.Kind == "rpc" || a.Kind == "job" || a.Kind == "options" {
			fmt.Fprintf(&buf, " [%s]", a.Arguments[0])
		}
		if a.Source != "" {
			fmt.Fprintf(&buf, " (%s)", a.Source)
		}
		if a.bound != nil {
			fmt.Fprintf(&buf, " binds %s", a.Binding)
			if a.Separate {
				buf.WriteString(" (separate)")
			}
		}
		fmt.Fprintln(&buf)
		if a.entry != nil {
			fmt.Fprintf(&buf, "  %s\n", a.owner())
		}
		for i, input := range a.Inputs {
			if a.entry != nil {
				input += " [" + a.deps[i].description() + "]"
			}
			fmt.Fprintf(&buf, "  %s\n", input)
		}
		for _, dep := range a.deps {
			visit(dep.service)
		}
	}
	visit(root)
	return buf.String(), nil
}

func (a *item) matchesQuery(query string) bool {
	if a.Symbol == query || (a.Binding != "" && (a.Binding == query || a.packagePath+"."+a.Arguments[0] == query)) {
		return true
	}
	switch a.Kind {
	case "rpc", "job", "options", "command":
		return a.Kind+" "+a.Arguments[0] == query
	case "route":
		return strings.Join(a.Arguments, " ") == query
	}
	return false
}

// EntryBindings describes resolved application entry points for a change
// preview. Only symbols, module names and storage decisions are included.
func (p *Plan) EntryBindings() map[string]string {
	bindings := map[string]string{}
	for _, a := range p.Entries {
		if a.entry == nil {
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s [%s]", a.Symbol, a.owner())
		for _, d := range a.deps {
			fmt.Fprintf(&b, " <- %s [%s]", d.service.Symbol, d.description())
		}
		bindings[a.entryName()] = b.String()
	}
	return bindings
}

func (a *item) owner() string {
	if a.Kind == "builtin" {
		return "runtime"
	}
	if a.component {
		return "component module " + a.module
	}
	return "application module " + a.module
}

func (d dependency) description() string {
	use := "shared"
	switch {
	case d.inScope:
		use = "scoped value"
	case d.separate:
		use = "separate binding"
	case d.service.registration.handle != "":
		use = d.service.registration.handle + " handle"
	}
	return use + ", " + d.service.owner()
}
