// Package aspect binds typed around advice to an explicit method entry point.
// The caller wires that entry point into the receiver before publishing it.
package aspect

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
)

// Method is a bound method. Group multiple parameters or results in a struct.
type Method[In, Out any] func(context.Context, In) (Out, error)

// Around constructs a method that may delegate to next. Keep per-invocation
// state inside the returned function when sharing a receiver across requests.
type Around[In, Out any] func(name string, next Method[In, Out]) Method[In, Out]

// Bind builds an immutable call chain in declaration order, outermost first.
// With no advice the returned method is body. Bind does not intercept other
// calls to body or infer a policy from the method name.
func Bind[In, Out any](name string, body Method[In, Out], advice ...Around[In, Out]) (Method[In, Out], error) {
	return bind(name, body, advice, false)
}

// ErrNextCalled reports a second delegation in the same layer of InvokeOnce.
var ErrNextCalled = errors.New("aspect: next already called")

// InvokeOnce builds a fresh chain for one call. Each layer may short-circuit
// or call next at most once, even when that call fails or panics. A second
// attempt gets the zero result and ErrNextCalled, never a cached return value.
func InvokeOnce[In, Out any](ctx context.Context, name string, input In, body Method[In, Out], advice ...Around[In, Out]) (Out, error) {
	fn, err := bind(name, body, advice, true)
	if err != nil {
		var zero Out
		return zero, err
	}
	return fn(ctx, input)
}

func singleUse[In, Out any](next Method[In, Out]) Method[In, Out] {
	var called atomic.Bool
	return func(ctx context.Context, input In) (Out, error) {
		if !called.CompareAndSwap(false, true) {
			var zero Out
			return zero, ErrNextCalled
		}
		return next(ctx, input)
	}
}

func bind[In, Out any](name string, body Method[In, Out], advice []Around[In, Out], once bool) (Method[In, Out], error) {
	if body == nil {
		return nil, fmt.Errorf("aspect: %s has no method body", name)
	}
	next := body
	for i := len(advice) - 1; i >= 0; i-- {
		if advice[i] == nil {
			return nil, fmt.Errorf("aspect: %s advice %d is nil", name, i)
		}
		if once {
			next = singleUse(next)
		}
		next = advice[i](name, next)
		if next == nil {
			return nil, fmt.Errorf("aspect: %s advice %d returned a nil method", name, i)
		}
	}
	return next, nil
}
