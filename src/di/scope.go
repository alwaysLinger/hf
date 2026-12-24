package di

import (
	"context"
	"errors"
	"sync"
)

var (
	errScopeExited = errors.New("di: scoped constructor exited")
	ErrNoScope     = errors.New("di: no active scope")
	ErrScopeClosed = errors.New("di: scope closed")
	ErrScopeCycle  = errors.New("di: cyclic scoped dependency")
)

// Scoped is a shared factory, not an instance of T. Its address identifies
// one service even if two factories return the same Go type.
type Scoped[T any] struct {
	factory func(context.Context) (T, func() error, error)
}

// NewScoped returns a factory whose first result (including failure) is
// memoized per scope. Use the supplied context for nested calls to Get.
func NewScoped[T any](factory func(context.Context) (T, func() error, error)) *Scoped[T] {
	return &Scoped[T]{factory: factory}
}

type scopeKey struct{}
type frame struct {
	scope    *Scope
	building *slot
}

type slot struct {
	done  chan struct{}
	value any
	err   error
	// Count outstanding dependencies, including parallel lookups from one
	// factory. A nil map means the constructor has already returned.
	waiting map[*slot]int
}

// Scope owns request-local services. Do not copy it or retain a service
// beyond its scope. Only the caller of WithScope owns Close.
type Scope struct {
	mu       sync.Mutex
	slots    map[any]*slot
	release  []func() error
	starting sync.WaitGroup
	closed   bool
	cancel   context.CancelFunc
	once     sync.Once
	err      error
}

// WithScope starts an independent child scope even if parent has one.
// The owner must call Close after all service users have drained.
func WithScope(parent context.Context) (context.Context, *Scope) {
	ctx, cancel := context.WithCancel(parent)
	s := &Scope{cancel: cancel}
	return context.WithValue(ctx, scopeKey{}, frame{scope: s}), s
}

// reaches runs with the scope mutex held. Checking the wait graph rather
// than just a stack also detects A and B starting on different goroutines
// and then requesting one another.
func (v *slot) reaches(target *slot, seen map[*slot]bool) bool {
	if v == target {
		return true
	}
	if seen[v] {
		return false
	}
	seen[v] = true
	for child := range v.waiting {
		if child.reaches(target, seen) {
			return true
		}
	}
	return false
}

// Get shares the result across concurrent callers. The first caller supplies
// the constructor's context. Canceling a waiter only interrupts that waiter.
func (f *Scoped[T]) Get(ctx context.Context) (T, error) {
	var zero T
	if ctx == nil {
		return zero, ErrNoScope
	}
	current, _ := ctx.Value(scopeKey{}).(frame)
	s, parent := current.scope, current.building
	if s == nil {
		return zero, ErrNoScope
	}
	if f == nil || f.factory == nil {
		return zero, errors.New("di: missing scoped factory")
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return zero, ErrScopeClosed
	}
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return zero, err
	}
	v, exists := s.slots[f]
	if !exists {
		if s.slots == nil {
			s.slots = make(map[any]*slot)
		}
		v = &slot{done: make(chan struct{}), waiting: make(map[*slot]int)}
		s.slots[f] = v
		s.starting.Add(1)
	}
	if parent != nil && parent.waiting != nil && v.waiting != nil {
		if v.reaches(parent, map[*slot]bool{}) {
			s.mu.Unlock()
			return zero, ErrScopeCycle
		}
		parent.waiting[v]++
		defer func() {
			s.mu.Lock()
			if parent.waiting[v] <= 1 {
				delete(parent.waiting, v)
			} else {
				parent.waiting[v]--
			}
			s.mu.Unlock()
		}()
	}
	s.mu.Unlock()

	if !exists {
		f.start(context.WithValue(ctx, scopeKey{}, frame{s, v}), s, v)
	} else {
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-v.done:
		}
	}
	if v.err != nil {
		return zero, v.err
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	return v.value.(T), nil
}

func (f *Scoped[T]) start(ctx context.Context, s *Scope, v *slot) {
	defer s.starting.Done()
	// Ensure waiters are released even if a constructor calls Goexit.
	v.err = errScopeExited
	defer func() {
		s.mu.Lock()
		v.waiting = nil
		close(v.done)
		s.mu.Unlock()
	}()
	value, cleanup, err := acquire("scoped", func() (T, func() error, error) { return f.factory(ctx) })
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		if cleanup != nil {
			err = errors.Join(err, runCleanup(cleanup))
		}
		v.err = err
		return
	}
	if cleanup != nil {
		s.mu.Lock()
		s.release = append(s.release, cleanup)
		s.mu.Unlock()
	}
	v.value, v.err = value, nil
}

// Close cancels the scope, waits for constructors and releases successfully
// acquired services in reverse order. Concurrent calls share the result.
// Constructors and cleanup functions must not close their own scope.
func (s *Scope) Close() error {
	s.once.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		if s.cancel != nil {
			s.cancel()
		}
		s.starting.Wait()
		for i := len(s.release) - 1; i >= 0; i-- {
			s.err = errors.Join(s.err, runCleanup(s.release[i]))
		}
		s.release, s.slots = nil, nil
	})
	return s.err
}
