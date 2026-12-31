package sentry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/telemetry"
)

func local(t *testing.T, size int, handler http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	c, err := New(strings.Replace(s.URL, "://", "://public@", 1)+"/prefix/42", "test", "build-31", size)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Shutdown(context.Background()) })
	return c
}

func TestSentryEnvelope(t *testing.T) {
	var events []map[string]any
	var mu sync.Mutex
	c := local(t, 16, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/prefix/api/42/envelope/" ||
			r.Header.Get("X-Sentry-Auth") != "Sentry sentry_version=7, sentry_key=public, sentry_client=hf/1" ||
			r.Header.Get("Content-Type") != "application/x-sentry-envelope" {
			t.Error("bad envelope endpoint or authentication")
		}
		body, _ := io.ReadAll(r.Body)
		lines := bytes.Split(body, []byte{'\n'})
		var header, item, payload map[string]any
		if len(lines) != 4 || len(lines[3]) != 0 || json.Unmarshal(lines[0], &header) != nil ||
			json.Unmarshal(lines[1], &item) != nil || json.Unmarshal(lines[2], &payload) != nil ||
			item["length"] != float64(len(lines[2])) || header["event_id"] != payload["event_id"] ||
			payload["release"] != "build-31" || payload["environment"] != "test" ||
			bytes.Contains(body, []byte("do-not-send")) || bytes.Contains(body, []byte("public@")) {
			t.Error("invalid envelope or leaked content")
			w.WriteHeader(400)
			return
		}
		payload["item"] = item["type"]
		mu.Lock()
		events = append(events, payload)
		mu.Unlock()
		w.WriteHeader(202)
	})
	s := telemetry.NewReportingSignals(nil, c.Capture)
	rec := telemetry.NewRecorder(c.Observe, s.Observe)
	cause := errors.New("do-not-send")
	for _, flags := range []string{"01", "00"} {
		parent := telemetry.With(t.Context(), telemetry.Meta{
			RequestID: "ingress-31", Traceparent: "00-11111111111111111111111111111111-2222222222222222-" + flags,
		})
		ctx, finish := rec.Begin(parent, "http", "do-not-send")
		err := c.Transaction(ctx, "orders.create", func(work context.Context) error {
			return s.Guard(work, "http", func() error {
				_, done := rec.Begin(work, "sql", "do-not-send")
				done("error")
				return cause
			})
		})
		finish("error")
		if err != cause {
			t.Fatal(err)
		}
	}
	for _, result := range []error{nil, cause} {
		if err := c.Monitor(t.Context(), "nightly", func(context.Context) error { return result }); err != result {
			t.Fatal(err)
		}
	}
	if err := c.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if sent, lost := c.Stats(); sent != 7 || lost != 0 || len(events) != 7 {
		t.Fatal(sent, lost, len(events))
	}
	for _, i := range []int{0, 2} {
		e := events[i]
		trace := e["contexts"].(map[string]any)["trace"].(map[string]any)
		crumbs := e["breadcrumbs"].(map[string]any)["values"].([]any)
		if e["item"] != "event" || e["exception"] == nil || len(crumbs) != 1 ||
			trace["trace_id"] != strings.Repeat("1", 32) || e["tags"].(map[string]any)["request_id"] != "ingress-31" {
			t.Fatal(e)
		}
	}
	tx := events[1]
	if tx["item"] != "transaction" || len(tx["spans"].([]any)) != 1 || tx["transaction"] != "orders.create" {
		t.Fatal(tx)
	}
	for i, status := range []string{"in_progress", "ok", "in_progress", "error"} {
		e := events[i+3]
		if e["item"] != "check_in" || e["status"] != status || e["check_in_id"] != events[3+i/2*2]["check_in_id"] {
			t.Fatal(e)
		}
	}
	t.Log("2 errors with breadcrumbs, 1 sampled transaction, 2 paired cron runs, private content absent")
}

func TestSentryBackpressure(t *testing.T) {
	for _, dsn := range []string{"https://key:private@host/42", "http://key@host/1", "https://key@host/1?private", "https://key@host/../1", "https://host/1"} {
		if _, err := New(dsn, "test", "build", 1); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("invalid DSN accepted or disclosed")
		}
	}
	var calls atomic.Int32
	started, resume := make(chan struct{}), make(chan struct{})
	c := local(t, 1, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
			<-resume
		}
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(429)
	})
	f := telemetry.Fault{Kind: "error", Role: "http"}
	c.Capture(t.Context(), f)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(resume)
		t.Fatal("no request")
	}
	for range 10 {
		c.Capture(t.Context(), f)
	}
	close(resume)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := c.Shutdown(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	c.Capture(t.Context(), f)
	if sent, lost := c.Stats(); sent != 0 || lost != 12 || calls.Load() != 1 {
		t.Fatal(sent, lost, calls.Load())
	}
}

func TestSentryShutdown(t *testing.T) {
	started := make(chan struct{})
	resume := make(chan struct{})
	defer close(resume)
	c := local(t, 2, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-resume
	})
	c.Capture(t.Context(), telemetry.Fault{Kind: "error"})
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no request")
	}
	c.Capture(t.Context(), telemetry.Fault{Kind: "error"})
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if err := c.Shutdown(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := c.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if sent, lost := c.Stats(); sent != 0 || lost != 2 {
		t.Fatal(sent, lost)
	}
}
