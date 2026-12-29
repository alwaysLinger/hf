// Package governance provides process-local admission control and retry budgets.
package governance

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"
)

var ErrLimited = errors.New("governance: rate limited")
var ErrOpen = errors.New("governance: circuit open")

type Bucket struct {
	mu                  sync.Mutex
	previous            time.Time
	tokens, rate, burst float64
}

// NewBucket grants burst requests immediately and refills at rate per second.
func NewBucket(rate float64, burst int) (*Bucket, error) {
	if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) || burst < 1 {
		return nil, errors.New("governance: invalid bucket")
	}
	return &Bucket{previous: time.Now(), tokens: float64(burst), rate: rate, burst: float64(burst)}, nil
}
func (b *Bucket) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	b.tokens = min(b.burst, b.tokens+now.Sub(b.previous).Seconds()*b.rate)
	b.previous = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Breaker counts failed logical operations. It admits one probe
// after the cooldown and fences completions from a previous generation.
type Breaker struct {
	mu                  sync.Mutex
	threshold, failures int
	cooldown            time.Duration
	until               time.Time
	probe               bool
	epoch               uint64
	window              *failureWindow
}

func NewBreaker(threshold int, cooldown time.Duration) (*Breaker, error) {
	if threshold < 1 || cooldown <= 0 {
		return nil, errors.New("governance: invalid circuit")
	}
	return &Breaker{threshold: threshold, cooldown: cooldown}, nil
}

type failureWindow struct {
	width time.Duration
	times []time.Time
}

// NewWindowBreaker trips on threshold failed logical calls in (now-window, now].
// Intervening successes do not erase failures. A successful probe resets history.
func NewWindowBreaker(threshold int, window, cooldown time.Duration) (*Breaker, error) {
	if window <= 0 {
		return nil, errors.New("governance: invalid failure window")
	}
	b, err := NewBreaker(threshold, cooldown)
	if err != nil {
		return nil, err
	}
	b.window = &failureWindow{width: window}
	return b, nil
}

func (b *Breaker) begin() (uint64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.until.IsZero() {
		if b.probe || time.Now().Before(b.until) {
			return 0, ErrOpen
		}
		b.probe = true
	}
	return b.epoch, nil
}
func (b *Breaker) end(epoch uint64, failed, ignored bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if epoch != b.epoch {
		return
	}
	probe := b.probe
	b.probe = false
	if ignored {
		return
	}
	if !failed {
		if b.window != nil && !probe {
			return
		}
		b.failures = 0
		b.until = time.Time{}
		if probe {
			b.epoch++
		}
		return
	}
	now := time.Now()
	if w := b.window; w != nil {
		cutoff := now.Add(-w.width)
		for len(w.times) > 0 && !w.times[0].After(cutoff) {
			w.times = w.times[1:]
		}
		w.times = append(w.times, now)
		b.failures = len(w.times)
	} else {
		b.failures++
	}
	if probe || b.failures >= b.threshold {
		if b.window != nil {
			b.window.times = nil
		}
		b.epoch++
		b.until = now.Add(b.cooldown)
	}
}

type Policy struct {
	Attempts      int           // Total, including first. Zero means one.
	Backoff       time.Duration // Fixed, cancellation-aware, within the parent deadline.
	Bucket        *Bucket       // Applied to every actual attempt.
	Breaker       *Breaker
	CountsFailure func(error) bool // Optional circuit classification, independent of retries.
}

// Do does not retry a write unless the caller explicitly declares it idempotent.
// transient should classify only failures of the remote dependency.
func (p Policy) Do(ctx context.Context, idempotent bool, transient func(error) bool, fn func(context.Context, int) error) (err error) {
	return p.DoWithBackoff(ctx, idempotent, transient, nil, fn)
}

// ExponentialBackoff returns a capped delay. Retry one waits initial.
// Saturate before multiplication so large durations cannot wrap.
func ExponentialBackoff(initial, maximum time.Duration) (func(int) time.Duration, error) {
	if initial <= 0 || maximum < initial {
		return nil, errors.New("governance: invalid backoff bounds")
	}
	return func(retry int) time.Duration {
		delay := initial
		for i := 1; i < retry; i++ {
			if delay >= maximum-delay {
				return maximum
			}
			delay *= 2
		}
		return delay
	}, nil
}

// A caller can report a local admission failure without indicating that
// the downstream recovered. An explicit failure classification wins.
type circuitNeutral interface {
	error
	CircuitNeutral() bool
}

// DoWithBackoff calls backoff only between retryable, idempotent attempts.
// A nil function uses Policy.Backoff. Returning a negative delay stops retries.
func (p Policy) DoWithBackoff(ctx context.Context, idempotent bool, transient func(error) bool, backoff func(int) time.Duration, fn func(context.Context, int) error) (err error) {
	if fn == nil || transient == nil || p.Backoff < 0 || p.Attempts < 0 || p.Attempts > 100 {
		return errors.New("governance: invalid policy")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	attempts := max(p.Attempts, 1)
	if !idempotent {
		attempts = 1
	}
	var failed, ignored bool
	if p.Breaker != nil {
		epoch, e := p.Breaker.begin()
		if e != nil {
			return e
		}
		ignored = true
		defer func() { p.Breaker.end(epoch, failed, ignored) }()
	}
	for i := 1; i <= attempts; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p.Bucket != nil && !p.Bucket.Allow() {
			return ErrLimited
		}
		err = fn(ctx, i)
		if ctx.Err() != nil {
			// A caller cancel is neutral. Expiring during the call counts once
			// for the breaker, without granting another retry.
			failed = errors.Is(ctx.Err(), context.DeadlineExceeded)
			ignored = !failed
			return ctx.Err()
		}
		retry := err != nil && transient(err)
		failed = retry
		if err != nil && p.CountsFailure != nil {
			failed = p.CountsFailure(err)
		}
		// An empty pool did not reach a dependency. Preserve the circuit
		// state and release any half-open probe for a real attempt.
		neutral, ok := errors.AsType[circuitNeutral](err)
		ignored = !failed && ok && neutral.CircuitNeutral()
		if !retry || i == attempts {
			return err
		}
		delay := p.Backoff
		if backoff != nil {
			delay = backoff(i)
		}
		if delay < 0 {
			return err
		}
		// A retry supersedes this result. Cancellation during backoff
		// or a local quota rejection must not trip the service breaker.
		ignored = true
		if delay > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
	}
	return err
}
