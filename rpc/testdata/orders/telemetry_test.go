package orders

import (
	"context"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hyperf/hf/telemetry"
)

type operation struct {
	method, nodes string
	failed        bool
}

type account struct {
	mu   sync.Mutex
	want map[string]operation
	seen map[string][]telemetry.Span
}

func (a *account) start() *telemetry.Recorder {
	a.want = make(map[string]operation)
	a.seen = make(map[string][]telemetry.Span)
	return telemetry.NewRecorder(func(_ context.Context, s telemetry.CompletedSpan) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.seen[s.ID] = append(a.seen[s.ID], s.Span)
	})
}

func (a *account) expect(id, method, nodes string, failed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.want[id] = operation{method, nodes, failed}
}

func (a *account) verify(t *testing.T, caller int, r *telemetry.Recorder) {
	t.Helper()
	stats := r.Snapshot()
	stored := make(map[string][]telemetry.Span)
	for _, s := range stats.Spans {
		stored[s.ID] = append(stored[s.ID], s)
	}
	if len(a.seen) != len(a.want) {
		t.Fatalf("unexpected logical calls: %d, want %d", len(a.seen), len(a.want))
	}
	var calls, failures uint64
	for id, w := range a.want {
		spans := a.seen[id]
		if len(spans) != 1+len(w.nodes) {
			t.Fatalf("%s: got %v, want one call and %d attempts", id, spans, len(w.nodes))
		}
		// With sampling disabled observers and counters still see the calls,
		// while the recorder's bounded span history does not.
		if id == "unsampled" {
			if len(stored[id]) != 0 {
				t.Fatal("retained an unsampled trace")
			}
		} else if !slices.Equal(stored[id], spans) {
			t.Fatalf("stored spans for %s: %v", id, stored[id])
		}
		logical := spans[len(w.nodes)]
		if logical.Role != "client" || logical.Trace == "" {
			t.Fatalf("missing logical call %s: %+v", id, logical)
		}
		for n, s := range spans {
			failed := w.failed
			if n < len(w.nodes) {
				if s.Role != "attempt" || s.Parent != logical.Trace || s.Trace == s.Parent || (n > 0 && s.Trace == spans[n-1].Trace) {
					t.Fatalf("%s: invalid attempt hierarchy %+v", id, spans)
				}
				failed = w.nodes[n] == 'A' && (w.failed || len(w.nodes) == 2)
			}
			outcome := "ok"
			if failed {
				outcome = "error"
				failures++
			}
			if s.Method != w.method || s.Outcome != outcome {
				t.Fatalf("%s: %+v want %s %s", id, s, w.method, outcome)
			}
			calls++
		}
	}
	if stats.Calls != calls || stats.Errors != failures {
		t.Fatalf("recorder got %d/%d want %d/%d", stats.Calls, stats.Errors, calls, failures)
	}
	rec := httptest.NewRecorder()
	r.Prometheus().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	raw := rec.Body.String()
	for _, row := range []string{fmt.Sprintf("hf_span_errors_total %d\n", failures), fmt.Sprintf("hf_span_duration_seconds_count %d\n", calls)} {
		if !strings.Contains(raw, row) {
			t.Fatalf("missing %q in %s", row, raw)
		}
	}
	// Match the entire set of labelled samples, including the values.
	buckets := make(map[string]bool)
	for i, le := range []string{"0.001", "0.01", "0.1", "1", "+Inf"} {
		buckets[fmt.Sprintf("hf_span_duration_seconds_bucket{le=%q} %d", le, stats.Buckets[i])] = true
	}
	for _, line := range strings.Split(raw, "\n") {
		if !strings.Contains(line, "{") {
			continue
		}
		if !buckets[line] {
			t.Fatalf("unexpected metric labels or value: %s", line)
		}
		delete(buckets, line)
	}
	if len(buckets) > 0 {
		t.Fatalf("missing samples: %v", buckets)
	}
	for _, secret := range []string{"18446744073709551615", "127.0.0.1", "Bearer", "buyer-a", "buyer-b", "other", "traceparent", "request_id", "/pricing/"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("sensitive metric: %s", secret)
		}
	}
	for id := range a.want {
		if strings.Contains(raw, id) {
			t.Fatalf("request ID leaked: %s", id)
		}
	}
	t.Logf("caller=%d logical=%d attempts=%d errors(including attempts)=%d stored=%d", caller, len(a.want), calls-uint64(len(a.want)), failures, len(stats.Spans))
}
