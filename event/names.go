package event

import (
	"context"
	"errors"
	"sync"
)

// NamedDispatcher extends exact-name dispatch with explicit parent/interface
// matches. Like Dispatcher, it is safe for concurrent use and has a usable zero
// value. The concrete event name is supplied by the caller, never inferred.
type NamedDispatcher struct {
	base    Dispatcher
	targets map[string][]string
}

// NewNamed compiles a table keyed by concrete event name. Each value lists all
// additional names matched by that event, including any inherited interfaces.
// Matching is not transitive. Self and repeated names never duplicate a match.
func NewNamed(matches map[string][]string) (*NamedDispatcher, error) {
	d := &NamedDispatcher{targets: make(map[string][]string)}
	for concrete, aliases := range matches {
		if concrete == "" {
			return nil, errors.New("event: empty concrete name")
		}
		seen := map[string]bool{concrete: true}
		for _, alias := range aliases {
			if alias == "" {
				return nil, errors.New("event: empty match name")
			}
			if seen[alias] {
				continue
			}
			seen[alias] = true
			if d.targets[alias] == nil {
				d.targets[alias] = []string{alias}
			}
			d.targets[alias] = append(d.targets[alias], concrete)
		}
	}
	return d, nil
}

// BeginBinding protects application assembly from premature dispatch. Until
// finish is called, Dispatch fails without freezing a queue and On rejects a
// registration if any matching queue is already frozen. Existing snapshots
// remain intact. Only one binding can be active. Calling finish again is safe.
func (d *NamedDispatcher) BeginBinding() (finish func(), err error) {
	d.base.mu.Lock()
	defer d.base.mu.Unlock()
	if d.base.binding {
		return nil, errors.New("event: listener binding already in progress")
	}
	d.base.binding = true
	return sync.OnceFunc(func() {
		d.base.mu.Lock()
		d.base.binding = false
		d.base.mu.Unlock()
	}), nil
}

// On registers the listener in each matching queue as one atomic operation.
// Outside BeginBinding a frozen queue ignores late registration while other
// queues still accept it.
func (d *NamedDispatcher) On(name string, priority int, listener Listener) error {
	if targets := d.targets[name]; len(targets) != 0 {
		return d.base.on(targets, priority, listener)
	}
	return d.base.On(name, priority, listener)
}

// Dispatch uses the exact-name dispatcher's priority, stop and error semantics.
func (d *NamedDispatcher) Dispatch(ctx context.Context, name string, payload any) error {
	return d.base.Dispatch(ctx, name, payload)
}

// DispatchLazy follows the exact-name dispatcher's snapshot and payload rules.
func (d *NamedDispatcher) DispatchLazy(ctx context.Context, name string, build func() any) error {
	return d.base.DispatchLazy(ctx, name, build)
}
