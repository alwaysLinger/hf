package telemetry

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/hyperf/hyperf-go/src/queue"
)

func TestGuardSignals(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	s := NewReportingSignals(log, func(context.Context, Fault) { panic("observer") })
	ctx := With(t.Context(), Meta{RequestID: "job-3", Traceparent: "00-11111111111111111111111111111111-2222222222222222-00"})
	Correlate(ctx, log).Info("processing")
	sentinel := errors.New("private")
	for _, cause := range []error{nil, sentinel, queue.Permanent(sentinel), context.Canceled, context.DeadlineExceeded} {
		if err := s.Guard(ctx, "consumer", func() error { return cause }); err != cause {
			t.Fatal(err)
		}
	}
	func() {
		defer func() {
			if recover() != sentinel {
				t.Fatal("changed panic")
			}
		}()
		s.Guard(ctx, "private", func() error { panic(sentinel) })
	}()
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() { s.Guard(ctx, "http", func() error { return sentinel }) })
	}
	wg.Wait()
	out := string(s.PrometheusText())
	for _, sample := range []string{
		`hf_exceptions_total{role="consumer",kind="error"} 1`,
		`hf_exceptions_total{role="consumer",kind="timeout"} 1`,
		`hf_exceptions_total{role="consumer",kind="permanent"} 1`,
		`hf_exceptions_total{role="other",kind="panic"} 1`,
		`hf_exceptions_total{role="http",kind="error"} 32`,
	} {
		if !strings.Contains(out, sample+"\n") {
			t.Fatal(sample)
		}
	}
	if strings.Contains(out+logs.String(), "private") || strings.Contains(out, "job-3") ||
		strings.Count(logs.String(), `"request_id":"job-3"`) != 37 || !strings.Contains(logs.String(), `"span_id":"2222222222222222"`) {
		t.Fatal("correlation or redaction failure")
	}
}
