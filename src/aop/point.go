// Package aop supplies the synchronous runtime and compile-time binding markers
// for woven advice.
package aop

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
)

// Next is a typed continuation for a target returning only error.
type Next func(context.Context) error

// Advice handles one layer of a context-bearing woven invocation.
type Advice func(context.Context, Point) error

// Meta identifies the original declaration, independently of generated names.
type Meta struct {
	Package  string
	Receiver string
	Method   string
}

var (
	ErrNextCalled    = errors.New("aop: next already called")
	ErrBinding       = errors.New("aop: missing slot or incompatible type")
	ErrStarted       = errors.New("aop: cannot replace arguments after delegation")
	ErrMissingResult = errors.New("aop: successful short circuit has incomplete results")
	ErrExpired       = errors.New("aop: point outside its invocation")
	ErrNoContext     = errors.New("aop: target does not accept context.Context")
)

// Gate is owned by a single layer of a single call.
type Gate struct{ used atomic.Bool }

// Close prevents a retained typed continuation from running after advice exits.
func (g *Gate) Close() { g.used.Store(true) }

// Enter succeeds at most once, even if the downstream call fails or panics.
func (g *Gate) Enter() bool { return g.used.CompareAndSwap(false, true) }

// Point is valid only inside its advice. Copies share a single continuation.
// Access to the data is synchronous, including across nested layers.
type Point struct{ c *call }

type call struct {
	meta     Meta
	receiver any
	slots    []Slot
	ctx      context.Context
	next     func() error
	nextCtx  func(context.Context) error
	gate     Gate
	written  []bool
	downErr  error
	override bool
}

func (p Point) Meta() Meta {
	if !p.live() {
		return Meta{}
	}
	return p.c.meta
}

// Receiver returns the current instance if it implements T.
func Receiver[T any](p Point) (T, bool) {
	if !p.live() {
		var zero T
		return zero, false
	}
	v, ok := p.c.receiver.(T)
	return v, ok
}

func (p Point) live() bool { return p.c != nil && (p.c.next != nil || p.c.nextCtx != nil) }

// Proceed delegates to the next layer, preserving any current context.
func (p Point) Proceed() error {
	if !p.live() {
		return ErrExpired
	}
	if !p.c.gate.Enter() {
		return ErrNextCalled
	}
	var err error
	if p.c.nextCtx != nil {
		err = p.c.nextCtx(p.c.ctx)
	} else {
		err = p.c.next()
	}
	p.c.override = false
	p.c.downErr = err
	return err
}

// ProceedContext delegates to the next layer with a replacement context.
// Targets without a leading context.Context parameter fail at compile time.
func (p Point) ProceedContext(ctx context.Context) error {
	if !p.live() {
		return ErrExpired
	}
	if p.c.nextCtx == nil {
		return ErrNoContext
	}
	if !p.c.gate.Enter() {
		return ErrNextCalled
	}
	err := p.c.nextCtx(ctx)
	p.c.override = false
	p.c.downErr = err
	return err
}

func runCall(c *call, run func() error) error {
	defer func() {
		c.next = nil
		c.nextCtx = nil
		c.ctx = nil
		c.slots = nil
		c.receiver = nil
		c.written = nil
		c.downErr = nil
	}()
	if err := run(); err != nil {
		return err
	}
	if c.override && c.downErr != nil {
		return c.downErr
	}
	for i, set := range c.written {
		if !set {
			return fmt.Errorf("%w: %s result %d", ErrMissingResult, c.meta.Method, i)
		}
	}
	return nil
}

// Invoke is the generated bridge for error-returning Point advice on a target
// without a leading context.Context parameter.
func Invoke(meta Meta, recv any, written []bool, advice func(Point) error, next func() error, slots ...Slot) error {
	c := &call{meta: meta, receiver: recv, slots: slots, next: next, written: written}
	return runCall(c, func() error { return advice(Point{c}) })
}

// InvokeVoid is the generated bridge for void Point advice on a target without
// a leading context.Context parameter. Any downstream error is preserved.
func InvokeVoid(meta Meta, recv any, written []bool, advice func(Point), next func() error, slots ...Slot) error {
	c := &call{meta: meta, receiver: recv, slots: slots, next: next, written: written}
	return runCall(c, func() error {
		advice(Point{c})
		return c.downErr
	})
}

// InvokeContext is the generated bridge for error-returning Point advice on a
// target accepting context.Context as its first parameter.
func InvokeContext(ctx context.Context, meta Meta, recv any, written []bool, advice Advice, next Next, slots ...Slot) error {
	c := &call{meta: meta, receiver: recv, slots: slots, ctx: ctx, nextCtx: next, written: written}
	return runCall(c, func() error { return advice(ctx, Point{c}) })
}

// InvokeContextVoid is the generated bridge for void Point advice on a target
// accepting context.Context as its first parameter. Any downstream error is preserved.
func InvokeContextVoid(ctx context.Context, meta Meta, recv any, written []bool, advice func(context.Context, Point), next Next, slots ...Slot) error {
	c := &call{meta: meta, receiver: recv, slots: slots, ctx: ctx, nextCtx: next, written: written}
	return runCall(c, func() error {
		advice(ctx, Point{c})
		return c.downErr
	})
}
