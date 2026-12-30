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

// A provider may create a DI handle itself or let the generator create it.
// Both register the same key. Only the latter opts into implicit acquisition.
type serviceKey struct {
	typ    types.Type
	handle string
}

func requestKey(t types.Type) serviceKey {
	p, ok := types.Unalias(t).(*types.Pointer)
	if ok {
		n, ok := types.Unalias(p.Elem()).(*types.Named)
		if ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == core+"di" && n.TypeArgs().Len() == 1 {
			switch n.Obj().Name() {
			case "Lazy", "Scoped":
				return serviceKey{n.TypeArgs().At(0), strings.ToLower(n.Obj().Name())}
			}
		}
	}
	return serviceKey{typ: t}
}

func (a *item) registrationKey() serviceKey {
	switch {
	case a.Scoped:
		return serviceKey{a.typ, "scoped"}
	case a.Lazy:
		return serviceKey{a.typ, "lazy"}
	}
	return requestKey(a.typ)
}

func (k serviceKey) same(other serviceKey) bool {
	return k.handle == other.handle && types.Identical(k.typ, other.typ)
}

func (a *item) matches(request serviceKey) bool {
	if request.handle != "" {
		return a.registration.same(request)
	}
	// Ordinary constructors may return handles that also implement a
	// user interface. Preserve the normal Go assignability rule here.
	return !a.Scoped && !a.Lazy && types.AssignableTo(a.typ, request.typ)
}

func (p *Plan) selectService(t types.Type, request serviceKey, loc string) (*item, error) {
	if request.handle == "" {
		for _, c := range p.providers {
			if c.bound != nil && types.Identical(c.bound, t) {
				return c, nil
			}
		}
	}
	var best *item
	var tied []*item
	for _, c := range append(slices.Clone(p.builtins), p.providers...) {
		if !c.matches(request) {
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
	type registration struct {
		serviceKey
		origin string
	}
	var registrations []registration
	register := func(k serviceKey, origin string) error {
		for _, old := range registrations {
			if old.same(k) {
				name := strings.TrimSpace(k.handle + " " + key(k.typ))
				return fmt.Errorf("%s: duplicate binding %s, first %s", origin, name, old.origin)
			}
		}
		registrations = append(registrations, registration{k, origin})
		return nil
	}
	for _, b := range append(slices.Clone(p.builtins), p.providers...) {
		b.registration = b.registrationKey()
		origin := b.Source + " " + b.Symbol
		if err := register(b.registration, origin); err != nil {
			return err
		}
		if b.bound != nil {
			if err := register(serviceKey{typ: b.bound}, origin); err != nil {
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
			if a.entry == nil {
				continue
			}
			k := a.entryName()
			if old, ok := seen[k]; ok {
				return fmt.Errorf("%s: duplicate %s, first %s", a.Source, k, old)
			}
			seen[k] = a.Source
			skip = a.entry.fixed
			if transport := a.entry.transport; transport != "" {
				if err := p.requireService(a, transport); err != nil {
					return err
				}
			}
			if a.Kind == "route" {
				routes = append(routes, web.Route{Method: a.Arguments[0], Pattern: a.Arguments[1], Handle: func(*http.Request) (web.Response, error) { return web.Response{}, nil }})
				locations = append(locations, a.Source)
			}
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
	request := requestKey(typ)
	dep, err := p.selectService(typ, request, loc)
	inScope := false
	// At call sites, an exact scoped match competes with a shared service
	// even if one has higher priority. Startup never unwraps a scoped service.
	call := a.entry != nil
	if _, missing := err.(*MissingBindingError); missing || (call && err == nil) {
		for _, candidate := range p.providers {
			if !candidate.Scoped || !types.Identical(typ, candidate.typ) {
				continue
			}
			if !call {
				return fmt.Errorf("%s: cannot capture scoped %s at startup, inject *di.Scoped[T]", loc, key(typ))
			}
			if !missing {
				if request.handle != "" {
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
