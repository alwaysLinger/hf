// Package config implements in-memory Hyperf-style configuration paths.
package config

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Repository holds an acyclic tree of map[string]any, []any, nil and scalars.
// Its zero value is ready for use. Do not copy it after first use.
type Repository struct {
	mu   sync.RWMutex
	root map[string]any
}

// New takes a snapshot of the initial configuration.
func New(initial map[string]any) *Repository {
	return &Repository{root: clone(initial).(map[string]any)}
}

// Get always splits dotted keys. An existing nil value suppresses the fallback.
// A func() any fallback runs only on a miss, outside the repository lock.
func (r *Repository) Get(key string, fallback any) any {
	parts := strings.Split(key, ".")
	r.mu.RLock()
	result, found := read(r.root, parts)
	r.mu.RUnlock()
	if found {
		return result
	}
	if f, ok := fallback.(func() any); ok && f != nil {
		return f()
	}
	return fallback
}

// Has checks a literal root key first, then the path. Here '*' is literal.
func (r *Repository) Has(key string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.root[key]; ok {
		return true
	}
	var node any = r.root
	for _, part := range strings.Split(key, ".") {
		child, found := lookup(node, part)
		if !found {
			return false
		}
		node = child
	}
	return true
}

// Set writes the path, replacing intermediate scalars with containers.
// A '*' segment updates all existing children in a single critical section.
func (r *Repository) Set(key string, value any) {
	parts := strings.Split(key, ".")
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.root == nil {
		r.root = make(map[string]any)
	}
	write(r.root, parts, value)
}

func lookup(node any, part string) (any, bool) {
	switch v := node.(type) {
	case map[string]any:
		child, ok := v[part]
		return child, ok
	case []any:
		if i, ok := index(part); ok && i < len(v) {
			return v[i], true
		}
	}
	return nil, false
}

// PHP array keys such as "01" and "+1" are distinct from integer 1.
func index(part string) (int, bool) {
	i, err := strconv.Atoi(part)
	return i, err == nil && i >= 0 && strconv.Itoa(i) == part
}

func read(node any, parts []string) (any, bool) {
	for i, part := range parts {
		if part == "*" {
			return project(node, parts[i+1:])
		}
		child, ok := lookup(node, part)
		if !ok {
			return nil, false
		}
		node = child
	}
	return clone(node), true
}

func project(node any, rest []string) (any, bool) {
	flatten := slices.Contains(rest, "*")
	out := make([]any, 0)
	visit := func(item any) {
		// data_get drops the caller's fallback inside a wildcard.
		value, _ := read(item, rest)
		if flatten {
			if nested, ok := value.([]any); ok {
				out = append(out, nested...)
			}
		} else {
			out = append(out, value)
		}
	}
	switch v := node.(type) {
	case []any:
		for _, item := range v {
			visit(item)
		}
	case map[string]any:
		// Go maps have no insertion order.
		for _, k := range slices.Sorted(maps.Keys(v)) {
			visit(v[k])
		}
	default:
		return nil, false
	}
	return out, true
}

func write(node any, parts []string, value any) any {
	if len(parts) == 0 {
		// Each wildcard destination gets its own independent subtree.
		return clone(value)
	}
	part, rest := parts[0], parts[1:]
	if part == "*" {
		switch v := node.(type) {
		case map[string]any:
			for k, child := range v {
				v[k] = write(child, rest, value)
			}
		case []any:
			for i, child := range v {
				v[i] = write(child, rest, value)
			}
		default:
			return []any{}
		}
		return node
	}
	switch v := node.(type) {
	case map[string]any:
		v[part] = write(v[part], rest, value)
		return v
	case []any:
		if i, ok := index(part); ok && i <= len(v) {
			if i == len(v) {
				v = append(v, nil)
			}
			v[i] = write(v[i], rest, value)
			return v
		}
		// Sparse and mixed PHP arrays are objects, with no invented nil gaps.
		obj := make(map[string]any, len(v)+1)
		for i, child := range v {
			obj[strconv.Itoa(i)] = child
		}
		obj[part] = write(nil, rest, value)
		return obj
	default:
		child := write(nil, rest, value)
		if part == "0" {
			return []any{child}
		}
		return map[string]any{part: child}
	}
}

func clone(node any) any {
	switch v := node.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, child := range v {
			out[key] = clone(child)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, child := range v {
			out[i] = clone(child)
		}
		return out
	default:
		return node
	}
}
