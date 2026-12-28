package sentry

import (
	"context"
	"log/slog"
	"math"
	"time"

	"github.com/hyperf/hyperf-go/src/telemetry"
)

func attr(value string) object {
	return object{"type": "string", "value": value}
}

// stream sends one bounded batch without attaching event-only fields.
func (c *Client) stream(ctx context.Context, kind string, role, outcome string, items ...object) {
	m := telemetry.Current(ctx)
	if !c.reserve(false) {
		return
	}
	if !m.Valid() {
		m = telemetry.Meta{}
	}
	traceID := ""
	if m.Traceparent != "" {
		traceID = m.Traceparent[3:35]
	} else {
		traceID = uuid()
	}
	now := time.Now().UTC()
	attrs := object{"sentry.environment": attr(c.environment), "sentry.release": attr(c.release)}
	if role != "" {
		attrs["hf.role"] = attr(role)
		attrs["hf.outcome"] = attr(outcome)
	}
	for _, item := range items {
		item["trace_id"] = traceID
		item["timestamp"] = now
		item["attributes"] = attrs
		if m.Traceparent != "" {
			item["span_id"] = m.Traceparent[36:52]
		}
	}
	mime := "application/vnd.sentry.items.log+json"
	if kind == "trace_metric" {
		mime = "application/vnd.sentry.items.trace-metric+json"
	}
	c.submit(object{"sent_at": now}, object{"type": kind, "item_count": len(items), "content_type": mime}, object{"items": items})
}

func logItem(level slog.Level, name string) object {
	lvl, severity := "info", 9
	switch {
	case level >= slog.LevelError:
		lvl, severity = "error", 17
	case level >= slog.LevelWarn:
		lvl, severity = "warn", 13
	case level < slog.LevelInfo:
		lvl, severity = "debug", 5
	}
	return object{"body": name, "level": lvl, "severity_number": severity}
}

// Log sends a fixed event name. Never use dynamic user input or error text.
func (c *Client) Log(ctx context.Context, level slog.Level, name string) {
	if !label.MatchString(name) {
		c.invalid()
		return
	}
	c.stream(ctx, "log", "", "", logItem(level, name))
}

// Count records a non-negative counter increment.
func (c *Client) Count(ctx context.Context, name string, delta int64) {
	if !label.MatchString(name) || delta < 0 {
		c.invalid()
		return
	}
	c.stream(ctx, "trace_metric", "", "", object{"type": "counter", "name": name, "value": delta})
}

// Gauge records an instantaneous measurement.
func (c *Client) Gauge(ctx context.Context, name string, value float64) {
	c.measure(ctx, "gauge", name, value)
}

// Distribution records a single sample, not a precomputed percentile.
func (c *Client) Distribution(ctx context.Context, name string, value float64) {
	c.measure(ctx, "distribution", name, value)
}

func (c *Client) measure(ctx context.Context, kind, name string, value float64) {
	if !label.MatchString(name) || math.IsNaN(value) || math.IsInf(value, 0) {
		c.invalid()
		return
	}
	c.stream(ctx, "trace_metric", "", "", object{"type": kind, "name": name, "value": value})
}

func (c *Client) observeStreams(ctx context.Context, span telemetry.CompletedSpan, logs, metrics bool) {
	role, outcome, level := op(span.Role), "ok", slog.LevelInfo
	if span.Outcome != "ok" {
		outcome, level = "error", slog.LevelError
	}
	if logs {
		c.stream(ctx, "log", role, outcome, logItem(level, "hf.operation"))
	}
	if metrics {
		c.stream(ctx, "trace_metric", role, outcome,
			object{"type": "counter", "name": "hf.operations", "value": 1},
			object{"type": "distribution", "name": "hf.duration", "value": max(span.Micros, 0), "unit": "microsecond"})
	}
}
