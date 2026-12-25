// Package otel bridges Hyperf context propagation and the OpenTelemetry Go SDK.
// It never replaces the process-wide provider or error handler.
package otel

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/hyperf/hyperf-go/src/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/resource"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

var serviceName = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,128}$`)

// NewProvider owns exporter after successful construction. Drain the provider
// with Shutdown after serving all work. The batch queue never blocks producers.
func NewProvider(service string, exporter sdk.SpanExporter) (*sdk.TracerProvider, error) {
	if exporter == nil || !serviceName.MatchString(service) {
		return nil, errors.New("otel: require service name and span exporter")
	}
	return sdk.NewTracerProvider(
		sdk.WithResource(resource.NewSchemaless(attribute.String("service.name", service))),
		sdk.WithSampler(sdk.ParentBased(sdk.AlwaysSample())),
		sdk.WithBatcher(exporter, sdk.WithMaxQueueSize(2048), sdk.WithMaxExportBatchSize(128),
			sdk.WithBatchTimeout(250*time.Millisecond), sdk.WithExportTimeout(6*time.Second)),
	), nil
}

type propagated struct{}

type bridge struct{ tracer trace.Tracer }

// NewRecorder borrows an SDK provider, including any configured processors.
// Passing nil selects the built-in recorder without an SDK.
func NewRecorder(p trace.TracerProvider, observers ...func(context.Context, telemetry.CompletedSpan)) *telemetry.Recorder {
	return telemetry.NewTracingRecorder(NewTracer(p), observers...)
}

// NewTracer adapts a borrowed provider for application integrations.
func NewTracer(p trace.TracerProvider) telemetry.Tracer {
	if p == nil {
		return nil
	}
	return bridge{p.Tracer("github.com/hyperf/hyperf-go")}
}

func remote(value string) trace.SpanContext {
	// Recorder validates the version-00 header before invoking Start.
	id, _ := trace.TraceIDFromHex(value[3:35])
	span, _ := trace.SpanIDFromHex(value[36:52])
	var flags trace.TraceFlags
	if value[54] == '1' {
		flags = trace.FlagsSampled
	}
	return trace.NewSpanContext(trace.SpanContextConfig{TraceID: id, SpanID: span, TraceFlags: flags, Remote: true})
}

func header(sc trace.SpanContext) string {
	if !sc.IsValid() {
		return ""
	}
	flags := "00"
	if sc.IsSampled() {
		flags = "01"
	}
	return "00-" + sc.TraceID().String() + "-" + sc.SpanID().String() + "-" + flags
}

func classify(role string) (string, trace.SpanKind) {
	switch role {
	case "server", "http":
		return role, trace.SpanKindServer
	case "client", "attempt", "sql", "redis":
		return role, trace.SpanKindClient
	case "producer":
		return role, trace.SpanKindProducer
	case "consumer":
		return role, trace.SpanKindConsumer
	case "config":
		return role, trace.SpanKindInternal
	default:
		return "other", trace.SpanKindInternal
	}
}

func (b bridge) Start(ctx context.Context, role string) (context.Context, string, func(string)) {
	m := telemetry.Current(ctx)
	parent := header(trace.SpanContextFromContext(ctx))
	previous, _ := ctx.Value(propagated{}).(string)
	if m.Traceparent != "" && m.Traceparent != parent && (previous != m.Traceparent || parent == "") {
		ctx = trace.ContextWithRemoteSpanContext(ctx, remote(m.Traceparent))
		parent = m.Traceparent
	}
	name, kind := classify(role)
	ctx, span := b.tracer.Start(ctx, "hf."+name, trace.WithSpanKind(kind),
		trace.WithAttributes(attribute.String("hf.role", name), attribute.String("hf.request_id", m.RequestID)))
	m.Traceparent = header(span.SpanContext())
	ctx = context.WithValue(ctx, propagated{}, m.Traceparent)
	return telemetry.With(ctx, m), parent, func(outcome string) {
		if outcome == "ok" {
			span.SetStatus(codes.Ok, "")
		} else {
			span.SetStatus(codes.Error, "")
		}
		span.End()
	}
}
