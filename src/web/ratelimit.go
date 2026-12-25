package web

import (
	"container/list"
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hyperf/hyperf-go/src/governance"
)

// RateLimit returns a process-local token bucket middleware. Each authenticated
// subject can burst up to limit requests and refills at limit per period.
// Reusing the middleware across routes shares the budget. Create it once at
// startup and place it after Bearer and any required scope checks.
func RateLimit(limit int, period time.Duration, maxSubjects int) (Middleware, error) {
	// Bucket stores tokens in float64. A debit of one must be representable.
	if limit <= 0 || uint64(limit) > 1<<53 || period <= 0 || maxSubjects <= 0 {
		return nil, errors.New("web: invalid rate limit")
	}
	b := &subjectBuckets{
		limit: limit, period: period, capacity: maxSubjects,
		active: make(map[string]*list.Element),
	}
	return subjectMiddleware(b.admit), nil
}

// SharedRateLimit uses an authenticated subject and a shared admission function.
// A positive wait returns 429. Backend failures fail closed without exposing details.
func SharedRateLimit(admit func(context.Context, string) (time.Duration, error)) (Middleware, error) {
	if admit == nil {
		return nil, errors.New("web: missing admission function")
	}
	return subjectMiddleware(func(ctx context.Context, subject string) error {
		wait, err := admit(ctx, subject)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || wait < 0 {
			return retryAfter(503, time.Second)
		}
		if wait > 0 {
			return retryAfter(429, wait)
		}
		return nil
	}), nil
}

func subjectMiddleware(admit func(context.Context, string) error) Middleware {
	return func(next Handler) Handler {
		return func(r *http.Request) (Response, error) {
			ctx := r.Context()
			if err := ctx.Err(); err != nil {
				return Response{}, err
			}
			p, ok := ctx.Value(principalKey{}).(Principal)
			if !ok {
				return Response{}, challenge(401, "Bearer")
			}
			if err := admit(ctx, p.Subject); err != nil {
				return Response{}, err
			}
			return next(r)
		}
	}
}

type subjectBuckets struct {
	mu              sync.Mutex
	limit, capacity int
	period          time.Duration
	active          map[string]*list.Element
	order           list.List // oldest successful admission first
}

type subjectBucket struct {
	subject string
	bucket  *governance.Bucket
	expires time.Time
}

func (b *subjectBuckets) admit(ctx context.Context, subject string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	entry := b.active[subject]
	if entry == nil {
		if len(b.active) == b.capacity {
			// A full period since the last debit guarantees a full bucket.
			// Never reset a live budget to make room for another subject.
			oldest := b.order.Front()
			prior := oldest.Value.(*subjectBucket)
			if wait := time.Until(prior.expires); wait > 0 {
				return retryAfter(503, wait)
			}
			delete(b.active, prior.subject)
			b.order.Remove(oldest)
		}
		bucket, err := governance.NewBucket(float64(b.limit)/b.period.Seconds(), b.limit)
		if err != nil {
			return err
		}
		// Avoid retaining a large backing string from the authenticator.
		key := strings.Clone(subject)
		entry = b.order.PushBack(&subjectBucket{subject: key, bucket: bucket})
		b.active[key] = entry
	}
	state := entry.Value.(*subjectBucket)
	if !state.bucket.Allow() {
		// Conservative delay for one whole token, rounded up to nanoseconds.
		return retryAfter(429, (b.period-1)/time.Duration(b.limit)+1)
	}
	state.expires = time.Now().Add(b.period)
	b.order.MoveToBack(entry)
	return nil
}

func retryAfter(status int, wait time.Duration) error {
	seconds := 1 + (wait-1)/time.Second
	return WithErrorHeaders(&HTTPError{status, http.StatusText(status)}, http.Header{
		"Retry-After": {strconv.FormatInt(int64(seconds), 10)},
	})
}
