package discovery

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/hyperf/hf/internal/errutil"
)

// Registration owns one or more registered instances. Use one unique ID per running
// instance and wait for Close before reusing it.
type Registration struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

// RegisterScoped registers synchronously after the listener is ready. It
// requires only write access. Use VerifyOwnership.RegisterScoped to reconcile
// lost replies. Cancellation, heartbeat failure or Close starts cleanup.
func RegisterScoped(ctx context.Context, r Registry, v Instance) (*Registration, error) {
	// Preserve custom registries' own validation of single instances.
	return AcknowledgedOnly.register(ctx, r, []Instance{v})
}

// Done closes after deregistration finishes. Call Close to read the result.
func (r *Registration) Done() <-chan struct{} { return r.done }

// Close withdraws the instances and waits for cleanup. Concurrent callers
// observe the same heartbeat and deregistration errors. Cancellation of the
// parent is a normal shutdown. A heartbeat error joined with cancellation
// is still reported when it contains another failure.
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
				if errutil.Only(err, ctx.Err()) {
					return nil
				}
				return err
			}
		}
	}
}

const groupOwnerKey = "hf_group_owner"

// RegistrationPolicy selects which registrations can be withdrawn.
type RegistrationPolicy uint8

const (
	// AcknowledgedOnly withdraws successful writes without directory reads.
	// After a lost reply check the directory before reusing the key.
	AcknowledgedOnly RegistrationPolicy = iota
	// VerifyOwnership checks for occupied keys and reads a private marker
	// before every withdrawal, including after a failed registration attempt.
	// Keys must remain exclusive. Lookup and deletion are not atomic.
	VerifyOwnership
)

// OwnershipRegistry supports VerifyOwnership. Register and any heartbeat
// re-registration must store RegistrationMarker(ctx) on the instance.
// Wrappers should forward the context and the underlying registry's lookup.
type OwnershipRegistry interface {
	Registry
	// RegistrationOwner returns the marker and whether the key exists,
	// including disabled or unhealthy entries. An incomplete view is an error.
	RegistrationOwner(context.Context, Instance) (marker string, found bool, err error)
}

type registrationMarkerKey struct{}

// RegistrationMarker returns the marker to store on a verified registration,
// or the empty string for an ordinary registration.
func RegistrationMarker(ctx context.Context) string {
	marker, _ := ctx.Value(registrationMarkerKey{}).(string)
	return marker
}

// RegisterScoped applies the policy to a single ready instance.
func (p RegistrationPolicy) RegisterScoped(ctx context.Context, r Registry, v Instance) (*Registration, error) {
	return p.RegisterGroup(ctx, r, []Instance{v})
}

// RegisterGroup retains the original defaults. Native Consul and Nacos clients
// use VerifyOwnership. Other registries, including wrappers, use AcknowledgedOnly.
func RegisterGroup(ctx context.Context, r Registry, instances []Instance) (*Registration, error) {
	switch r.(type) {
	case *Consul, *Nacos:
		return VerifyOwnership.RegisterGroup(ctx, r, instances)
	default:
		return AcknowledgedOnly.RegisterGroup(ctx, r, instances)
	}
}

// RegisterGroup registers ready instances in order and rolls back in reverse
// order on failure. A heartbeat failure withdraws the whole group.
func (p RegistrationPolicy) RegisterGroup(ctx context.Context, r Registry, instances []Instance) (*Registration, error) {
	if len(instances) == 0 {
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
	return p.register(ctx, r, group)
}

func (p RegistrationPolicy) register(ctx context.Context, r Registry, group []Instance) (*Registration, error) {
	if r == nil {
		return nil, ErrInvalid
	}
	scope := registrationScope{Registry: r}
	switch p {
	case AcknowledgedOnly:
		if RegistrationMarker(ctx) != "" {
			ctx = context.WithValue(ctx, registrationMarkerKey{}, "")
		}
	case VerifyOwnership:
		owned, ok := r.(OwnershipRegistry)
		if !ok {
			return nil, fmt.Errorf("%w: VerifyOwnership requires an OwnershipRegistry", ErrInvalid)
		}
		scope.marker = rand.Text()
		scope.inspect = owned.RegistrationOwner
		ctx = context.WithValue(ctx, registrationMarkerKey{}, scope.marker)
	default:
		return nil, ErrInvalid
	}
	withdraw := func(count int) error {
		return scope.withdraw(context.WithoutCancel(ctx), group[:count])
	}
	rollback := func(err error, count int) (*Registration, error) {
		if count == 0 {
			return nil, err
		}
		return nil, errors.Join(err, withdraw(count))
	}
	for i, v := range group {
		if err := ctx.Err(); err != nil {
			return rollback(err, i)
		}
		if scope.inspect != nil {
			_, found, err := scope.inspect(ctx, v)
			if err != nil {
				return rollback(err, i)
			}
			if found {
				return rollback(errors.New("discovery: registration key in use"), i)
			}
			if err := ctx.Err(); err != nil {
				return rollback(err, i)
			}
		}
		if err := r.Register(ctx, v); err != nil {
			// The in-flight write may already be visible. Include it only
			// when we can verify ownership before deleting it.
			if scope.inspect != nil {
				return rollback(err, i+1)
			}
			return rollback(err, i)
		}
	}
	if err := ctx.Err(); err != nil {
		return rollback(err, len(group))
	}
	run, cancel := context.WithCancel(ctx)
	reg := &Registration{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(reg.done)
		err := heartbeats(run, cancel, r, group)
		cancel()
		reg.err = errors.Join(err, withdraw(len(group)))
	}()
	return reg, nil
}

func heartbeats(ctx context.Context, cancel context.CancelFunc, r Registry, group []Instance) error {
	if len(group) == 1 {
		return heartbeat(ctx, r, group[0])
	}
	results := make(chan error, len(group))
	for _, v := range group {
		go func() { results <- heartbeat(ctx, r, v) }()
	}
	var err error
	for range group {
		err = errors.Join(err, <-results)
		cancel()
	}
	return err
}

type registrationScope struct {
	Registry
	marker  string
	inspect func(context.Context, Instance) (string, bool, error)
}

func (s registrationScope) remove(ctx context.Context, v Instance) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.inspect != nil {
		owner, found, err := s.inspect(ctx, v)
		if err != nil || !found || owner != s.marker {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return s.Deregister(ctx, v)
}

func (s registrationScope) withdraw(ctx context.Context, group []Instance) error {
	cleanup, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	var pending []Instance
	var result error
	for _, v := range slices.Backward(group) {
		if err := s.remove(cleanup, v); err != nil {
			result = errors.Join(result, err)
			if s.inspect != nil {
				pending = append(pending, v)
			}
		}
	}
	if len(pending) > 0 {
		slices.Reverse(pending)
		return &RegistrationCleanupError{result, s, pending}
	}
	return result
}

// RegistrationCleanupError reports incomplete verified cleanup. Use errors.As
// on a registration or Close error to recover it and retry after restoring access.
type RegistrationCleanupError struct {
	cause   error
	scope   registrationScope
	pending []Instance
}

func (e *RegistrationCleanupError) Error() string {
	return fmt.Sprintf("discovery: verified cleanup incomplete, call Retry after restoring access: %v", e.cause)
}
func (e *RegistrationCleanupError) Unwrap() error { return e.cause }

// Retry checks the original marker again for each unresolved instance. It
// honors ctx and uses at most three seconds. Do not retry concurrently.
func (e *RegistrationCleanupError) Retry(ctx context.Context) error {
	if e.scope.inspect == nil {
		return ErrInvalid
	}
	return e.scope.withdraw(context.WithValue(ctx, registrationMarkerKey{}, e.scope.marker), e.pending)
}
