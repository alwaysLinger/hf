package web

import (
	"errors"
	"regexp"
	"slices"
)

// GlobalMiddleware can be injected independently of a named Router.
// The kernel mounts these handlers outside the router middleware.
type GlobalMiddleware []Middleware

// Group expands routes in caller order, copying middleware slices. Nest groups
// by passing the inner result to the outer Group. Prefixes are concatenated
// verbatim, without implicit slash insertion, path cleanup, or redirects.
func Group(prefix string, middleware []Middleware, routes ...Route) []Route {
	out := slices.Clone(routes)
	for i := range out {
		out[i].Pattern = prefix + out[i].Pattern
		out[i].Middleware = slices.Concat(middleware, out[i].Middleware)
	}
	return out
}

// Options is the explicit opt-in to request parsing and stricter route checks.
type Options struct {
	Events     Events
	Routes     []Route
	Global     []Middleware
	Exceptions []ExceptionHandler
	// MaxJSONBytes must be positive. Non-JSON bodies are left to the handler.
	MaxJSONBytes int64
}

// NewServer enables the M2 HTTP adapter. New retains the M1 registration and
// raw-body behavior. Both constructors compile middleware at startup.
func NewServer(opts Options) (*App, error) {
	if opts.MaxJSONBytes <= 0 {
		return nil, errors.New("web: positive MaxJSONBytes required")
	}
	return build(opts)
}

var parameter = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_-]*$")

type methodGroup struct {
	method  string
	dynamic bool
}

func (c *compiled) matches(parts []string) bool {
	if len(c.parts) != len(parts) {
		return false
	}
	for j, s := range c.parts {
		if len(s) > 0 && s[0] == '{' {
			if parts[j] == "" {
				return false
			}
		} else if s != parts[j] {
			return false
		}
	}
	return true
}
