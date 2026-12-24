package compiler

import (
	"fmt"
	"go/types"
	"net/http"
	"slices"
	"strings"

	"github.com/huangdijia/hyperf-go/src/event"
	"github.com/huangdijia/hyperf-go/src/web"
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

func lazyArg(t types.Type) (types.Type, bool) {
	if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
		if n, ok := ptr.Elem().(*types.Named); ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == core+"di" && n.Obj().Name() == "Lazy" && n.TypeArgs().Len() == 1 {
			return n.TypeArgs().At(0), true
		}
	}
	return t, false
}
func (p *Plan) selectService(t types.Type, loc string) (*item, error) {
	want, lazy := lazyArg(t)
	var best *item
	var tied []*item
	for _, c := range append(slices.Clone(p.builtins), p.providers...) {
		if c.Lazy != lazy || !types.AssignableTo(c.typ, want) {
			continue
		}
		if lazy && !types.Identical(c.typ, want) {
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
		if err := p.visit(dep, append(path, c.Symbol)); err != nil {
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
	for _, b := range append(slices.Clone(p.builtins), p.providers...) {
		k := key(b.typ)
		if b.Lazy {
			k = "lazy " + k
		}
		if old, ok := seen[k]; ok {
			return fmt.Errorf("%s: duplicate binding %s, first %s", b.Source, k, old)
		}
		seen[k] = b.Source + " " + b.Symbol
	}
	for _, a := range p.Entries {
		var skip int
		switch a.Kind {
		case "command", "route":
			k := a.Kind + " " + strings.Join(a.Arguments, " ")
			if old, ok := seen[k]; ok {
				return fmt.Errorf("%s: duplicate %s, first %s", a.Source, k, old)
			}
			seen[k] = a.Source
			if a.Kind == "route" {
				skip = 1
				routes = append(routes, web.Route{Method: a.Arguments[0], Pattern: a.Arguments[1], Handle: func(*http.Request) (web.Response, error) { return web.Response{}, nil }})
				locations = append(locations, a.Source)
			} else {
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
		case "provide", "boot":
		default:
			continue
		}
		for i := skip; i < a.sig.Params().Len(); i++ {
			typ := a.sig.Params().At(i).Type()
			if it, ok := typ.Underlying().(*types.Interface); ok && it.NumMethods() == 0 {
				return fmt.Errorf("%s: empty interface dependency", a.Source)
			}
			dep, err := p.selectService(typ, a.Source)
			if err != nil {
				return err
			}
			a.Inputs = append(a.Inputs, key(typ)+" <- "+dep.Symbol)
			a.deps = append(a.deps, dep)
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
