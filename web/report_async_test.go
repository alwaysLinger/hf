package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/telemetry"
)

// The timeout middleware never touches the child request after dispatch.
// A late return or panic cannot change the selected timeout response.
func TestReportEarlyDeadline(t *testing.T) {
	for _, mode := range []string{"sync", "blocked", "concurrent", "late-panic"} {
		t.Run(mode, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			done := make(chan any, 1)
			var reports atomic.Int32
			signals := telemetry.NewErrorReportingSignals(nil, func(_ context.Context, f telemetry.Fault, err error) {
				reports.Add(1)
				if f.Kind != "timeout" || err != context.DeadlineExceeded {
					t.Error(f.Kind, err)
				}
			})
			timeout := func(next Handler) Handler {
				return func(r *http.Request) (Response, error) {
					if mode == "sync" {
						return next(r)
					}
					child := r.Clone(r.Context())
					go func() {
						defer func() { done <- recover() }()
						_, _ = next(child)
					}()
					<-entered
					if mode == "concurrent" {
						close(release)
					}
					return Response{}, context.DeadlineExceeded
				}
			}
			handle := func(*http.Request) (Response, error) {
				if mode == "sync" {
					return Response{}, context.DeadlineExceeded
				}
				close(entered)
				<-release
				if mode == "late-panic" {
					panic("late")
				}
				return Text(200, "late"), nil
			}
			app, err := NewServer(Options{MaxJSONBytes: 64, Events: event.New(), Global: []Middleware{timeout, ReportFailures(signals)},
				Routes: []Route{{Method: "GET", Pattern: "/", Handle: handle}}})
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			app.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
			atReturn := reports.Load()
			if mode == "blocked" || mode == "late-panic" {
				close(release)
			}
			if mode != "sync" {
				if p := <-done; (mode == "late-panic" && p != "late") || (mode != "late-panic" && p != nil) {
					t.Error("panic changed", p)
				}
			}
			if w.Code != 408 || atReturn != 1 || reports.Load() != 1 {
				t.Errorf("status=%d reports at return=%d final=%d", w.Code, atReturn, reports.Load())
			}
		})
	}
}
