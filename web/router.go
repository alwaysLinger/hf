package web

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// NamedRoute adds reverse lookup without changing the shape of Route.
type NamedRoute struct {
	Name  string
	Route Route
}

// NamedGroup prefixes a collection and prepends its middleware, outermost first.
func NamedGroup(prefix string, middleware []Middleware, routes ...NamedRoute) []NamedRoute {
	out := slices.Clone(routes)
	for i, item := range routes {
		out[i].Route = Group(prefix, middleware, item.Route)[0]
	}
	return out
}

// Router is a read-only set of named routes and application middleware.
// Provide *Router through DI to mount these alongside generated handlers.
type Router struct {
	global []Middleware
	routes []Route
	paths  map[string][]string
}

var (
	routeName      = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_.-]*$")
	literalSegment = regexp.MustCompile("^[A-Za-z0-9_.~-]+$")
	routeMethod    = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_-]*$")
)

func components(pattern string) ([]string, error) {
	parts := strings.Split(pattern, "/")
	if len(parts) < 2 || parts[0] != "" {
		return nil, fmt.Errorf("web: invalid named path %q", pattern)
	}
	seen := map[string]bool{}
	for i, s := range parts[1:] {
		if s == "" && i == len(parts)-2 {
			continue
		}
		if literalSegment.MatchString(s) && s != "." && s != ".." {
			continue
		}
		if len(s) < 3 || s[0] != '{' || s[len(s)-1] != '}' || !parameter.MatchString(s[1:len(s)-1]) || seen[s] {
			return nil, fmt.Errorf("web: invalid named route segment %q", s)
		}
		seen[s] = true
	}
	return parts, nil
}

// Reject ambiguous URL ownership even if registration order would break a tie.
func overlaps(a, b Route) bool {
	if !strings.EqualFold(a.Method, b.Method) {
		return false
	}
	left, right := strings.Split(a.Pattern, "/"), strings.Split(b.Pattern, "/")
	if len(left) != len(right) {
		return false
	}
	for i, x := range left {
		y := right[i]
		if x != y && (x == "" || y == "" || (!strings.HasPrefix(x, "{") && !strings.HasPrefix(y, "{"))) {
			return false
		}
	}
	return true
}

// NewRouter snapshots all slices. Patterns use unreserved literal segments and
// whole-segment parameters. Same-method overlaps are rejected at startup.
func NewRouter(global []Middleware, routes ...NamedRoute) (*Router, error) {
	if slices.ContainsFunc(global, func(m Middleware) bool { return m == nil }) {
		return nil, fmt.Errorf("web: nil global middleware")
	}
	rt := &Router{global: slices.Clone(global), paths: make(map[string][]string, len(routes))}
	for _, item := range routes {
		route := item.Route
		if !routeName.MatchString(item.Name) || rt.paths[item.Name] != nil || route.Handle == nil || !routeMethod.MatchString(route.Method) || slices.ContainsFunc(route.Middleware, func(m Middleware) bool { return m == nil }) {
			return nil, fmt.Errorf("web: invalid or duplicate named route %q", item.Name)
		}
		parts, err := components(route.Pattern)
		if err != nil {
			return nil, err
		}
		route.Method = strings.ToUpper(route.Method)
		for _, other := range rt.routes {
			if overlaps(route, other) {
				return nil, fmt.Errorf("web: %s %s overlaps %s", route.Method, route.Pattern, other.Pattern)
			}
		}
		route.Middleware = slices.Clone(route.Middleware)
		rt.paths[item.Name] = parts
		rt.routes = append(rt.routes, route)
	}
	return rt, nil
}

// Mount returns a fresh configuration. Existing globals wrap router globals.
// No middleware factory is invoked until NewServer compiles the final chains.
func (rt *Router) Mount(opts Options) (Options, error) {
	if rt == nil {
		return Options{}, fmt.Errorf("web: nil router")
	}
	for _, route := range rt.routes {
		for _, other := range opts.Routes {
			if overlaps(route, other) {
				return Options{}, fmt.Errorf("web: %s %s overlaps existing %s", route.Method, route.Pattern, other.Pattern)
			}
		}
	}
	opts.Global = slices.Concat(opts.Global, rt.global)
	opts.Routes = slices.Concat(opts.Routes, Group("", nil, rt.routes...))
	return opts, nil
}

// URL builds an origin-relative URL from decoded path values. A value must
// remain one non-dot segment. Query names are sorted by url.Values.Encode.
func (rt *Router) URL(name string, params map[string]string, query url.Values) (string, error) {
	parts, ok := rt.paths[name]
	if !ok {
		return "", fmt.Errorf("web: unknown route %q", name)
	}
	path := slices.Clone(parts)
	used := 0
	for i, s := range parts {
		if !strings.HasPrefix(s, "{") {
			continue
		}
		key := s[1 : len(s)-1]
		v := params[key]
		if v == "" || v == "." || v == ".." || !utf8.ValidString(v) || strings.ContainsAny(v, "/\\") || strings.IndexFunc(v, func(r rune) bool { return r < 32 || r == 127 }) >= 0 {
			return "", fmt.Errorf("web: invalid or missing parameter %q", key)
		}
		path[i] = url.PathEscape(v)
		used++
	}
	if used != len(params) {
		return "", fmt.Errorf("web: unexpected path parameters")
	}
	result := strings.Join(path, "/")
	if q := query.Encode(); q != "" {
		result += "?" + q
	}
	return result, nil
}
