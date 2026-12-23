package event

import (
	"context"
	"errors"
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
			d.targets[alias] = append(d.targets[alias], concrete)
		}
	}
	return d, nil
}

// On registers the listener in each matching queue as one atomic operation.
// A frozen queue ignores a late registration, but other queues still accept it.
func (d *NamedDispatcher) On(name string, priority int, listener Listener) error {
	if len(d.targets[name]) == 0 || listener == nil {
		return d.base.On(name, priority, listener)
	}
	// Use the same lock as Dispatcher.snapshot. Appending in registration
	// order preserves ties even when concrete and interface listeners alternate.
	d.base.mu.Lock()
	defer d.base.mu.Unlock()
	register := func(target string) {
		q := d.base.queueFor(target)
		if !q.frozen {
			q.entries = append(q.entries, registration{priority, listener})
		}
	}
	register(name)
	for _, target := range d.targets[name] {
		register(target)
	}
	return nil
}

// Dispatch uses the exact-name dispatcher's priority, stop and error semantics.
func (d *NamedDispatcher) Dispatch(ctx context.Context, name string, payload any) error {
	return d.base.Dispatch(ctx, name, payload)
}
