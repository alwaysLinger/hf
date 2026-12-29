// Package di assembles explicit, typed application providers before serving requests.
// Reflection only identifies Go types. No field scanning or method invocation is used.
package di

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
)

type Provider func(*Registry) error
type factory func(*Container) (any, error)
type Registry struct {
	defs   map[reflect.Type]factory
	order  []reflect.Type
	sealed bool
}
type Container struct {
	defs     map[reflect.Type]factory
	shared   map[reflect.Type]any
	building map[reflect.Type]bool
	release  []func() error
	once     sync.Once
	result   error
}

// Provide registers one constructor per service type. Use an interface as T to bind it.
// Constructors are synchronous. Return explicitly owned cleanup functions via Own.
func Provide[T any](r *Registry, f func(*Container) (T, error)) error {
	key := reflect.TypeFor[T]()
	if r.sealed || f == nil || r.defs[key] != nil {
		return fmt.Errorf("invalid or duplicate binding %v", key)
	}
	r.order = append(r.order, key)
	r.defs[key] = func(c *Container) (any, error) {
		value, err := f(c)
		if err != nil {
			return nil, err
		}
		v := reflect.ValueOf(value)
		if !v.IsValid() {
			return nil, fmt.Errorf("nil service %v", key)
		}
		switch v.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Chan, reflect.Func, reflect.Interface:
			if v.IsNil() {
				return nil, fmt.Errorf("nil service %v", key)
			}
		}
		return value, nil
	}
	return nil
}

// Build freezes all registrations before running constructors. On failure the
// registered cleanups run in reverse acquisition order, including partial startup.
func Build(providers ...Provider) (*Container, error) {
	r := &Registry{defs: make(map[reflect.Type]factory)}
	for i, p := range providers {
		if p == nil {
			return nil, fmt.Errorf("nil provider %d", i)
		}
		if err := p(r); err != nil {
			return nil, fmt.Errorf("provider %d: %w", i, err)
		}
	}
	r.sealed = true
	c := &Container{defs: r.defs, shared: map[reflect.Type]any{}, building: map[reflect.Type]bool{}}
	defer func() {
		if v := recover(); v != nil {
			c.building = nil
			_ = c.Close()
			panic(v)
		}
	}()
	for _, k := range r.order {
		if _, err := c.resolve(k); err != nil {
			c.building = nil
			return nil, errors.Join(err, c.Close())
		}
	}
	c.building = nil // shared is now read-only, including for concurrent Make calls.
	return c, nil
}
func (c *Container) resolve(k reflect.Type) (any, error) {
	if v, ok := c.shared[k]; ok {
		return v, nil
	}
	factory, ok := c.defs[k]
	if !ok {
		return nil, fmt.Errorf("no provider for %v", k)
	}
	if c.building == nil {
		return nil, fmt.Errorf("unavailable service %v", k)
	}
	if c.building[k] {
		return nil, fmt.Errorf("cycle at %v", k)
	}
	c.building[k] = true
	defer delete(c.building, k)
	v, err := factory(c)
	if err != nil {
		return nil, fmt.Errorf("%v: %w", k, err)
	}
	c.shared[k] = v
	return v, nil
}
func Get[T any](c *Container) (T, error) {
	var zero T
	v, err := c.resolve(reflect.TypeFor[T]())
	if err != nil {
		return zero, err
	}
	return v.(T), nil
}

// Make constructs only the requested root afresh. Its Get dependencies stay shared.
// Transient resources must be released by the caller.
func Make[T any](c *Container) (T, error) {
	var zero T
	if c.building != nil {
		return zero, errors.New("Make is only valid after startup")
	}
	return construct[T](c)
}

// construct bypasses only the root cache. BindSeparate also uses it at startup,
// while the interface key is still protected by resolve's cycle check.
func construct[T any](c *Container) (T, error) {
	var zero T
	k := reflect.TypeFor[T]()
	f, ok := c.defs[k]
	if !ok {
		return zero, fmt.Errorf("no provider for %v", k)
	}
	v, err := f(c)
	if err != nil {
		return zero, err
	}
	return v.(T), nil
}

// Own is for constructor-acquired resources during Build only.
func (c *Container) Own(release func() error) error {
	if c.building == nil || release == nil {
		return errors.New("cleanup requires startup and a non-nil function")
	}
	c.release = append(c.release, release)
	return nil
}

// Close after draining the host. Callers must not use resolved services after shutdown.
func (c *Container) Close() error {
	c.once.Do(func() {
		for i := len(c.release) - 1; i >= 0; i-- {
			c.result = errors.Join(c.result, runCleanup(c.release[i]))
		}
	})
	return c.result
}

func runCleanup(fn func() error) (err error) {
	defer func() {
		if v := recover(); v != nil {
			if cause, ok := v.(error); ok {
				err = fmt.Errorf("cleanup panic: %w", cause)
			} else {
				err = fmt.Errorf("cleanup panic: %v", v)
			}
		}
	}()
	return fn()
}
