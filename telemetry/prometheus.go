package telemetry

import (
	"fmt"
	"net/http"
)

// Prometheus exposes aggregate, process-local measurements in text format
// 0.0.4. A logical call and each of its attempts are separate observations.
// No user-supplied names, payloads, request IDs or trace data are exported.
func (r *Recorder) Prometheus() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		if req.Method == http.MethodHead {
			return
		}
		r.mu.Lock()
		calls, failures, buckets, micros := r.stats.Calls, r.stats.Errors, r.stats.Buckets, r.totalMicros
		r.mu.Unlock()
		fmt.Fprintln(w, "# TYPE hf_span_errors_total counter")
		fmt.Fprintln(w, "hf_span_errors_total", failures)
		fmt.Fprintln(w, "# TYPE hf_span_duration_seconds histogram")
		for i, label := range []string{"0.001", "0.01", "0.1", "1", "+Inf"} {
			fmt.Fprintf(w, "hf_span_duration_seconds_bucket{le=%q} %d\n", label, buckets[i])
		}
		fmt.Fprintf(w, "hf_span_duration_seconds_sum %d.%06d\n", micros/1e6, micros%1e6)
		fmt.Fprintln(w, "hf_span_duration_seconds_count", calls)
	})
}
