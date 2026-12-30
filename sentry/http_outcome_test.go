package sentry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/hyperf/hf/validation"
	"github.com/hyperf/hf/web"
)

type httpSteps chan string

func (s httpSteps) Dispatch(_ context.Context, name string, _ any) error {
	s <- name
	return nil
}

func TestHTTPMappedOutcomes(t *testing.T) {
	conflict := errors.New("private conflict")
	for _, tc := range []struct {
		name     string
		response int
		cause    error
		status   int
		fault    string
	}{
		{"ok", 200, nil, 200, ""},
		{"status", 403, nil, 403, ""},
		{"explicit", 0, &web.HTTPError{Status: 403, Message: "private"}, 403, ""},
		{"authorization", 0, fmt.Errorf("private: %w", validation.ErrUnauthorized), 403, ""},
		{"validation", 0, &validation.Errors{Fields: map[string][]string{"title": {"required"}}}, 422, ""},
		{"custom", 0, conflict, 409, ""},
		{"parse", 0, nil, 400, ""},
		{"deadline", 0, fmt.Errorf("private: %w", context.DeadlineExceeded), 408, "timeout"},
		{"cancel", 0, context.Canceled, 408, ""},
		{"internal", 0, errors.New("private unexpected"), 500, "error"},
		{"unavailable", 503, nil, 503, "error"},
		{"panic", 0, nil, 500, "panic"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Capture real envelopes in a loopback receiver, including sampled spans.
			sent := make(chan string, 16)
			sink := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				payload, err := io.ReadAll(r.Body)
				lines := bytes.Split(payload, []byte{'\n'})
				var header struct{ Type string }
				var item struct {
					Tags     struct{ Kind string }
					Contexts struct{ Trace struct{ Status string } }
				}
				if err != nil || bytes.Contains(payload, []byte("private")) || len(lines) != 4 || json.Unmarshal(lines[1], &header) != nil || json.Unmarshal(lines[2], &item) != nil {
					t.Error("invalid or unsafe Sentry envelope")
					return
				}
				switch header.Type {
				case "event":
					sent <- item.Tags.Kind
				case "transaction":
					sent <- "transaction:" + item.Contexts.Trace.Status
				default:
					t.Error(header.Type)
				}
			}))
			defer sink.Close()
			var logs bytes.Buffer
			opts := settings(sink.URL)
			opts.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
			i, release, err := NewIntegration(opts)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			steps := make(httpSteps, 16)
			middle := func(next web.Handler) web.Handler {
				return func(r *http.Request) (web.Response, error) {
					steps <- "global"
					return next(r)
				}
			}
			handle := func(r *http.Request) (web.Response, error) {
				steps <- "handler"
				if tc.name == "panic" {
					panic("private panic")
				}
				return web.Text(tc.response, ""), tc.cause
			}
			custom := func(_ *http.Request, err error) (web.Response, bool) {
				steps <- "map"
				return web.Text(409, "conflict"), errors.Is(err, conflict)
			}
			app, err := web.NewServer(web.Options{
				MaxJSONBytes: 256, Events: steps, Global: []web.Middleware{middle, i.Middleware(false)},
				Routes:     []web.Route{{Method: "POST", Pattern: "/order/{id}", Handle: handle}},
				Exceptions: []web.ExceptionHandler{custom, web.JSONExceptions(opts.Logger)},
			})
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(app)
			defer server.Close()
			body := "{\"title\":\"private\"}"
			if tc.name == "parse" {
				body = "{"
			}
			req, err := http.NewRequestWithContext(t.Context(), "POST", server.URL+"/order/private?token=private", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer private")
			req.Header.Set("Traceparent", parent[:54]+"1")
			res, err := server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(res.Body)
			res.Body.Close()
			server.Close()
			if err != nil || res.StatusCode != tc.status || bytes.Contains(b, []byte("private")) {
				t.Fatal("response", res.StatusCode, err)
			}
			if err = release(); err != nil {
				t.Fatal(err)
			}
			sink.Close()
			close(steps)
			close(sent)
			var path, events []string
			for s := range steps {
				path = append(path, s)
			}
			for s := range sent {
				events = append(events, s)
			}
			want := []string{web.Received, "global", "handler"}
			if tc.cause != nil || tc.name == "panic" {
				want = append(want, "map")
			}
			want = append(want, web.Handled, web.Terminated)
			calls, failed := 1, 1
			tx := "internal_error"
			if tc.status < 400 {
				tx = "ok"
				failed = 0
			}
			signals := []string{"transaction:" + tx}
			if tc.fault != "" {
				signals = append(signals, tc.fault)
			}
			if tc.name == "parse" {
				calls, failed = 0, 0
				want, signals = []string{"map"}, nil
			}
			slices.Sort(events)
			slices.Sort(signals)
			stats := i.Recorder.Snapshot()
			metrics := string(i.Signals.PrometheusText())
			t.Log(tc.status, path, events, stats.Calls, stats.Errors)
			if !slices.Equal(path, want) || !slices.Equal(events, signals) || stats.Calls != uint64(calls) || stats.Errors != uint64(failed) || strings.Contains(logs.String()+metrics, "private") {
				t.Errorf("want path %v, envelopes %v, operations %d/%d and no private values", want, signals, calls, failed)
			}
			for name, count := range map[string]int{"hf_operations_total": calls, "hf_operation_errors_total": failed} {
				if !strings.Contains(metrics, fmt.Sprintf("%s{role=%q} %d\n", name, "http", count)) {
					t.Error(name, count)
				}
			}
			for _, kind := range []string{"error", "timeout", "panic"} {
				count := 0
				if kind == tc.fault {
					count = 1
				}
				if !strings.Contains(metrics, fmt.Sprintf("hf_exceptions_total{role=%q,kind=%q} %d\n", "http", kind, count)) {
					t.Error("exception", kind, count)
				}
			}
		})
	}
}
