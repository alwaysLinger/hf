package web

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"github.com/hyperf/hf/telemetry"
)

// Each HTTP invocation owns its observers. Keep the middleware's trace
// context, but let the server resolve the exception exactly once before
// deciding whether a returned error is a business rejection.
type requestReports struct {
	mu       sync.Mutex
	entries  []*requestReport
	finished bool
}

type requestReport struct {
	ctx      context.Context
	signals  *telemetry.Signals
	panicked bool
}

func (rr *requestReports) add(ctx context.Context, signals *telemetry.Signals) *requestReport {
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if rr.finished {
		return nil
	}
	for _, e := range rr.entries {
		if e.signals == signals {
			return nil // The same boundary already guards this request.
		}
	}
	e := &requestReport{ctx: ctx, signals: signals}
	rr.entries = append(rr.entries, e)
	return e
}

// A timeout middleware can return while its child is still running.
// Only a panic that precedes finalization owns the report for this sink.
func (rr *requestReports) reportPanic(e *requestReport) {
	p := recover()
	if p == nil {
		return
	}
	rr.mu.Lock()
	if rr.finished {
		rr.mu.Unlock()
		panic(p)
	}
	e.panicked = true
	rr.mu.Unlock()
	e.signals.Guard(e.ctx, "http", func() error { panic(p) })
}

func (rr *requestReports) finish(status int, err error) {
	rr.mu.Lock()
	rr.finished = true
	entries := rr.entries
	rr.entries = nil
	rr.mu.Unlock()
	for _, e := range entries {
		if !e.panicked {
			e.signals.Guard(e.ctx, "http", func() error { return httpFault(status, err) })
		}
	}
}

func httpFault(status int, err error) error {
	if status < 500 {
		if err == nil {
			return nil
		}
		// The exception chain already produced a response. A broken Is
		// or Unwrap method must not abort the write or lifecycle events.
		defer func() { recover() }()
		if errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return nil
	}
	if err == nil {
		return errors.New("web: HTTP server failure")
	}
	return err
}

// ReportFailures reports escaping panics, deadlines and server failures.
// In an App, the exception chain determines the final response status.
// A business error mapped to 4xx does not trigger an exception report.
// Install inside tracing and outside application handlers. Parsing precedes
// middleware, and response write failures are visible at Terminated.
func ReportFailures(signals *telemetry.Signals) Middleware {
	return func(next Handler) Handler {
		if signals == nil {
			return next
		}
		return func(r *http.Request) (response Response, err error) {
			ctx := r.Context()
			if state, ok := ctx.Value(requestKey{}).(*requestState); ok {
				if entry := state.reports.add(ctx, signals); entry != nil {
					defer state.reports.reportPanic(entry)
				}
				return next(r)
			}
			signals.Guard(ctx, "http", func() error {
				response, err = next(r)
				// Standalone middleware has no App exception chain to consult.
				status := response.Status
				if err != nil {
					status = 500
					var he *HTTPError
					if errors.As(err, &he) && he != nil && he.Status >= 400 && he.Status <= 599 {
						status = he.Status
					}
				}
				return httpFault(status, err)
			})
			return response, err
		}
	}
}
