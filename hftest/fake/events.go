package fake

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/hyperf/hf/event"
)

// Events counts deliveries on a dedicated named dispatcher. It is safe for
// concurrent use and retains no payloads.
type Events struct {
	bus    *event.NamedDispatcher
	counts map[string]*atomic.Int64
}

// NewEvents registers a priority-zero listener for each exact name. Supply
// at least one name. Empty and duplicate names are rejected.
func NewEvents(names ...string) (*Events, error) {
	if len(names) == 0 {
		return nil, errors.New("fake: at least one event name required")
	}
	bus, err := event.NewNamed(nil)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]*atomic.Int64, len(names))
	for _, name := range names {
		if counts[name] != nil {
			return nil, errors.New("fake: duplicate event name")
		}
		n := new(atomic.Int64)
		if err := bus.On(name, 0, func(context.Context, any) error {
			n.Add(1)
			return nil
		}); err != nil {
			return nil, err
		}
		counts[name] = n
	}
	return &Events{bus: bus, counts: counts}, nil
}

// Bus returns the dispatcher to pass to the code under test.
func (e *Events) Bus() *event.NamedDispatcher { return e.bus }

// Count reports how often dispatch reached the listener and whether name was
// registered. An earlier listener can stop propagation or return an error.
func (e *Events) Count(name string) (int, bool) {
	n := e.counts[name]
	if n == nil {
		return 0, false
	}
	return int(n.Load()), true
}
