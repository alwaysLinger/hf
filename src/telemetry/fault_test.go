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

func TestErrorReportingSignals(t *testing.T) {
	var logs bytes.Buffer
	ctx := With(t.Context(), Meta{RequestID: "job-4"})
	private := errors.New("private payload")
	wrapped := queue.Permanent(private)
	var s *Signals
	var kinds []string
	var causes []error
	s = NewErrorReportingSignals(slog.New(slog.NewJSONHandler(&logs, nil)), func(got context.Context, f Fault, cause error) {
		if !s.mu.TryLock() {
			t.Error("reporter invoked under metrics lock")
		} else {
			s.mu.Unlock()
		}
		if got != ctx || f.Meta.RequestID != "job-4" || f.Role != "consumer" || len(f.Stack) == 0 {
			t.Error("changed context or missing fault metadata")
		}
		kinds = append(kinds, f.Kind)
		causes = append(causes, cause)
		panic("reporter failure")
	})
	for _, cause := range []error{nil, context.Canceled, errors.Join(context.Canceled, private), wrapped} {
		if err := s.Guard(ctx, "consumer", func() error { return cause }); err != cause {
			t.Fatal("reporter changed the return value")
		}
	}
	if len(causes) != 1 || causes[0] != wrapped || kinds[0] != "permanent" {
		t.Fatal("expected only the original wrapped error")
	}
	func() {
		defer func() {
			if recover() != private {
				t.Fatal("reporter masked the original panic")
			}
		}()
		// An error used as a panic value must not be passed to the reporter.
		s.Guard(ctx, "consumer", func() error { panic(private) })
	}()
	if len(causes) != 2 || causes[1] != nil || kinds[1] != "panic" {
		t.Fatal("expected a panic fault without its value")
	}
	metrics := string(s.PrometheusText())
	for _, kind := range kinds {
		if !strings.Contains(metrics, `hf_exceptions_total{role="consumer",kind="`+kind+`"} 1`+"\n") {
			t.Fatal("missing exception counter", kind)
		}
	}
	if strings.Count(logs.String(), `"msg":"exception"`) != 2 || strings.Contains(logs.String()+metrics, "private payload") {
		t.Fatal("expected two redacted exception logs")
	}
}
