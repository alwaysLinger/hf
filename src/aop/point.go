// Package aop supplies the synchronous runtime and compile-time binding markers
// for woven advice.
package aop

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
)

// Advice handles one layer of a context-bearing woven invocation.
type Advice func(context.Context, Point) error

// Meta identifies the original declaration, independently of generated names.
type Meta struct {
	Package  string
	Receiver string
	Method   string
}

var (
	ErrProceedInProgress = errors.New("aop: Proceed is already running")
	ErrBinding           = errors.New("aop: missing slot or incompatible type")
	ErrStarted           = errors.New("aop: cannot replace arguments after delegation")
	ErrMissingResult     = errors.New("aop: missing business result")
	ErrExpired           = errors.New("aop: point outside its invocation")
	ErrNoContext         = errors.New("aop: invocation has no context callback")
)

// Point is valid only inside its advice. Copies share a single continuation.
// Access to the data is synchronous, including across nested layers.
type Point struct{ c *Invocation }

// BeforePoint can inspect a call and replace inputs before the downstream layer.
type BeforePoint struct{ before Point }

// AfterPoint can inspect a call and replace results that actually exist.
type AfterPoint struct{ after Point }

// Distinct field names prevent explicit conversions between phases. Keep
// each handle a single pointer to avoid boxing it in the type switch below.
type anyPoint interface {
	BeforePoint | AfterPoint | Point
}

func pointOf[P anyPoint](p P) Point {
	switch v := any(p).(type) {
	case BeforePoint:
		return v.before
	case AfterPoint:
		return v.after
	default:
		return any(p).(Point)
	}
}

func (p BeforePoint) Meta() Meta { return p.before.Meta() }
func (p AfterPoint) Meta() Meta  { return p.after.Meta() }

// Returned reports whether the downstream layer returned normally, including a
// guard rejection. It is false during panic unwinding and after expiration.
func (p AfterPoint) Returned() bool { return p.after.live() && p.after.c.state.returned }

// Invocation holds the state of one advice invocation, across all its delegations.
// A wrapper calls the advice directly, then Finish, and defers Close.
type Invocation struct {
	*bindings
	slots      []Slot
	call       func() error
	callCtx    func(context.Context) error
	delegation atomic.Uint32
	started    atomic.Bool // Invoke bridges may receive a caller-owned frame only once.
}

// Keep scope behind its own pointer. With a flatter layout, passing
// the context to callCtx or returning an error from Finish can make
// variadic arguments in slots escape. See BenchmarkTargets/Literal.
type bindings struct {
	written []bool
	*scope
}

type scope struct {
	meta  *Meta
	state *callState
}

func bind(meta *Meta, written []bool, state *callState) *bindings {
	return &bindings{written: written, scope: &scope{meta: meta, state: state}}
}

// Simple Around calls can omit this state.
type callState struct {
	override   bool // SetError can override a nil advice return.
	returned   bool // AfterPoint observed a normal return.
	receiver   any
	pendingErr error
	ctx        context.Context
}

func (p Point) Meta() Meta {
	if !p.live() {
		return Meta{}
	}
	return *p.c.meta
}

// Receiver returns the current instance if it implements T.
func Receiver[T any, P anyPoint](p P) (T, bool) {
	state := pointOf(p).state()
	if state == nil {
		var zero T
		return zero, false
	}
	v, ok := state.receiver.(T)
	return v, ok
}

func (p Point) live() bool { return p.c != nil && p.c.bindings != nil }

func (p Point) state() *callState {
	if !p.live() {
		return nil
	}
	return p.c.state
}

// SetArg is valid only before the first delegation. Returning from a
// downstream call permits another delegation but never reopens SetArg.
const (
	notStarted uint32 = iota
	inProgress
	returned
)

// Proceed runs the downstream chain with this layer's current arguments.
// Calls must be synchronous and may be repeated until the advice returns.
func (p Point) Proceed() error { return p.proceed(nil, false) }

// ProceedContext replaces the context for this attempt only.
func (p Point) ProceedContext(ctx context.Context) error { return p.proceed(ctx, true) }

func (p Point) proceed(ctx context.Context, replace bool) error {
	if !p.live() {
		return ErrExpired
	}
	c := p.c
	if replace && c.callCtx == nil {
		return ErrNoContext
	}
	if c.delegation.Swap(inProgress) == inProgress {
		return ErrProceedInProgress
	}
	defer c.delegation.Store(returned)

	// A short circuit or a recovered panic must not publish an older result.
	clear(c.written)
	c.record(nil)
	if !replace {
		if c.call != nil {
			return c.record(c.call())
		}
		ctx = c.state.ctx
	}
	return c.record(c.callCtx(ctx))
}

func (c *Invocation) record(err error) error {
	if state := c.state; state != nil {
		state.pendingErr = err
		state.override = false
	}
	return err
}

// Begin creates a layer that only delegates, reads metadata or uses slots.
// Keep the constructors inlineable so the Go compiler sees all captures.
func Begin(meta *Meta, written []bool, call func() error, slots ...Slot) *Invocation {
	if meta == nil || call == nil {
		return &Invocation{}
	}
	return &Invocation{bindings: bind(meta, written, nil), call: call, slots: slots}
}

// BeginFull also tracks the receiver, context and downstream error.
// Generated callers provide either call or callCtx, never both.
func BeginFull(meta *Meta, recv any, written []bool, call func() error, ctx context.Context, callCtx func(context.Context) error, slots ...Slot) *Invocation {
	hasCall, hasCallCtx := call != nil, callCtx != nil
	if meta == nil || hasCall == hasCallCtx {
		return &Invocation{}
	}
	state := &callState{receiver: recv, ctx: ctx}
	return &Invocation{
		bindings: bind(meta, written, state),
		call:     call,
		callCtx:  callCtx,
		slots:    slots,
	}
}

// BeginContext shares the leading argument with SetArg. Proceed reads its
// current value, while ProceedContext passes a value for one attempt only.
func BeginContext(meta *Meta, recv any, written []bool, ctx *context.Context, call func(context.Context) error, slots ...Slot) *Invocation {
	if meta == nil || ctx == nil || call == nil {
		return &Invocation{}
	}
	return &Invocation{
		bindings: bind(meta, written, &callState{receiver: recv}),
		call:     func() error { return call(*ctx) },
		callCtx:  call,
		slots:    slots,
	}
}

// BeginBefore binds only the input and metadata slots used by a generated hook.
func BeginBefore(meta *Meta, recv any, slots ...Slot) (*Invocation, BeforePoint) {
	if meta == nil {
		return &Invocation{}, BeforePoint{}
	}
	c := &Invocation{bindings: bind(meta, nil, &callState{receiver: recv}), slots: slots}
	return c, BeforePoint{Point{c}}
}

// BeginAfter exposes the completed layer's results. A panic in an inner
// deferred hook invalidates even values the target already wrote.
func BeginAfter(meta *Meta, recv any, written []bool, err error, returned bool, slots ...Slot) (*Invocation, AfterPoint) {
	if meta == nil {
		return &Invocation{}, AfterPoint{}
	}
	if !returned {
		written, err = nil, nil
	}
	state := &callState{receiver: recv, pendingErr: err, returned: returned}
	c := &Invocation{bindings: bind(meta, written, state), slots: slots}
	return c, AfterPoint{Point{c}}
}

// Point is available only on an Around invocation with a continuation.
func (c *Invocation) Point() Point {
	if c.call == nil && c.callCtx == nil {
		return Point{}
	}
	return Point{c}
}

// Close invalidates all copies, including during panic unwinding.
func (c *Invocation) Close() {
	c.call, c.callCtx, c.slots, c.bindings = nil, nil, nil, nil
}

// Finish checks the advice return and the completeness of business results.
func (c *Invocation) Finish(err error) error {
	if c.bindings == nil {
		return ErrExpired
	}
	if err != nil {
		return err
	}
	if state := c.state; state != nil && state.override && state.pendingErr != nil {
		return state.pendingErr
	}
	for i, set := range c.written {
		if !set {
			return fmt.Errorf("%w: %s result %d", ErrMissingResult, c.meta.Method, i)
		}
	}
	return nil
}
