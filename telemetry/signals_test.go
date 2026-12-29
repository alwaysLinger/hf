package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func scrapeSignals(s *Signals, method string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.Prometheus().ServeHTTP(w, httptest.NewRequest(method, "/metrics", nil))
	return w
}

func TestSignalsCorrelation(t *testing.T) {
	var out bytes.Buffer
	signals := NewSignals(slog.New(slog.NewJSONHandler(&out, nil)))
	const traceID = "11111111111111111111111111111111"
	const spanID = "2222222222222222"
	const parentID = "3333333333333333"
	c := CompletedSpan{Span: Span{
		Role: "sql", Method: "SELECT private FROM secret", ID: "req-14",
		Trace:  "00-" + traceID + "-" + spanID + "-00",
		Parent: "00-" + traceID + "-" + parentID + "-00", Micros: 1234, Outcome: "ok",
	}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	signals.Observe(ctx, c)
	c.Trace = "00-" + traceID + "-" + spanID + "-01"
	c.Parent = strings.Replace(c.Parent, traceID, strings.Repeat("4", 32), 1)
	c.Outcome = "private error"
	signals.Observe(ctx, c)
	c.Role, c.ID, c.Trace, c.Parent = "private", "private\n", "private", "private"
	c.Micros = -1
	signals.Observe(ctx, c)
	if strings.Contains(out.String(), "private") || strings.Contains(out.String(), "secret") {
		t.Fatal("untrusted field leaked into log")
	}
	records := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(records) != 3 {
		t.Fatal(records)
	}
	for i, want := range []map[string]any{
		{"msg": "operation", "role": "sql", "level": "INFO", "outcome": "ok", "sampled": false,
			"request_id": "req-14", "trace_id": traceID, "span_id": spanID, "parent_span_id": parentID, "duration_us": float64(1234)},
		{"level": "ERROR", "outcome": "error", "sampled": true, "parent_span_id": ""},
		{"role": "other", "request_id": "", "trace_id": "", "span_id": "", "parent_span_id": "", "sampled": false, "duration_us": float64(0)},
	} {
		var got map[string]any
		if err := json.Unmarshal([]byte(records[i]), &got); err != nil {
			t.Fatal(err)
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("log %d: %s = %v, want %v", i, k, got[k], v)
			}
		}
	}
	t.Log("JSON correlation retained on cancellation; invalid IDs, cross-trace parent and raw operation data suppressed")
}

func TestSignalsPrometheus(t *testing.T) {
	s := NewSignals(nil)
	for _, us := range []int64{1000, 1001, 10000, 100000, 1000000, 1000001} {
		s.Observe(t.Context(), CompletedSpan{Span: Span{Role: "http", Outcome: "ok", Micros: us}})
	}
	for i := range 256 {
		s.Observe(t.Context(), CompletedSpan{Span: Span{
			Role: fmt.Sprintf("private-%d", i), Method: "/private", Outcome: "private", ID: "private",
			Trace: "00-11111111111111111111111111111111-2222222222222222-00",
		}})
	}
	w := scrapeSignals(s, "GET")
	text := w.Body.String()
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Type"), "version=0.0.4") ||
		strings.Contains(text, "private") || strings.Count(text, "# TYPE ") != 3 || strings.Count(text, "\n") != 93 {
		t.Fatal("expected three metric families and 90 series at fixed cardinality")
	}
	for _, line := range []string{
		`hf_operations_total{role="http"} 6`, `hf_operation_errors_total{role="http"} 0`,
		`hf_operation_duration_seconds_bucket{role="http",le="0.001"} 1`,
		`hf_operation_duration_seconds_bucket{role="http",le="0.01"} 3`,
		`hf_operation_duration_seconds_bucket{role="http",le="0.1"} 4`,
		`hf_operation_duration_seconds_bucket{role="http",le="1"} 5`,
		`hf_operation_duration_seconds_bucket{role="http",le="+Inf"} 6`,
		`hf_operation_duration_seconds_count{role="http"} 6`,
		`hf_operation_duration_seconds_sum{role="http"} 2.112002`,
		`hf_operation_errors_total{role="other"} 256`,
		`hf_operations_total{role="redis"} 0`,
	} {
		if !strings.Contains(text, line+"\n") {
			t.Error("missing", line)
		}
	}
	if h := scrapeSignals(s, "HEAD"); h.Code != 200 || h.Body.Len() != 0 {
		t.Fatal("HEAD should return only headers")
	}
	if p := scrapeSignals(s, "POST"); p.Code != 405 || p.Header().Get("Allow") != "GET, HEAD" {
		t.Fatal("unexpected POST result")
	}
	t.Log("10 roles, 90 series, 5 cumulative buckets; 256 unsampled unknown roles aggregated into other")
}

func TestSignalsConcurrent(t *testing.T) {
	var s Signals
	var writers sync.WaitGroup
	for range 8 {
		writers.Go(func() {
			for range 100 {
				s.Observe(t.Context(), CompletedSpan{Span: Span{Role: "redis", Outcome: "error"}})
			}
		})
	}
	for range 20 {
		var calls, failed, inf, count string
		for _, line := range strings.Split(scrapeSignals(&s, "GET").Body.String(), "\n") {
			name, value, _ := strings.Cut(line, " ")
			switch name {
			case `hf_operations_total{role="redis"}`:
				calls = value
			case `hf_operation_errors_total{role="redis"}`:
				failed = value
			case `hf_operation_duration_seconds_bucket{role="redis",le="+Inf"}`:
				inf = value
			case `hf_operation_duration_seconds_count{role="redis"}`:
				count = value
			}
		}
		if calls == "" || calls != failed || calls != inf || calls != count {
			t.Error("inconsistent scrape", calls, failed, inf, count)
		}
	}
	writers.Wait()
	if !strings.Contains(scrapeSignals(&s, "GET").Body.String(), "hf_operations_total{role=\"redis\"} 800\n") {
		t.Error("lost observations")
	}
}

func TestSignalsRecorder(t *testing.T) {
	var logs bytes.Buffer
	signals := NewSignals(slog.New(slog.NewJSONHandler(&logs, nil)))
	rec := NewRecorder(signals.Observe)
	root := With(t.Context(), Meta{
		RequestID:   "opaque-14",
		Traceparent: "00-11111111111111111111111111111111-2222222222222222-00",
	})
	ctx, finish := rec.Begin(root, "http", "private url")
	_, done := rec.Begin(ctx, "redis", "private key")
	done("error")
	finish("ok")
	if len(rec.Snapshot().Spans) != 0 || strings.Contains(logs.String(), "private") {
		t.Fatal("unsampled trace or operation retained")
	}
	var child, parent struct {
		SpanID   string `json:"span_id"`
		ParentID string `json:"parent_span_id"`
	}
	d := json.NewDecoder(&logs)
	if err := d.Decode(&child); err != nil {
		t.Fatal(err)
	}
	if err := d.Decode(&parent); err != nil {
		t.Fatal(err)
	}
	if parent.SpanID == "" || child.ParentID != parent.SpanID || parent.ParentID != "2222222222222222" {
		t.Fatal(child, parent)
	}
	got := scrapeSignals(signals, "GET").Body.String()
	if !strings.Contains(got, "hf_operations_total{role=\"http\"} 1\n") ||
		!strings.Contains(got, "hf_operation_errors_total{role=\"redis\"} 1\n") {
		t.Fatal("missing unsampled observations")
	}
	t.Log("unsampled HTTP and Redis operations correlated in logs and counted without retained spans")
}
