package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"runtime"
	"slices"

	"github.com/hyperf/hyperf-go/src/queue"
)

// Fault is a projection of an operation failure without the original error,
// panic value, payload or request. Stack contains process-local return PCs.
type Fault struct {
	Meta             Meta
	Role, Kind, Type string
	Stack            []uintptr
}

var faultKinds = [...]string{"error", "timeout", "permanent", "panic"}

type faultReporter struct {
	report      func(context.Context, Fault)
	reportError func(context.Context, Fault, error)
	counts      [len(signalRoles)][len(faultKinds)]uint64
}

// NewReportingSignals adds exception counters to the existing signals.
// report is optional, invoked outside the lock and must support concurrency.
func NewReportingSignals(log *slog.Logger, report func(context.Context, Fault)) *Signals {
	return &Signals{log: log, faults: &faultReporter{report: report}}
}

// NewErrorReportingSignals is like NewReportingSignals but also passes the
// original returned error to report, or nil for a panic. The optional callback
// runs synchronously outside the metrics lock and must support concurrency.
// Errors can contain sensitive data. Only export explicitly sanitized details.
func NewErrorReportingSignals(log *slog.Logger, report func(context.Context, Fault, error)) *Signals {
	return &Signals{log: log, faults: &faultReporter{reportError: report}}
}

// Correlate derives a request-scoped logger without mutating the base logger.
func Correlate(ctx context.Context, log *slog.Logger) *slog.Logger {
	if log == nil {
		log = slog.Default()
	}
	m := Current(ctx)
	if !m.Valid() {
		return log
	}
	if m.RequestID != "" {
		log = log.With("request_id", m.RequestID)
	}
	if p := m.Traceparent; p != "" {
		log = log.With("trace_id", p[3:35], "span_id", p[36:52], "sampled", p[54] == '1')
	}
	return log
}

// Guard records a returned failure or escaping panic once at this boundary.
// It preserves the original result and panic, and ignores normal cancellation.
func (s *Signals) Guard(ctx context.Context, role string, run func() error) (err error) {
	if s == nil || s.faults == nil {
		return run()
	}
	defer func() {
		if v := recover(); v != nil {
			s.capture(ctx, role, v, true)
			panic(v)
		}
		if err != nil {
			s.capture(ctx, role, err, false)
		}
	}()
	return run()
}

func (s *Signals) capture(ctx context.Context, role string, cause any, panicked bool) {
	// Even broken custom error methods or observers must not mask a failure.
	defer func() { recover() }()
	k := 3
	var err error
	if !panicked {
		err = cause.(error)
		switch {
		case errors.Is(err, queue.ErrPermanent):
			k = 2
		case errors.Is(err, context.DeadlineExceeded):
			k = 1
		case errors.Is(err, context.Canceled):
			return
		default:
			k = 0
		}
	}
	i := slices.Index(signalRoles[:], role)
	if i < 0 {
		i = len(signalRoles) - 1
	}
	s.mu.Lock()
	s.faults.counts[i][k]++
	s.mu.Unlock()
	m := Current(ctx)
	if !m.Valid() {
		m = Meta{}
	}
	m.DeadlineMS = 0
	typ := reflect.TypeOf(cause)
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	f := Fault{Meta: m, Role: signalRoles[i], Kind: faultKinds[k], Type: typ.Name()}
	if s.faults.report != nil || s.faults.reportError != nil {
		pcs := make([]uintptr, 32)
		f.Stack = pcs[:runtime.Callers(3, pcs)]
		func() {
			defer func() { recover() }()
			if s.faults.reportError != nil {
				s.faults.reportError(ctx, f, err)
			} else {
				s.faults.report(ctx, f)
			}
		}()
	}
	if s.log != nil {
		Correlate(ctx, s.log).ErrorContext(ctx, "exception", "role", f.Role, "kind", f.Kind, "error_type", f.Type)
	}
}

// GuardJob belongs inside Recorder.JobHandler so faults use the consumer span.
func (s *Signals) GuardJob(h queue.Handler) queue.Handler {
	return func(ctx context.Context, m queue.Message) error {
		return s.Guard(ctx, "consumer", func() error { return h(ctx, m) })
	}
}

// PublishJob wraps an untraced message for JobHandler and measures publication.
// Use on initial submission. Retransmit the original encoded envelope for
// stores that compare bytes when deduplicating a message ID.
func (r *Recorder) PublishJob(ctx context.Context, p queue.Publisher, m queue.Message) error {
	if p == nil || m.Validate() != nil || m.Generation != 0 {
		return queue.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	child, end := r.Begin(ctx, "producer", m.Name)
	status := "error"
	defer func() { end(status) }()
	job, err := Job(child, m.ID, m.Name, m.Payload)
	if err != nil {
		return err
	}
	if err = p.Publish(child, job); err == nil {
		status = "ok"
	}
	return err
}
