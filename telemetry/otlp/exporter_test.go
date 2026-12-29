package otlp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func receiver(t *testing.T, h http.HandlerFunc) *Exporter {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	e, err := New(s.URL + "/v1/traces")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := e.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return e
}

func TestOTLPSDK(t *testing.T) {
	var sent atomic.Int32
	var body []byte
	var mu sync.Mutex
	e := receiver(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/traces" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("not OTLP/HTTP JSON")
		}
		sent.Add(1)
		mu.Lock()
		defer mu.Unlock()
		var err error
		body, err = io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		io.WriteString(w, `{"partialSuccess":{},"future":true}`)
	})
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", "shop"), attribute.String("private", "private"))),
		sdktrace.WithBatcher(e, sdktrace.WithBatchTimeout(time.Minute)))
	tracer := tp.Tracer("private")
	parent := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, TraceFlags: trace.FlagsSampled, Remote: true})
	ctx, outer := tracer.Start(trace.ContextWithRemoteSpanContext(t.Context(), parent), "private",
		trace.WithSpanKind(trace.SpanKindServer), trace.WithAttributes(attribute.String("hf.role", "server"), attribute.String("hf.request_id", "case-42"), attribute.String("db.statement", "private")))
	_, inner := tracer.Start(ctx, "private", trace.WithAttributes(attribute.String("hf.role", "private"), attribute.String("hf.request_id", "private\n")))
	inner.RecordError(errors.New("private"))
	inner.SetStatus(codes.Error, "private")
	inner.End()
	outer.SetStatus(codes.Ok, "")
	outer.End()
	if err := tp.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if sent.Load() != 1 || bytes.Contains(body, []byte("private")) {
		t.Fatal("unexpected batch count or raw data exported")
	}
	var wire request
	if json.Unmarshal(body, &wire) != nil || len(wire.Resources) != 1 || len(wire.Resources[0].Scopes) != 1 || len(wire.Resources[0].Scopes[0].Spans) != 2 {
		t.Fatal(string(body))
	}
	rs := wire.Resources[0]
	if len(rs.Resource.Attributes) != 1 || rs.Resource.Attributes[0] != (field{"service.name", stringValue{"shop"}}) {
		t.Fatal(rs)
	}
	a, b := rs.Scopes[0].Spans[0], rs.Scopes[0].Spans[1]
	if a.TraceID != parent.TraceID().String() || a.Parent != b.SpanID || b.SpanID != outer.SpanContext().SpanID().String() || b.Parent != parent.SpanID().String() || b.Flags != 769 || a.Flags != 257 || b.TraceID != a.TraceID || a.Start < b.Start || a.End > b.End || b.Start <= 0 || b.Kind != 2 || b.Status.Code != 1 || a.Status.Code != 2 {
		t.Fatal(a, b)
	}
	if a.Name != "hf.other" || len(a.Attributes) != 1 || b.Name != "hf.server" || len(b.Attributes) != 2 || b.Attributes[1] != (field{"hf.request_id", stringValue{"case-42"}}) {
		t.Fatal(a, b)
	}
	t.Log("SDK batch drained, trace and parent IDs, OTLP status mapping and attribute allowlist verified")
}

func sample() tracetest.SpanStub {
	now := time.Now()
	return tracetest.SpanStub{
		SpanContext: trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{3}, SpanID: trace.SpanID{7}, TraceFlags: trace.FlagsSampled}),
		SpanKind:    trace.SpanKindInternal, StartTime: now, EndTime: now.Add(time.Millisecond),
		Resource: resource.NewSchemaless(attribute.String("service.name", "shop")),
	}
}

func TestOTLPValidation(t *testing.T) {
	for _, addr := range []string{"http://example.org/v1/traces", "http://127.0.0.1", "https://user@collector/v1/traces", "https://collector:65536/v1/traces", "https://host/v1/traces?q=secret", "https://host/path#fragment", "ftp://host/path", ""} {
		if _, err := New(addr); err == nil {
			t.Errorf("accepted %q", addr)
		}
	}
	for _, addr := range []string{"https://collector/v1/traces", "http://[::1]:4318/v1/traces"} {
		e, err := New(addr)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	e := receiver(t, func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected export") })
	if err := e.ExportSpans(t.Context(), make([]sdktrace.ReadOnlySpan, 4097)); err == nil {
		t.Fatal("accepted oversized batch")
	}
	if err := e.ExportSpans(t.Context(), []sdktrace.ReadOnlySpan{sample().Snapshot(), nil}); err == nil {
		t.Fatal("accepted invalid span")
	}
	u := sample()
	u.SpanContext = u.SpanContext.WithTraceFlags(0)
	if err := e.ExportSpans(t.Context(), []sdktrace.ReadOnlySpan{u.Snapshot()}); err != nil {
		t.Fatal(err)
	}
	a, b := sample(), sample()
	b.Resource = resource.NewSchemaless(attribute.String("service.name", "worker"))
	raw, err := encode(t.Context(), []sdktrace.ReadOnlySpan{a.Snapshot(), b.Snapshot(), a.Snapshot()})
	var req request
	if err != nil || json.Unmarshal(raw, &req) != nil || len(req.Resources) != 2 || len(req.Resources[0].Scopes[0].Spans) != 2 || len(req.Resources[1].Scopes[0].Spans) != 1 {
		t.Fatal(err, string(raw))
	}
}

func TestOTLPResponses(t *testing.T) {
	batch := []sdktrace.ReadOnlySpan{sample().Snapshot()}
	for _, tc := range []struct {
		name   string
		status int
		body   string
		ok     bool
	}{
		{"partial", 200, `{"partialSuccess":{"rejectedSpans":"1","errorMessage":"private"}}`, false},
		{"partialNumeric", 200, `{"partialSuccess":{"rejectedSpans":1}}`, false},
		{"warning", 200, `{"partialSuccess":{"rejectedSpans":"0","errorMessage":"private"}}`, true},
		{"negative", 200, `{"partialSuccess":{"rejectedSpans":"-1"}}`, false},
		{"malformed", 200, "{", false}, {"null", 200, "null", false}, {"oversize", 200, strings.Repeat(" ", 65536) + "{}", false},
		{"noContent", 204, "", false}, {"redirect", 307, "", false}, {"permanent", 400, "private", false},
		{"throttled", 429, "private", false}, {"internal", 500, "private", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			e := receiver(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Location", "/another")
				w.Header().Set("Retry-After", "30")
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			err := e.ExportSpans(t.Context(), batch)
			if (err == nil) != tc.ok || err != nil && strings.Contains(err.Error(), "private") || requests.Load() != 1 {
				t.Fatal(err, requests.Load())
			}
		})
	}
	var attempts atomic.Int32
	e := receiver(t, func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, "{}")
	})
	if err := e.ExportSpans(t.Context(), batch); err != nil || attempts.Load() != 2 {
		t.Fatal(err, attempts.Load())
	}
	t.Log("temporary 503 recovered; no replay on partial response, redirect or permanent failure")
}

func TestOTLPConcurrentShutdown(t *testing.T) {
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	e := receiver(t, func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		select {
		case <-r.Context().Done():
			return
		case <-release:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, "{}")
		}
	})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	batch := []sdktrace.ReadOnlySpan{sample().Snapshot()}
	cancelled, cancel := context.WithCancel(ctx)
	defer cancel()
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- e.ExportSpans(ctx, batch) }()
	go func() { second <- e.ExportSpans(cancelled, batch) }()
	for range 2 {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-entered:
		}
	}
	cancel()
	if err := <-second; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := e.Shutdown(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := e.ExportSpans(ctx, batch); err == nil {
		t.Fatal("accepted after shutdown")
	}
	unblock()
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := e.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	t.Log("shutdown rejected new batches, respected cancellation and drained the remaining export")
}

// ForceFlush can return nil for an empty queue or for batches sent earlier
// by the processor. Check that both spans were actually acknowledged.
type acknowledged struct {
	*Exporter
	count atomic.Int32
}

func (a *acknowledged) ExportSpans(ctx context.Context, batch []sdktrace.ReadOnlySpan) error {
	if err := a.Exporter.ExportSpans(ctx, batch); err != nil {
		return err
	}
	a.count.Add(int32(len(batch)))
	return nil
}

func TestOTLPCollector(t *testing.T) {
	endpoint := os.Getenv("M14_COLLECTOR_URL")
	if endpoint == "" {
		t.Skip("requires a disposable loopback Collector")
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Path != "/v1/traces" {
		t.Fatal("expected a loopback OTLP/HTTP traces URL")
	}
	e, err := New(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	ack := &acknowledged{Exporter: e}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", "hf-collector-test"))),
		sdktrace.WithBatcher(ack, sdktrace.WithBatchTimeout(time.Minute), sdktrace.WithMaxExportBatchSize(8), sdktrace.WithMaxQueueSize(16)))
	tracer := tp.Tracer("hf.smoke")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	child, outer := tracer.Start(ctx, "hf.http", trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(attribute.String("hf.role", "http"), attribute.String("hf.request_id", "otlp-smoke")))
	_, inner := tracer.Start(child, "hf.sql", trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("hf.role", "sql"), attribute.String("hf.request_id", "otlp-smoke")))
	inner.SetStatus(codes.Error, "private")
	inner.End()
	outer.SetStatus(codes.Ok, "")
	outer.End()
	if err := errors.Join(tp.ForceFlush(ctx), tp.Shutdown(ctx)); err != nil {
		t.Fatal(err)
	}
	if ack.count.Load() != 2 {
		t.Fatal("expected acknowledgment for two spans")
	}
	t.Log("OTLP/HTTP JSON: Collector acknowledged hf.http and hf.sql, ForceFlush and Shutdown succeeded")
}
