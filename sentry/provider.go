package sentry

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"runtime/pprof"
	"slices"
	"time"

	"github.com/hyperf/hf/di"
	"github.com/hyperf/hf/telemetry"
	"github.com/hyperf/hf/web"
)

// Options controls one application's integration. Logger and Tracer are borrowed.
// Logs and Metrics enable automatic reporting for completed operations.
type Options struct {
	DSN           string
	Environment   string
	Release       string
	Capacity      int
	Logs          bool
	Metrics       bool
	ProfileLabels bool
	Logger        *slog.Logger
	Tracer        telemetry.Tracer
}

// Integration shares one recorder and reporting boundary across the application.
type Integration struct {
	Client   *Client
	Signals  *telemetry.Signals
	Recorder *telemetry.Recorder
}

// NewIntegration is the shared resource constructor for generated and manual wiring.
// Call the returned release function once application traffic has drained.
func NewIntegration(opts Options) (*Integration, func() error, error) {
	capacity := opts.Capacity
	if capacity == 0 {
		capacity = 256
	}
	client, err := New(opts.DSN, opts.Environment, opts.Release, capacity)
	if err != nil {
		return nil, nil, err
	}
	closeClient := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return client.Shutdown(ctx)
	}
	signals := telemetry.NewErrorReportingSignals(opts.Logger, client.CaptureError)
	rec := telemetry.NewTracingRecorder(opts.Tracer, signals.Observe, client.Observe, func(ctx context.Context, span telemetry.CompletedSpan) {
		client.observeStreams(ctx, span, opts.Logs, opts.Metrics)
	})
	return &Integration{Client: client, Signals: signals, Recorder: rec}, closeClient, nil
}

// Provider owns the integration and the global middleware binding. Pass any
// existing global middleware in order. Omit this provider to disable Sentry.
func Provider(opts Options, middleware ...web.Middleware) di.Provider {
	chain := slices.Clone(middleware)
	return func(r *di.Registry) error {
		err := di.ProvideResource(r, func(*di.Container) (*Integration, func() error, error) {
			return NewIntegration(opts)
		})
		if err != nil {
			return err
		}
		return di.Provide(r, func(c *di.Container) (*web.GlobalMiddleware, error) {
			i, err := di.Get[*Integration](c)
			if err != nil {
				return nil, err
			}
			all := append(web.GlobalMiddleware{i.Middleware(opts.ProfileLabels)}, chain...)
			return &all, nil
		})
	}
}

// Middleware reports one HTTP boundary. A disabled integration is a pass-through.
func (i *Integration) Middleware(labels bool) web.Middleware {
	if i.Client == nil {
		return func(next web.Handler) web.Handler { return next }
	}
	return func(next web.Handler) web.Handler {
		guard := web.ReportFailures(i.Signals)(next)
		return func(r *http.Request) (response web.Response, err error) {
			in, parseErr := telemetry.RequestContext(r)
			if parseErr != nil {
				// Invalid correlation headers never change application response semantics.
				in = telemetry.With(r.Context(), telemetry.Meta{})
			}
			ctx, finish := i.Recorder.Begin(in, "http", "http.server")
			outcome := "error"
			defer func() { finish(outcome) }()
			run := func(work context.Context) {
				i.Client.httpTransaction(work, r.Method, r.Pattern, func(tx context.Context) error {
					response, err = guard(r.WithContext(tx))
					// Operations include client rejections. ReportFailures separately
					// classifies exceptions after the server maps the response.
					if err == nil && (response.Status < 200 || response.Status >= 400) {
						return errors.New("unsuccessful HTTP operation")
					}
					return err
				})
			}
			p := telemetry.Current(ctx).Traceparent
			if labels && p != "" && (telemetry.Meta{Traceparent: p}).Valid() {
				pprof.Do(ctx, pprof.Labels("trace_id", p[3:35], "span_id", p[36:52]), run)
			} else {
				run(ctx)
			}
			if err == nil && response.Status >= 200 && response.Status < 400 {
				outcome = "ok"
			}
			return response, err
		}
	}
}
