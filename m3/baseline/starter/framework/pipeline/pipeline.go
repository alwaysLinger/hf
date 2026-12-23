// Package pipeline composes synchronous, reusable Hyperf-style callable pipes.
package pipeline

import (
	"errors"
	"slices"
)

// Next is the rest of the pipeline. Each call reruns the complete suffix.
type Next[T any] func(T) (T, error)

// Pipe may short-circuit, call next repeatedly, or handle its value and error.
type Pipe[T any] func(T, Next[T]) (T, error)

// Pipeline is mutable. Reuse sequentially or create one instance per request.
// Its zero value has an empty pipe list and sends the zero value of T.
type Pipeline[T any] struct {
	input  T
	pipes  []Pipe[T]
	finish func(T) error
}

// Send changes the input without changing the pipe list or finalizer.
func (p *Pipeline[T]) Send(v T) *Pipeline[T] {
	p.input = v
	return p
}

// Through replaces all pipes. The first argument is the outermost pipe.
func (p *Pipeline[T]) Through(pipes ...Pipe[T]) *Pipeline[T] {
	p.pipes = slices.Clone(pipes)
	return p
}

// Finally replaces the finalizer. It runs once per Then, with the value
// stored by Send, even on a short circuit, returned error, or panic.
func (p *Pipeline[T]) Finally(fn func(T) error) *Pipeline[T] {
	p.finish = fn
	return p
}

// Then folds the pipes around destination. A finalizer error replaces a
// normal result or returned error. Panics still unwind the caller's stack.
func (p *Pipeline[T]) Then(destination Next[T]) (result T, err error) {
	if destination == nil {
		return result, errors.New("pipeline: missing destination")
	}
	next := destination
	for _, pipe := range slices.Backward(p.pipes) {
		tail := next
		next = func(v T) (T, error) {
			if pipe == nil {
				var zero T
				return zero, errors.New("pipeline: nil pipe")
			}
			return pipe(v, tail)
		}
	}
	defer func() {
		if p.finish != nil {
			if failure := p.finish(p.input); failure != nil {
				var zero T
				result, err = zero, failure
			}
		}
	}()
	return next(p.input)
}

// ThenReturn uses the identity destination.
func (p *Pipeline[T]) ThenReturn() (T, error) {
	return p.Then(func(v T) (T, error) { return v, nil })
}
