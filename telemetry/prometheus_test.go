package telemetry

import (
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestPrometheus(t *testing.T) {
	var r Recorder
	h := r.Prometheus()
	scrape := func(method string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, "/metrics", nil))
		return w
	}
	var workers sync.WaitGroup
	for i := range 200 {
		workers.Go(func() {
			ctx := With(t.Context(), Meta{RequestID: "private", Traceparent: "00-11111111111111111111111111111111-2222222222222222-00"})
			_, end := r.Begin(ctx, "server", "private")
			if i%4 == 0 {
				end("error")
			} else {
				end("ok")
			}
			scrape("GET")
		})
	}
	workers.Wait()
	w := scrape("GET")
	b := w.Body.String()
	if !strings.Contains(w.Header().Get("Content-Type"), "version=0.0.4") || strings.Contains(b, "private") || !strings.Contains(b, "hf_span_errors_total 50\n") || strings.Count(b, "_bucket{") != 5 || !strings.Contains(b, `le="+Inf"} 200`) || !strings.Contains(b, "_seconds_count 200\n") || !strings.Contains(b, "_seconds_sum ") || len(r.Snapshot().Spans) != 0 {
		t.Fatal(b)
	}
	if scrape("POST").Code != 405 || scrape("HEAD").Body.Len() != 0 {
		t.Fatal("method handling")
	}
	t.Log("200 unsampled spans, 50 errors, 5 cumulative buckets, no request labels")
}
