package telemetry

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
)

// Fixed slots keep cardinality bounded even for unknown or user-supplied roles.
var signalRoles = [...]string{
	"http", "server", "client", "attempt", "sql", "redis", "producer", "consumer", "config", "other",
}

var signalBounds = [...]struct {
	micros int64
	label  string
}{
	{1_000, "0.001"},
	{10_000, "0.01"},
	{100_000, "0.1"},
	{1_000_000, "1"},
}

type roleStats struct {
	count, failures, micros uint64
	buckets                 [len(signalBounds)]uint64
}

// Signals records per-role metrics and optionally logs completed operations.
// Each measurement includes one operation, not necessarily one user request.
type Signals struct {
	log    *slog.Logger
	faults *faultReporter
	mu     sync.Mutex
	stats  [len(signalRoles)]roleStats
}

// NewSignals borrows log for synchronous structured logging outside the metrics
// lock. A nil logger disables logs. The zero value also collects metrics.
func NewSignals(log *slog.Logger) *Signals { return &Signals{log: log} }

// Observe counts sampled and unsampled spans. Only the role allowlist, two
// outcomes, duration and validated correlation fields can reach the logger.
func (s *Signals) Observe(ctx context.Context, span CompletedSpan) {
	i := slices.Index(signalRoles[:], span.Role)
	if i < 0 {
		i = len(signalRoles) - 1
	}
	micros := max(span.Micros, 0)
	s.mu.Lock()
	stats := &s.stats[i]
	stats.count++
	if span.Outcome != "ok" {
		stats.failures++
	}
	stats.micros += uint64(micros)
	for j, bound := range signalBounds {
		if micros <= bound.micros {
			stats.buckets[j]++
		}
	}
	s.mu.Unlock()

	if s.log == nil {
		return
	}
	level, outcome := slog.LevelInfo, "ok"
	if span.Outcome != "ok" {
		level, outcome = slog.LevelError, "error"
	}
	var requestID, traceID, spanID, parentID string
	var sampled bool
	if requestPattern.MatchString(span.ID) {
		requestID = span.ID
	}
	if span.Trace != "" && (Meta{Traceparent: span.Trace}).Valid() {
		traceID, spanID = span.Trace[3:35], span.Trace[36:52]
		sampled = span.Trace[54] == '1'
		if span.Parent != "" && (Meta{Traceparent: span.Parent}).Valid() && span.Parent[3:35] == traceID {
			parentID = span.Parent[36:52]
		}
	}
	s.log.LogAttrs(ctx, level, "operation",
		slog.String("role", signalRoles[i]), slog.String("outcome", outcome),
		slog.Int64("duration_us", micros), slog.Bool("sampled", sampled),
		slog.String("request_id", requestID), slog.String("trace_id", traceID),
		slog.String("span_id", spanID), slog.String("parent_span_id", parentID))
}

// Prometheus returns a text exposition handler. Each scrape reads one consistent
// snapshot across all roles. No correlation IDs or operation names are labels.
func (s *Signals) Prometheus() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		if req.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(s.PrometheusText())
	})
}

// PrometheusText returns one consistent snapshot for buffered HTTP handlers.
func (s *Signals) PrometheusText() []byte {
	s.mu.Lock()
	snapshot := s.stats
	var faults [len(signalRoles)][len(faultKinds)]uint64
	if s.faults != nil {
		faults = s.faults.counts
	}
	s.mu.Unlock()

	var b bytes.Buffer
	fmt.Fprintln(&b, "# TYPE hf_operations_total counter")
	for i, role := range signalRoles {
		fmt.Fprintf(&b, "hf_operations_total{role=%q} %d\n", role, snapshot[i].count)
	}
	fmt.Fprintln(&b, "# TYPE hf_operation_errors_total counter")
	for i, role := range signalRoles {
		fmt.Fprintf(&b, "hf_operation_errors_total{role=%q} %d\n", role, snapshot[i].failures)
	}
	fmt.Fprintln(&b, "# TYPE hf_operation_duration_seconds histogram")
	for i, role := range signalRoles {
		v := snapshot[i]
		for j, bound := range signalBounds {
			fmt.Fprintf(&b, "hf_operation_duration_seconds_bucket{role=%q,le=%q} %d\n", role, bound.label, v.buckets[j])
		}
		fmt.Fprintf(&b, "hf_operation_duration_seconds_bucket{role=%q,le=\"+Inf\"} %d\n", role, v.count)
		fmt.Fprintf(&b, "hf_operation_duration_seconds_sum{role=%q} %d.%06d\n", role, v.micros/1e6, v.micros%1e6)
		fmt.Fprintf(&b, "hf_operation_duration_seconds_count{role=%q} %d\n", role, v.count)
	}
	if s.faults != nil {
		fmt.Fprintln(&b, "# TYPE hf_exceptions_total counter")
		for i, role := range signalRoles {
			for k, kind := range faultKinds {
				fmt.Fprintf(&b, "hf_exceptions_total{role=%q,kind=%q} %d\n", role, kind, faults[i][k])
			}
		}
	}
	return b.Bytes()
}
