package sentry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"runtime/pprof"
	"strings"
	"sync"
	"testing"

	"github.com/hyperf/hyperf-go/src/config"
	"github.com/hyperf/hyperf-go/src/di"
	"github.com/hyperf/hyperf-go/src/event"
	"github.com/hyperf/hyperf-go/src/kernel"
	"github.com/hyperf/hyperf-go/src/telemetry"
	"github.com/hyperf/hyperf-go/src/telemetry/otel"
	"github.com/hyperf/hyperf-go/src/web"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

const parent = "00-11111111111111111111111111111111-2222222222222222-00"

type receiver struct {
	mu     sync.Mutex
	items  []map[string]any
	counts map[string]int
}

func (s *receiver) accept(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		lines := bytes.Split(data, []byte{10})
		var header, item map[string]any
		if len(lines) != 4 || json.Unmarshal(lines[0], &header) != nil || json.Unmarshal(lines[1], &item) != nil ||
			item["length"] != float64(len(lines[2])) || bytes.Contains(data, []byte("private")) {
			t.Error("invalid or unsafe envelope")
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.counts == nil {
			s.counts = map[string]int{}
		}
		kind := item["type"].(string)
		s.counts[kind]++
		if kind != "log" && kind != "trace_metric" {
			return
		}
		var batch struct{ Items []map[string]any }
		mime := "application/vnd.sentry.items." + strings.ReplaceAll(kind, "_", "-") + "+json"
		if json.Unmarshal(lines[2], &batch) != nil || len(batch.Items) == 0 ||
			item["item_count"] != float64(len(batch.Items)) || header["event_id"] != nil || item["content_type"] != mime {
			t.Error("invalid stream headers")
		}
		s.items = append(s.items, batch.Items...)
	}
}

func TestSentryStreams(t *testing.T) {
	var sink receiver
	client := local(t, 16, sink.accept(t))
	ctx := telemetry.With(t.Context(), telemetry.Meta{Traceparent: parent, RequestID: "private"})
	client.Log(ctx, slog.LevelWarn, "order.deferred")
	client.Count(ctx, "orders", 3)
	client.Gauge(ctx, "queue.delta", -2)
	client.Distribution(ctx, "order.time", 1.25)
	client.Log(ctx, slog.LevelInfo, "private query")
	client.Count(ctx, "invalid", -1)
	client.Gauge(ctx, "invalid", math.Inf(1))
	client.Distribution(ctx, "invalid", math.NaN())
	if err := client.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	v := sink.items
	if sent, lost := client.Stats(); sent != 4 || lost != 4 || len(v) != 4 {
		t.Fatal(sent, lost, len(v))
	}
	if v[0]["body"] != "order.deferred" || v[0]["severity_number"] != float64(13) ||
		v[1]["type"] != "counter" || v[1]["value"] != float64(3) || v[2]["type"] != "gauge" ||
		v[2]["value"] != float64(-2) || v[3]["type"] != "distribution" || v[3]["value"] != 1.25 {
		t.Fatal("incorrect log or measurements")
	}
	for _, item := range v {
		attrs := item["attributes"].(map[string]any)
		if item["trace_id"] != parent[3:35] || item["span_id"] != parent[36:52] ||
			attrs["sentry.release"].(map[string]any)["value"] != "build-31" {
			t.Fatal("lost correlation")
		}
	}
}

func settings(url string) Options {
	return Options{DSN: strings.Replace(url, "://", "://public@", 1) + "/42", Environment: "test", Release: "test.1"}
}

func TestSentryProvider(t *testing.T) {
	var sink receiver
	server := httptest.NewServer(sink.accept(t))
	defer server.Close()
	spans := tracetest.NewSpanRecorder()
	tracer := sdk.NewTracerProvider(sdk.WithSpanProcessor(spans))
	defer tracer.Shutdown(t.Context())
	opts := settings(server.URL)
	opts.Logs, opts.Metrics, opts.ProfileLabels = true, true, true
	opts.Tracer = otel.NewTracer(tracer)
	bus, err := event.NewNamed(nil)
	if err != nil {
		t.Fatal(err)
	}
	var integration *Integration
	middle := func(next web.Handler) web.Handler {
		return func(r *http.Request) (web.Response, error) {
			r.Header.Set("X-Middleware", "executed")
			return next(r)
		}
	}
	app, err := kernel.Build(config.New(nil), bus, []di.Provider{Provider(opts, middle)}, func(a *kernel.App) error {
		i, err := di.Get[*Integration](a.Container)
		if err != nil {
			return err
		}
		integration = i
		a.Routes = []web.Route{{Method: "GET", Pattern: "/items/{id}", Handle: func(r *http.Request) (web.Response, error) {
			ctx := r.Context()
			m := telemetry.Current(ctx)
			id, ok := pprof.Label(ctx, "trace_id")
			if !ok || id != m.Traceparent[3:35] || r.Header.Get("X-Middleware") != "executed" {
				t.Error("missing correlation or middleware")
			}
			_, end := i.Recorder.Begin(ctx, "sql", "private")
			end("ok")
			return web.Response{}, &web.HTTPError{Status: 503, Message: "private"}
		}}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	for _, value := range []string{parent, "private bad header"} {
		req := httptest.NewRequest("GET", "/items/private?private=1", nil)
		req.Header.Set("Traceparent", value)
		w := httptest.NewRecorder()
		app.HTTP.ServeHTTP(w, req)
		if w.Code != 503 {
			t.Fatal(w.Code)
		}
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sink.counts["log"] != 4 || sink.counts["trace_metric"] != 4 || sink.counts["event"] != 2 ||
		sink.counts["transaction"] != 1 || len(sink.items) != 12 || len(spans.Ended()) != 2 {
		t.Fatal(sink.counts, len(sink.items), len(spans.Ended()))
	}
	if sent, lost := integration.Client.Stats(); sent != 11 || lost != 0 {
		t.Fatal(sent, lost)
	}
}

func TestSentryProviderRollback(t *testing.T) {
	var sink receiver
	server := httptest.NewServer(sink.accept(t))
	defer server.Close()
	opts := settings(server.URL)
	var client *Client
	failure := errors.New("binding failed")
	bus, err := event.NewNamed(nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = kernel.Build(config.New(nil), bus, []di.Provider{Provider(opts)}, func(a *kernel.App) error {
		i, err := di.Get[*Integration](a.Container)
		if err != nil {
			return err
		}
		client = i.Client
		_, end := i.Recorder.Begin(context.Background(), "sql", "private")
		end("ok")
		return failure
	})
	if !errors.Is(err, failure) || client == nil {
		t.Fatal(err)
	}
	select {
	case <-client.done:
	default:
		t.Fatal("sender survived startup rollback")
	}
	client.Log(t.Context(), slog.LevelInfo, "after.shutdown")
	if sent, lost := client.Stats(); sent != 0 || lost != 1 {
		t.Fatal(sent, lost)
	}
	if _, err := di.Build(Provider(opts), Provider(opts)); err == nil {
		t.Fatal("duplicate integration")
	}
}
