package web

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hyperf/hf/event"
	"github.com/hyperf/hf/telemetry"
)

func TestReportFailures(t *testing.T) {
	var got []telemetry.Fault
	s := telemetry.NewReportingSignals(nil, func(_ context.Context, f telemetry.Fault) { got = append(got, f) })
	req := httptest.NewRequest("GET", "/private", nil)
	req = req.WithContext(telemetry.With(req.Context(), telemetry.Meta{RequestID: "http-31"}))
	for _, cause := range []error{nil, &HTTPError{404, "missing"}, &HTTPError{503, "private"}} {
		h := ReportFailures(s)(func(*http.Request) (Response, error) { return Text(201, "same"), cause })
		if res, err := h(req); res.Status != 201 || err != cause {
			t.Fatal(err, res)
		}
	}
	func() {
		defer func() {
			if recover() != "secret" {
				t.Fatal("panic changed")
			}
		}()
		_, _ = ReportFailures(s)(func(*http.Request) (Response, error) { panic("secret") })(req)
	}()
	if len(got) != 2 || got[0].Kind != "error" || got[1].Kind != "panic" || got[1].Role != "http" || got[1].Meta.RequestID != "http-31" {
		t.Fatal(got)
	}
}

// A custom mapper can turn a nominal rejection into a server failure. Keep
// the original error and call neither the mapper nor the same sink twice.
func TestReportResolvedFailure(t *testing.T) {
	cause := &HTTPError{403, "private"}
	for _, panics := range []bool{false, true} {
		var reports, mappings int
		signals := telemetry.NewErrorReportingSignals(nil, func(_ context.Context, f telemetry.Fault, err error) {
			reports++
			if panics && (f.Kind != "panic" || err != nil) || !panics && (f.Kind != "error" || err != cause) {
				t.Error(f.Kind, err)
			}
		})
		guard := ReportFailures(signals)
		handle := func(*http.Request) (Response, error) {
			if panics {
				panic("private")
			}
			return Response{}, cause
		}
		app, err := New(event.New(), []Route{{Method: "GET", Pattern: "/", Handle: handle, Middleware: []Middleware{guard}}}, []Middleware{guard}, func(_ *http.Request, err error) (Response, bool) {
			mappings++
			return Text(503, "unavailable"), true
		})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != 503 || reports != 1 || mappings != 1 {
			t.Error(w.Code, reports, mappings)
		}
	}
}

// A directly wrapped handler participates in the same App exception chain
// even when no route declares middleware.
func TestReportWrappedHandler(t *testing.T) {
	for _, tc := range []struct {
		cause  error
		status int
		kind   string
	}{
		{errors.New("conflict"), 409, ""},
		{&HTTPError{403, "denied"}, 503, "error"},
		{context.DeadlineExceeded, 408, "timeout"},
	} {
		for _, limit := range []int64{0, 64} {
			var reports []string
			signals := telemetry.NewErrorReportingSignals(nil, func(_ context.Context, f telemetry.Fault, err error) {
				if err != tc.cause {
					t.Error("lost cause")
				}
				reports = append(reports, f.Kind)
			})
			handle := ReportFailures(signals)(func(*http.Request) (Response, error) { return Response{}, tc.cause })
			app, err := build(Options{MaxJSONBytes: limit, Events: event.New(),
				Routes:     []Route{{Method: "GET", Pattern: "/", Handle: handle}},
				Exceptions: []ExceptionHandler{func(*http.Request, error) (Response, bool) { return Text(tc.status, "mapped"), true }},
			})
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			app.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
			if w.Code != tc.status || strings.Join(reports, ",") != tc.kind {
				t.Errorf("limit=%d response=%d reports=%v want %q", limit, w.Code, reports, tc.kind)
			}
		}
	}
}

type brokenReportCause struct{}

func (brokenReportCause) Error() string { return "private" }
func (brokenReportCause) Is(error) bool { panic("private") }

func TestReportObserverIsolation(t *testing.T) {
	for _, cause := range []error{errors.New("business"), brokenReportCause{}} {
		bus := event.New()
		var seen []string
		for _, name := range []string{Handled, Terminated} {
			if err := bus.On(name, 0, func(_ context.Context, v any) error {
				if v.(*RequestEvent).Err != cause {
					t.Error("original error lost")
				}
				seen = append(seen, name)
				return errors.New("private listener error")
			}); err != nil {
				t.Fatal(err)
			}
		}
		signals := telemetry.NewReportingSignals(nil, func(context.Context, telemetry.Fault) { t.Error("unexpected fault") })
		handle := func(*http.Request) (Response, error) { return Response{}, cause }
		app, err := NewServer(Options{MaxJSONBytes: 64, Events: bus, Global: []Middleware{ReportFailures(signals)},
			Routes:     []Route{{Method: "GET", Pattern: "/", Handle: handle}},
			Exceptions: []ExceptionHandler{func(*http.Request, error) (Response, bool) { return Text(409, "mapped"), true }},
		})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		var logs bytes.Buffer
		func() {
			defer log.SetOutput(log.Writer())
			log.SetOutput(&logs)
			app.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		}()
		if w.Code != 409 || w.Body.String() != "mapped" || strings.Join(seen, ",") != Handled+","+Terminated {
			t.Error(w.Code, w.Body.String(), seen)
		}
		if strings.Contains(logs.String(), "private") || !strings.Contains(logs.String(), Handled) || !strings.Contains(logs.String(), Terminated) {
			t.Errorf("unsafe or missing listener diagnostics: %q", logs.String())
		}
	}
}
