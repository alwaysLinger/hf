package telemetry

import (
	"context"
	"errors"
	"net/http"
)

// Measure runs a context-aware operation in one child span. An error or
// an escaping panic marks it failed. No argument or error text is recorded.
func Measure[T any](ctx context.Context, r *Recorder, role, method string, run func(context.Context) (T, error)) (T, error) {
	child, end := r.Begin(ctx, role, method)
	result := "error"
	defer func() { end(result) }()
	value, err := run(child)
	if err == nil {
		result = "ok"
	}
	return value, err
}

// RequestContext accepts at most one traceparent and X-Request-ID.
// It never imports a deadline or arbitrary baggage from the HTTP boundary.
func RequestContext(req *http.Request) (context.Context, error) {
	m := Meta{}
	for k, dst := range map[string]*string{"Traceparent": &m.Traceparent, "X-Request-ID": &m.RequestID} {
		values := req.Header.Values(k)
		if len(values) == 0 {
			continue
		}
		if len(values) != 1 || values[0] == "" {
			return nil, errors.New("telemetry: ambiguous correlation headers")
		}
		*dst = values[0]
	}
	if !m.Valid() {
		return nil, errors.New("telemetry: invalid correlation headers")
	}
	return With(req.Context(), m), nil
}
