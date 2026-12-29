package discovery

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"time"
)

// Registration owns one or more registered instances. Use one unique ID per running
// instance and wait for Close before reusing it.
type Registration struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

// RegisterScoped registers synchronously after the listener is ready. Parent
// cancellation, heartbeat failure or Close stops heartbeats and deregisters
// once, using a fresh three-second context for cleanup.
func RegisterScoped(ctx context.Context, r Registry, v Instance) (*Registration, error) {
	if r == nil {
		return nil, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := r.Register(ctx, v); err != nil {
		return nil, err
	}
	run, cancel := context.WithCancel(ctx)
	reg := &Registration{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(reg.done)
		defer cancel()
		err := heartbeat(run, r, v)
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer stop()
		reg.err = errors.Join(err, r.Deregister(cleanup, v))
	}()
	return reg, nil
}

// Done closes after deregistration finishes. Call Close to read the result.
func (r *Registration) Done() <-chan struct{} { return r.done }

// Close withdraws the instances and waits for cleanup. Concurrent callers
// observe the same heartbeat and deregistration errors. Cancellation of the
// parent is a normal shutdown and is not itself a Close error.
func (r *Registration) Close() error {
	r.cancel()
	<-r.done
	return r.err
}

func heartbeat(ctx context.Context, r Registry, v Instance) error {
	beater, ok := r.(interface {
		Heartbeat(context.Context, Instance) error
	})
	if !ok {
		<-ctx.Done()
		return nil
	}
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			if err := beater.Heartbeat(ctx, v); err != nil {
				if errors.Is(err, ctx.Err()) {
					return nil
				}
				return err
			}
		}
	}
}

const groupOwnerKey = "hf_group_owner"

type inspectRegistration func(context.Context, Instance) (owner string, found bool, err error)

// Bind an independent marker to the native client used by this group,
// including any subsequent Nacos heartbeat re-registration.
func markGroup(r Registry) (Registry, string, inspectRegistration) {
	switch source := r.(type) {
	case *Consul:
		c := *source
		c.groupOwner = rand.Text()
		return &c, c.groupOwner, c.owner
	case *Nacos:
		n := *source
		n.groupOwner = rand.Text()
		return &n, n.groupOwner, n.owner
	default:
		return r, "", nil
	}
}

// RegisterGroup registers ready instances in order, rolling back successful
// registrations in reverse order on failure. Use unique IDs across the group.
// A heartbeat failure withdraws the whole group. Native Consul and Nacos
// clients also reconcile a lost registration reply by reading back a marker.
// Registration keys must remain exclusive: lookup and delete are not atomic.
func RegisterGroup(ctx context.Context, r Registry, instances []Instance) (*Registration, error) {
	if r == nil || len(instances) == 0 {
		return nil, ErrInvalid
	}
	group := slices.Clone(instances)
	seen := make(map[string]bool, len(group))
	for _, v := range group {
		if _, err := parseInstance(v); err != nil || seen[v.ID] {
			return nil, ErrInvalid
		}
		seen[v.ID] = true
	}
	r, marker, inspect := markGroup(r)
	withdraw := func(count int) error {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer stop()
		var err error
		for i := count - 1; i >= 0; i-- {
			if inspect != nil {
				owner, found, e := inspect(cleanup, group[i])
				if e != nil || !found || owner != marker {
					err = errors.Join(err, e)
					continue
				}
			}
			err = errors.Join(err, r.Deregister(cleanup, group[i]))
		}
		return err
	}
	for i, v := range group {
		if err := ctx.Err(); err != nil {
			return nil, errors.Join(err, withdraw(i))
		}
		if inspect != nil {
			_, found, err := inspect(ctx, v)
			if err != nil {
				return nil, errors.Join(err, withdraw(i))
			}
			if found {
				return nil, errors.Join(errors.New("discovery: registration key in use"), withdraw(i))
			}
		}
		if err := r.Register(ctx, v); err != nil {
			// Only include an unacknowledged instance when ownership
			// can be checked before removing it.
			count := i
			if inspect != nil {
				count++
			}
			return nil, errors.Join(err, withdraw(count))
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, withdraw(len(group)))
	}
	run, cancel := context.WithCancel(ctx)
	reg := &Registration{cancel: cancel, done: make(chan struct{})}
	results := make(chan error, len(group))
	for _, v := range group {
		go func() { results <- heartbeat(run, r, v) }()
	}
	go func() {
		defer close(reg.done)
		for range group {
			reg.err = errors.Join(reg.err, <-results)
			cancel()
		}
		reg.err = errors.Join(reg.err, withdraw(len(group)))
	}()
	return reg, nil
}
