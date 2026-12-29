// Package task runs bounded, process-local tasks. Use a durable queue for work
// that must survive a process crash.
package task

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

var ErrClosed = errors.New("task: pool closed")
var ErrBusy = errors.New("task: pool at capacity")

type Pool struct {
	slots  chan struct{}
	mu     sync.Mutex
	closed bool
	done   chan struct{}
}
type Future[T any] struct {
	done  chan struct{}
	value T
	err   error
}

func New(limit int) (*Pool, error) {
	if limit < 1 {
		return nil, errors.New("task: require positive limit")
	}
	return &Pool{slots: make(chan struct{}, limit), done: make(chan struct{})}, nil
}

// Submit starts a task or returns ErrBusy without starting a goroutine. ctx
// belongs to the task, and cancellation requires cooperation from fn.
func Submit[T any](ctx context.Context, p *Pool, fn func(context.Context) (T, error)) (*Future[T], error) {
	if p == nil || fn == nil {
		return nil, errors.New("task: missing pool or function")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.slots == nil {
		return nil, ErrClosed
	}
	select {
	case p.slots <- struct{}{}:
	default:
		return nil, ErrBusy
	}
	f := &Future[T]{err: errors.New("task: callback exited without returning"), done: make(chan struct{})}
	go func() {
		defer func() {
			if v := recover(); v != nil {
				f.err = fmt.Errorf("task: panic: %v", v)
			}
			p.mu.Lock()
			<-p.slots
			close(f.done)
			if p.closed && len(p.slots) == 0 {
				close(p.done)
			}
			p.mu.Unlock()
		}()
		f.value, f.err = fn(ctx)
	}()
	return f, nil
}

// Wait may be repeated. A caller timeout does not imply a task rollback.
func (f *Future[T]) Wait(ctx context.Context) (T, error) {
	select {
	case <-f.done:
		return f.value, f.err
	default:
	}
	select {
	case <-f.done:
		return f.value, f.err
	case <-ctx.Done():
		var z T
		return z, ctx.Err()
	}
}

// Shutdown closes admission and waits for accepted work. Retry with another
// context to continue waiting if this deadline expires.
func (p *Pool) Shutdown(ctx context.Context) error {
	p.mu.Lock()
	if p.done == nil {
		p.mu.Unlock()
		return ErrClosed
	}
	if !p.closed {
		p.closed = true
		if len(p.slots) == 0 {
			close(p.done)
		}
	}
	p.mu.Unlock()
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
