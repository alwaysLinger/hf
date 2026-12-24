package otel

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/telemetry"
	"go.opentelemetry.io/otel/codes"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestBridge(t *testing.T) {
	store := tracetest.NewInMemoryExporter()
	p, e := NewProvider("hf.test", store)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Shutdown(context.Background())
	var count atomic.Int32
	r := NewRecorder(p, func(context.Context, telemetry.CompletedSpan) { panic("observer failed") }, func(ctx context.Context, s telemetry.CompletedSpan) {
		if s.Trace != header(trace.SpanContextFromContext(ctx)) || s.Start.IsZero() {
			t.Error("inconsistent SDK context")
		}
		count.Add(1)
	})
	req := httptest.NewRequest("GET", "/", nil)
	const parent = "00-11111111111111111111111111111111-2222222222222222-01"
	req.Header.Set("X-Request-ID", "case-14")
	req.Header.Set("Traceparent", parent)
	ctx, e := telemetry.RequestContext(req)
	if e != nil {
		t.Fatal(e)
	}
	child, end := r.Begin(ctx, "http", "private")
	want := errors.New("secret")
	_, e = telemetry.Measure(child, r, "sql", "SELECT private", func(context.Context) (int, error) { return 0, want })
	if !errors.Is(e, want) {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { end("error") })
	}
	wg.Wait()
	if e = p.ForceFlush(ctx); e != nil {
		t.Fatal(e)
	}
	spans := store.GetSpans()
	if len(spans) != 2 || spans[0].Name != "hf.sql" || spans[0].Status.Code != codes.Error || spans[0].Status.Description != "" ||
		spans[0].Parent.SpanID() != spans[1].SpanContext.SpanID() || spans[0].Parent.IsRemote() || !spans[1].Parent.IsRemote() || header(spans[1].Parent) != parent {
		t.Fatalf("bad tree: %+v", spans)
	}
	req.Header.Set("Traceparent", parent[:54]+"0")
	ctx, e = telemetry.RequestContext(req)
	if e != nil {
		t.Fatal(e)
	}
	_, done := r.Begin(ctx, "http", "private")
	done("ok")
	if e = p.ForceFlush(ctx); e != nil {
		t.Fatal(e)
	}
	if count.Load() != 3 || len(store.GetSpans()) != 2 || r.Snapshot().Calls != 3 || len(r.Snapshot().Spans) != 2 {
		t.Fatal(r.Snapshot())
	}
	req.Header.Add("Traceparent", parent)
	if _, err := telemetry.RequestContext(req); err == nil {
		t.Fatal("duplicate header")
	}
	t.Log("SDK parent retained; 20 concurrent finishes counted once; unsampled operation observed but not exported")
}

func TestBridgeNative(t *testing.T) {
	sink := tracetest.NewSpanRecorder()
	p := sdk.NewTracerProvider(sdk.WithSampler(sdk.AlwaysSample()), sdk.WithSpanProcessor(sink))
	defer p.Shutdown(context.Background())
	parent, span := p.Tracer("external").Start(t.Context(), "native")
	defer span.End()
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	var r *telemetry.Recorder
	var seen telemetry.CompletedSpan
	r = NewRecorder(p, func(ctx context.Context, s telemetry.CompletedSpan) { seen = s; _ = r.Snapshot() })
	func() {
		defer func() {
			if recover() != "stop" {
				t.Error("missing panic")
			}
		}()
		_, _ = telemetry.Measure(ctx, r, "private", "secret", func(ctx context.Context) (bool, error) {
			if telemetry.Current(ctx).DeadlineMS == 0 {
				t.Error("lost deadline")
			}
			panic("stop")
		})
	}()
	if seen.Parent != header(span.SpanContext()) || seen.Outcome != "error" || !strings.HasPrefix(seen.Trace, seen.Parent[:35]) || len(sink.Ended()) != 1 || sink.Ended()[0].Name() != "hf.other" {
		t.Fatal(seen)
	}
	if _, e := NewProvider("name", nil); e == nil {
		t.Fatal("missing exporter")
	}
	if _, e := NewProvider("bad name", tracetest.NewInMemoryExporter()); e == nil {
		t.Fatal("invalid service")
	}
}

func TestBridgeMixedParents(t *testing.T) {
	sink := tracetest.NewSpanRecorder()
	p := sdk.NewTracerProvider(sdk.WithSampler(sdk.AlwaysSample()), sdk.WithSpanProcessor(sink))
	defer p.Shutdown(context.Background())
	r := NewRecorder(p)
	outer, end := r.Begin(t.Context(), "http", "request")
	middle, native := p.Tracer("native").Start(outer, "step")
	_, childEnd := r.Begin(middle, "sql", "read")
	childEnd("ok")
	native.End()
	end("ok")
	got := sink.Ended()
	if len(got) != 3 || got[0].Parent().SpanID() != native.SpanContext().SpanID() || got[0].Parent().IsRemote() || got[1].Parent().SpanID() != got[2].SpanContext().SpanID() {
		t.Fatal("mixed SDK/recorder hierarchy broken")
	}
}
