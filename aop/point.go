// Package aop declares aspects and weaving rules for the HF compiler.
// Use package-level blank variable declarations for Weave, Require and
// OnAnnotation. A native Go build leaves those rules inactive and an
// unprocessed Require panics during package initialization.
package aop

import (
	"context"

	"github.com/hyperf/hf/aop/runtime"
)

// Aspect controls one layer of a call. Process may skip the next layer or
// invoke it repeatedly in sequence. Return p.Proceed() to pass its error on.
type Aspect interface {
	Process(ctx context.Context, p Point) error
}

// Func adapts a function to Aspect. HF requires a named function declaration
// or a concrete instantiation of one and calls it directly in woven code.
type Func func(ctx context.Context, p Point) error

// Process calls f with the current context and point.
func (f Func) Process(ctx context.Context, p Point) error { return f(ctx, p) }

// RequireError embeds a signature constraint in a struct aspect. Embed it
// by value to require error as the last result of every target declaration.
type RequireError struct{}

// RequireContext embeds a signature constraint in a struct aspect. Embed it
// by value to require context.Context as the first non-receiver parameter.
type RequireContext struct{}

// Meta describes the target declaration and its context and error channels.
type Meta = runtime.Meta

// Point is valid only during the current synchronous Process call. Unwoven
// same-package helpers, unwoven aspect methods and local aliases stay on the
// zero-allocation fast path. Synchronous cross-package, interface, callback or
// variable-key uses fall back to full dynamic slots for that layer.
// Do not pass Point to a woven same-package helper, retain it,
// use it in a goroutine or write/delegate from deferred code. HF checks
// statically known calls. Callers must enforce these rules for opaque callbacks.
type Point = runtime.Point

// UnhandledError is the panic value when an error escapes the outermost
// aspect of a target without a trailing error result.
type UnhandledError = runtime.UnhandledError
