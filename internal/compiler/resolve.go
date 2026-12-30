package compiler

import (
	"fmt"
	"go/types"
	"net/http"
	"slices"
	"strings"

	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/web"
)

// MissingBindingError identifies an unresolved service without requiring
// scaffolding tools to parse a human-readable compiler diagnostic.
type MissingBindingError struct {
	Source string
	Type   string
}

func (e *MissingBindingError) Error() string {
	return fmt.Sprintf("%s: missing binding for %s", e.Source, e.Type)
}

func wrapped(t types.Type, name string) (types.Type, bool) {
	if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
		if n, ok := types.Unalias(ptr.Elem()).(*types.Named); ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == core+"di" && n.Obj().Name() == name && n.TypeArgs().Len() == 1 {
			return n.TypeArgs().At(0), true
		}
	}
	return t, false
}
func (p *Plan) selectService(t types.Type, loc string) (*item, error) {
	want, lazy := wrapped(t, "Lazy")
	inner, scoped := wrapped(t, "Scoped")
	if scoped {
		want = inner
	}
	if lazy || scoped {
		for _, c := range p.providers {
			if !c.Lazy && !c.Scoped && types.Identical(c.typ, t) {
				return c, nil
			}
		}
	} else {
		for _, c := range p.providers {
			if c.bound != nil && types.Identical(c.bound, want) {
				return c, nil
			}
		}
	}
	var best *item
	var tied []*item
	for _, c := range append(slices.Clone(p.builtins), p.providers...) {
		if c.Lazy != lazy || c.Scoped != scoped || !types.AssignableTo(c.typ, want) {
			continue
		}
		if (lazy || scoped) && !types.Identical(c.typ, want) {
			continue
		}
		if best == nil || c.Priority > best.Priority {
			best = c
			tied = []*item{c}
		} else if best.Priority == c.Priority {
			tied = append(tied, c)
		}
	}
	if best == nil {
		return nil, &MissingBindingError{Source: loc, Type: key(t)}
	}
	if len(tied) > 1 {
		return nil, fmt.Errorf("%s: ambiguous %s at priority %d: %s (%s) and %s (%s)", loc, key(t), best.Priority, best.Symbol, best.Source, tied[1].Symbol, tied[1].Source)
	}
	return best, nil
}
func (p *Plan) visit(c *item, path []string) error {
	if c.Kind == "builtin" || c.state == 2 {
		return nil
	}
	if c.state == 1 {
		return fmt.Errorf("%s: dependency cycle %s", c.Source, strings.Join(append(path, c.Symbol), " -> "))
	}
	c.state = 1
	for _, dep := range c.deps {
		if err := p.visit(dep.service, append(path, c.Symbol)); err != nil {
			return err
		}
	}
	c.state = 2
	p.sorted = append(p.sorted, c)
	p.Construction = append(p.Construction, c.Symbol)
	return nil
}
func (p *Plan) resolve() error {
	seen := map[string]string{}
	var routes []web.Route
	var locations []string
	// Compare actual Go types, including aliases nested under pointers.
	// Normalize explicit wrapper constructors to the same key as generated ones.
	type registration struct {
		typ          types.Type
		kind, origin string
	}
	var registrations []registration
	register := func(t types.Type, kind, origin string) error {
		for _, old := range registrations {
			if kind == old.kind && types.Identical(t, old.typ) {
				return fmt.Errorf("%s: duplicate binding %s%s, first %s", origin, kind, key(t), old.origin)
			}
		}
		registrations = append(registrations, registration{t, kind, origin})
		return nil
	}
	for _, b := range append(slices.Clone(p.builtins), p.providers...) {
		t, kind := b.typ, ""
		if b.Lazy {
			kind = "lazy "
		} else if b.Scoped {
			kind = "scoped "
		} else if inner, ok := wrapped(t, "Lazy"); ok {
			t, kind = inner, "lazy "
		} else if inner, ok := wrapped(t, "Scoped"); ok {
			t, kind = inner, "scoped "
		}
		origin := b.Source + " " + b.Symbol
		if err := register(t, kind, origin); err != nil {
			return err
		}
		if b.bound != nil {
			if err := register(b.bound, "", origin); err != nil {
				return err
			}
		}
	}
	for _, a := range p.Entries {
		var skip int
		switch a.Kind {
		case "inject":
			for _, f := range a.fields {
				if err := p.addDependency(a, f.Type(), f.Name()); err != nil {
					return err
				}
			}
			continue
		case "options":
			if err := p.requireService(a, "*"+core+"config.Repository"); err != nil {
				return err
			}
			continue
		case "command", "route", "rpc", "job":
			k := a.Kind + " " + strings.Join(a.Arguments, " ")
			if old, ok := seen[k]; ok {
				return fmt.Errorf("%s: duplicate %s, first %s", a.Source, k, old)
			}
			seen[k] = a.Source
			switch a.Kind {
			case "rpc":
				if err := p.requireService(a, rpcTransport); err != nil {
					return err
				}
				skip = 2
			case "job":
				if err := p.requireService(a, jobTransport); err != nil {
					return err
				}
				skip = 3
			case "route":
				skip = 1
				routes = append(routes, web.Route{Method: a.Arguments[0], Pattern: a.Arguments[1], Handle: func(*http.Request) (web.Response, error) { return web.Response{}, nil }})
				locations = append(locations, a.Source)
			default:
				skip = 2
			}
		case "listen":
			skip = 2
			for _, e := range p.events {
				if types.AssignableTo(e.typ, a.typ) {
					a.Matches = append(a.Matches, e.Symbol)
					k := eventKey(a.typ)
					if k != e.Symbol && !slices.Contains(p.aliases[e.Symbol], k) {
						p.aliases[e.Symbol] = append(p.aliases[e.Symbol], k)
					}
				}
			}
			if len(a.Matches) == 0 {
				return fmt.Errorf("%s: no declared event matches %s", a.Source, key(a.typ))
			}
		case "provide", "bind", "boot":
			if a.Scoped {
				skip = 1
			}
		default:
			continue
		}
		for i := skip; i < a.sig.Params().Len(); i++ {
			if err := p.addDependency(a, a.sig.Params().At(i).Type(), ""); err != nil {
				return err
			}
		}
	}
	validate := func(list []web.Route) error {
		_, err := web.NewServer(web.Options{Events: event.New(), MaxJSONBytes: 1, Routes: list})
		return err
	}
	if err := validate(routes); err != nil {
		for i := range routes {
			if failure := validate(routes[:i+1]); failure != nil {
				return fmt.Errorf("%s: %w", locations[i], failure)
			}
		}
		return err
	}
	for _, c := range p.providers {
		if err := p.visit(c, nil); err != nil {
			return err
		}
	}
	return nil
}
func eventKey(t types.Type) string { return strings.TrimPrefix(key(t), "*") }

// Constructor parameters and injected fields use the same selection,
// lifetime checks and topological traversal.
func (p *Plan) addDependency(a *item, typ types.Type, field string) error {
	loc, label := a.Source, key(typ)
	if field != "" {
		loc += " " + a.name + "." + field
		label = field + ": " + label
	}
	if it, ok := typ.Underlying().(*types.Interface); ok && it.NumMethods() == 0 {
		return fmt.Errorf("%s: empty interface dependency", loc)
	}
	dep, err := p.selectService(typ, loc)
	inScope := false
	// At call sites, an exact scoped match competes with a shared service
	// even if one has higher priority. Startup never unwraps a scoped service.
	call := a.Kind == "command" || a.Kind == "route" || a.Kind == "job" || a.Kind == "rpc"
	if _, missing := err.(*MissingBindingError); missing || (call && err == nil) {
		for _, candidate := range p.providers {
			if !candidate.Scoped || !types.Identical(typ, candidate.typ) {
				continue
			}
			if !call {
				return fmt.Errorf("%s: cannot capture scoped %s at startup, inject *di.Scoped[T]", loc, key(typ))
			}
			if !missing {
				_, scoped := wrapped(typ, "Scoped")
				_, lazy := wrapped(typ, "Lazy")
				if scoped || lazy {
					break // An explicitly requested wrapper already resolved.
				}
				return fmt.Errorf("%s: %s: ambiguous lifetime for %s: shared %s (%s) and scoped %s (%s); inject *di.Scoped[T] or use a distinct shared type",
					loc, a.Symbol, label, dep.Symbol, dep.Source, candidate.Symbol, candidate.Source)
			}
			dep, err, inScope = candidate, nil, true
			break
		}
	}
	if err != nil {
		return err
	}
	separate := dep.Separate && types.Identical(dep.bound, typ)
	if separate {
		label += " (separate)"
	}
	a.Inputs = append(a.Inputs, label+" <- "+dep.Symbol)
	a.deps = append(a.deps, dependency{service: dep, separate: separate, inScope: inScope})
	return nil
}
