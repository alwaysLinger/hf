package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hyperf/hyperf-go/src/telemetry"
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
