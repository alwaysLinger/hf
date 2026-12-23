// Package event dispatches synchronous events by exact name.
package event

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
)

// Listener receives the caller's context and payload. Returning an error
// immediately aborts dispatch and passes that error back to the caller.
type Listener func(context.Context, any) error

// Stoppable payloads can end propagation after any successful listener.
type Stoppable interface {
	IsPropagationStopped() bool
}

type registration struct {
	priority int
	listener Listener
}

type queue struct {
	entries []registration
	frozen  bool
}

// Dispatcher is safe for concurrent use. Its zero value is ready to use.
// Listeners and their payloads must handle any concurrent access themselves.
type Dispatcher struct {
	mu     sync.Mutex
	queues map[string]*queue
}

// New returns an empty dispatcher.
func New() *Dispatcher { return &Dispatcher{} }

// queueFor must be called with d.mu held.
func (d *Dispatcher) queueFor(name string) *queue {
	if d.queues == nil {
		d.queues = make(map[string]*queue)
	}
	if d.queues[name] == nil {
		d.queues[name] = &queue{}
	}
	return d.queues[name]
}

// On registers a listener. Higher priorities run first, ties in registration
// order. As with Hyperf's cache for named classes, registering after the first
// Dispatch for this name succeeds but does not change that name's queue.
func (d *Dispatcher) On(name string, priority int, listener Listener) error {
	if name == "" {
		return errors.New("event: empty name")
	}
	if listener == nil {
		return errors.New("event: nil listener")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	q := d.queueFor(name)
	if !q.frozen {
		q.entries = append(q.entries, registration{priority, listener})
	}
	return nil
}

func (d *Dispatcher) snapshot(name string) []registration {
	d.mu.Lock()
	defer d.mu.Unlock()
	q := d.queueFor(name)
	if !q.frozen {
		slices.SortStableFunc(q.entries, func(a, b registration) int {
			return cmp.Compare(b.priority, a.priority)
		})
		q.frozen = true
	}
	return q.entries
}

// Dispatch calls each listener synchronously without holding the registry lock.
// The stop check deliberately follows the callback, even for a pre-stopped event.
func (d *Dispatcher) Dispatch(ctx context.Context, name string, payload any) error {
	if name == "" {
		return errors.New("event: empty name")
	}
	stop, _ := payload.(Stoppable)
	for _, entry := range d.snapshot(name) {
		if err := entry.listener(ctx, payload); err != nil {
			return err
		}
		if stop != nil && stop.IsPropagationStopped() {
			break
		}
	}
	return nil
}
