package telemetry

import (
	"context"
	"strings"
	"sync"
	"testing"
)

func TestPropagation(t *testing.T) {
	var r Recorder
	ctx, end := r.Begin(t.Context(), "server", "/orders")
	defer end("ok")
	m := Current(ctx)
	if !m.Valid() {
		t.Fatal(m)
	}
	var wg sync.WaitGroup
	for i := range 140 {
		wg.Go(func() {
			child, stop := r.Begin(ctx, "client", "/read")
			n := Current(child)
			if n.RequestID != m.RequestID || n.Traceparent[:35] != m.Traceparent[:35] || n.Traceparent == m.Traceparent {
				t.Error(i)
			}
			stop("ok")
		})
	}
	wg.Wait()
	m.Traceparent = m.Traceparent[:54] + "0"
	_, stop := r.Begin(With(context.Background(), m), "client", "/hidden")
	stop("error")
	s := r.Snapshot()
	if s.Calls != 141 || s.Errors != 1 || s.Buckets[4] != 141 || len(s.Spans) != 128 || s.Spans[0].Method != "/read" {
		t.Fatal("sampling or ring size")
	}
	m.Traceparent = "00-" + strings.Repeat("0", 32) + m.Traceparent[35:]
	if m.Valid() {
		t.Fatal("zero trace")
	}
}
