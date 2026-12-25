package otel_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/data"
	"github.com/hyperf/hyperf-go/src/discovery"
	"github.com/hyperf/hyperf-go/src/queue"
	"github.com/hyperf/hyperf-go/src/queue/redisstream"
	"github.com/hyperf/hyperf-go/src/rpc"
	"github.com/hyperf/hyperf-go/src/telemetry"
	"github.com/hyperf/hyperf-go/src/telemetry/otel"
	"github.com/hyperf/hyperf-go/src/telemetry/otlp"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestLiveQueueTrace(t *testing.T) {
	if os.Getenv("M31_LIVE") != "1" {
		t.Skip("requires disposable Redis, MySQL and Collector")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	db, closeDB, err := data.Open()
	check(err)
	defer closeDB()
	cache, closeCache, err := data.Cache()
	check(err)
	defer closeCache()
	name := "traces-" + rand.Text()
	driver, err := redisstream.NewExclusive(redisstream.Config{Client: cache, Stream: name, Group: name})
	check(err)
	defer cache.Del(t.Context(), name)
	defer driver.Close()
	exporter, err := otlp.New("http://127.0.0.1:14318/v1/traces")
	check(err)
	provider, err := otel.NewProvider("hf-queue-lab", exporter)
	check(err)
	defer provider.Shutdown(t.Context())
	sink := tracetest.NewSpanRecorder()
	provider.RegisterSpanProcessor(sink)
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	signals := telemetry.NewReportingSignals(log, nil)
	rec := otel.NewRecorder(provider, signals.Observe)
	server, err := rpc.NewServer(3*time.Second, rec)
	check(err)
	check(server.Handle("/total", func(ctx context.Context, _ json.RawMessage) (any, error) {
		return telemetry.Measure(ctx, rec, "sql", "private-query", func(ctx context.Context) (int, error) {
			var n int
			err := db.QueryRowContext(ctx, "SELECT 75").Scan(&n)
			return n, err
		})
	}))
	httpServer := httptest.NewServer(server)
	defer httpServer.Close()
	pool, err := discovery.NewResilient(2, time.Second)
	check(err)
	check(pool.Replace([]discovery.Node{{URL: httpServer.URL}}))
	client := rpc.Client{Recorder: rec, Timeout: 5 * time.Second}
	for _, flag := range []string{"01", "00"} {
		id := "job-" + flag
		request, endRequest := context.WithTimeout(ctx, 10*time.Second)
		defer endRequest()
		req := httptest.NewRequestWithContext(request, "POST", "/private", nil)
		req.Header.Set("X-Request-ID", id)
		req.Header.Set("Traceparent", "00-11111111111111111111111111111111-2222222222222222-"+flag)
		req.Header.Set("Baggage", "private=do-not-send")
		in, err := telemetry.RequestContext(req)
		check(err)
		child, finish := rec.Begin(in, "http", "private")
		m, err := queue.NewMessage(id, "private", "do-not-send")
		check(err)
		check(rec.PublishJob(child, driver, m))
		finish("ok")
		endRequest()
		run, stop := context.WithCancel(ctx)
		defer stop()
		handler := signals.GuardJob(func(work context.Context, received queue.Message) error {
			meta := telemetry.Current(work)
			if work.Err() != nil || meta.RequestID != id || !strings.HasSuffix(meta.Traceparent, "-"+flag) ||
				received.ID != id || string(received.Payload) != `"do-not-send"` {
				return errors.New("broken propagation")
			}
			telemetry.Correlate(work, log).Info("processing")
			reply, err := client.CallWithPool(work, rpc.Call{Method: "/total", Params: map[string]string{}, Idempotent: true}, pool, nil)
			if err != nil {
				return err
			}
			if string(reply.Result) != "75" {
				return errors.New("incorrect result")
			}
			stop()
			return nil
		})
		err = driver.Consume(run, rec.JobHandler(handler))
		stop()
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	check(provider.ForceFlush(ctx))
	spans := sink.Ended()
	if len(spans) != 7 || rec.Snapshot().Calls != 14 {
		t.Fatal("unexpected sampling", len(spans), rec.Snapshot().Calls)
	}
	parents := map[string]string{}
	ids := map[string]string{"remote": "2222222222222222"}
	for _, span := range spans {
		if span.SpanContext().TraceID().String() != strings.Repeat("1", 32) {
			t.Fatal("broken trace", span.Name())
		}
		ids[span.Name()] = span.SpanContext().SpanID().String()
		parents[span.Name()] = span.Parent().SpanID().String()
	}
	previous := "remote"
	for _, role := range []string{"http", "producer", "consumer", "client", "attempt", "server", "sql"} {
		if parents["hf."+role] != ids[previous] || ids["hf."+role] == "" {
			t.Fatal("broken parent", role, parents)
		}
		previous = "hf." + role
	}
	metrics := httptest.NewServer(signals.Prometheus())
	defer metrics.Close()
	response, err := http.Get(metrics.URL)
	check(err)
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	check(err)
	if !bytes.Contains(raw, []byte(`hf_operations_total{role="consumer"} 2`)) ||
		bytes.Contains(raw, []byte("job-")) || strings.Contains(logs.String(), "private") ||
		strings.Contains(logs.String(), "do-not-send") || !strings.Contains(logs.String(), ids["hf.consumer"]) {
		t.Fatal("bad metrics or log correlation")
	}
	t.Log("HTTP -> producer -> Redis Stream -> consumer -> RPC client -> attempt -> server -> MySQL: 7 sampled spans, 14 measured operations")
}
