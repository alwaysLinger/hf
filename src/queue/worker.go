package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/huangdijia/hyperf-go/src/invocation"
)

// Registry is safe for concurrent access. Registration never overwrites a job.
type Registry struct {
	mu   sync.RWMutex
	jobs map[string]Handler
}

func (r *Registry) Handle(name string, fn Handler) error {
	if r == nil || !validKey(name) || fn == nil {
		return errors.New("queue: require registry, name and handler")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.jobs == nil {
		r.jobs = make(map[string]Handler)
	}
	if _, ok := r.jobs[name]; ok {
		return fmt.Errorf("queue: duplicate job %q", name)
	}
	r.jobs[name] = fn
	return nil
}

// Register decodes the payload afresh on every attempt. The ID is stable across retries.
func Register[T any](r *Registry, name string, fn func(context.Context, string, T) error) error {
	if fn == nil {
		return errors.New("queue: nil typed handler")
	}
	return r.Handle(name, func(ctx context.Context, m Message) error {
		var input T
		if err := json.Unmarshal(m.Payload, &input); err != nil {
			return Permanent(err)
		}
		return fn(ctx, m.ID, input)
	})
}

var ErrPermanent = errors.New("queue: permanent failure")

func Permanent(err error) error { return errors.Join(ErrPermanent, err) }

type Failure struct {
	Message  Message
	Attempts int
	Cause    error
}
type Policy struct {
	Attempts int           // Total attempts per delivery. Zero selects one.
	Timeout  time.Duration // Per attempt, cooperative.
	Backoff  time.Duration // Fixed interval; zero means retry immediately.
	// Returning nil confirms durable storage of a terminal failure.
	// With no sink the driver leaves the message unacknowledged.
	DeadLetter func(context.Context, Failure) error
}

type Worker struct {
	registry *Registry
	policy   Policy
}

func NewWorker(r *Registry, p Policy) (*Worker, error) {
	if r == nil || p.Attempts < 0 || p.Timeout < 0 || p.Backoff < 0 {
		return nil, errors.New("queue: invalid worker policy")
	}
	if p.Attempts == 0 {
		p.Attempts = 1
	}
	return &Worker{r, p}, nil
}

func invoke(ctx context.Context, h Handler, m Message) (err error, permanent bool) {
	ctx, scope := invocation.Begin(ctx, invocation.Job, m.Name)
	defer func() {
		// Cleanup must never replay an acknowledged side effect or change a
		// transient failure into a permanent one.
		if cleanup := scope.Close(); cleanup != nil {
			if err != nil {
				err = errors.Join(err, cleanup)
			} else {
				log.Print("queue: job scope cleanup failed after success")
			}
		}
	}()
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("queue: handler panic: %v", v)
		}
	}()
	m.Payload = bytes.Clone(m.Payload)
	err = h(ctx, m)
	return err, errors.Is(err, ErrPermanent)
}
func (w *Worker) Handle(ctx context.Context, m Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := m.Validate(); err != nil {
		return err
	}
	w.registry.mu.RLock()
	h := w.registry.jobs[m.Name]
	w.registry.mu.RUnlock()
	f := Failure{Message: m}
	if h == nil {
		f.Cause = Permanent(fmt.Errorf("unknown job %q", m.Name))
	}
	for h != nil && f.Attempts < w.policy.Attempts {
		if err := ctx.Err(); err != nil {
			return err
		}
		f.Attempts++
		attempt := ctx
		var cancel context.CancelFunc
		if w.policy.Timeout > 0 {
			attempt, cancel = context.WithTimeout(ctx, w.policy.Timeout)
		}
		var permanent bool
		f.Cause, permanent = invoke(attempt, h, m)
		if cancel != nil {
			cancel()
		}
		// An explicit successful return wins over a deadline racing with a commit.
		if f.Cause == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if permanent || f.Attempts == w.policy.Attempts {
			break
		}
		if w.policy.Backoff > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(w.policy.Backoff):
			}
		}
	}
	if w.policy.DeadLetter == nil {
		return f.Cause
	}
	if err := w.park(ctx, f); err != nil {
		return errors.Join(f.Cause, fmt.Errorf("dead letter: %w", err))
	}
	return nil
}

func (w *Worker) park(ctx context.Context, f Failure) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("queue: dead letter panic: %v", v)
		}
	}()
	return w.policy.DeadLetter(ctx, f)
}

// Run borrows a driver. Its owner closes it after all operations return.
func (w *Worker) Run(ctx context.Context, d Driver) error {
	if d == nil {
		return errors.New("queue: nil driver")
	}
	return d.Consume(ctx, w.Handle)
}
