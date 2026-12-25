package web

import (
	"errors"
	"net/http"

	"github.com/hyperf/hyperf-go/src/telemetry"
)

// ReportFailures observes escaping panics and handler errors except HTTP 4xx.
// Install inside the tracing middleware and before application handlers.
func ReportFailures(signals *telemetry.Signals) Middleware {
	return func(next Handler) Handler {
		return func(r *http.Request) (response Response, err error) {
			signals.Guard(r.Context(), "http", func() error {
				response, err = next(r)
				var he *HTTPError
				if errors.As(err, &he) && he != nil && he.Status >= 400 && he.Status < 500 {
					return nil
				}
				return err
			})
			return response, err
		}
	}
}
