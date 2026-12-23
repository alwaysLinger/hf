// Package aspect binds typed around advice to an explicit method entry point.
// The caller wires that entry point into the receiver before publishing it.
package aspect

import (
	"context"
	"fmt"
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
	if body == nil {
		return nil, fmt.Errorf("aspect: %s has no method body", name)
	}
	next := body
	for i := len(advice) - 1; i >= 0; i-- {
		if advice[i] == nil {
			return nil, fmt.Errorf("aspect: %s advice %d is nil", name, i)
		}
		next = advice[i](name, next)
		if next == nil {
			return nil, fmt.Errorf("aspect: %s advice %d returned a nil method", name, i)
		}
	}
	return next, nil
}
