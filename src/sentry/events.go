package sentry

import (
	"context"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/hyperf/hyperf-go/src/telemetry"
)

type key struct{}

type transaction struct {
	mu     sync.Mutex
	client *Client
	parent string
	spans  []object
	crumbs []object
	closed bool
}

func op(role string) string {
	switch role {
	case "http", "server", "client", "attempt", "sql", "redis", "producer", "consumer", "config":
		return role
	}
	return "other"
}

func status(ok bool) string {
	if ok {
		return "ok"
	}
	return "internal_error"
}

func traceContext(m telemetry.Meta) object {
	out := object{}
	if m.Valid() && m.Traceparent != "" {
		p := m.Traceparent
		out["trace"] = object{"type": "trace", "trace_id": p[3:35], "span_id": p[36:52]}
	}
	return out
}

// Observe attaches completed child operations to the current transaction.
// Descriptions and SQL, URLs, request bodies and error text are never copied.
func (c *Client) Observe(ctx context.Context, s telemetry.CompletedSpan) {
	tx, _ := ctx.Value(key{}).(*transaction)
	if tx == nil || tx.client != c || s.Trace == "" || !(telemetry.Meta{Traceparent: s.Trace}).Valid() ||
		s.Trace[:35] != tx.parent[:35] || s.Trace == tx.parent || s.Parent == "" ||
		!(telemetry.Meta{Traceparent: s.Parent}).Valid() || s.Parent[:35] != tx.parent[:35] {
		return
	}
	tx.mu.Lock()
	defer tx.mu.Unlock()
	if tx.closed {
		return
	}
	end := s.Start.Add(time.Duration(s.Micros) * time.Microsecond).UTC()
	role := op(s.Role)
	result := status(s.Outcome == "ok")
	if len(tx.crumbs) == 32 {
		tx.crumbs = tx.crumbs[1:]
	}
	tx.crumbs = append(tx.crumbs, object{"timestamp": end, "category": role, "message": result})
	if len(tx.spans) < 128 && tx.parent[54] == '1' {
		tx.spans = append(tx.spans, object{
			"trace_id":        s.Trace[3:35],
			"span_id":         s.Trace[36:52],
			"parent_span_id":  s.Parent[36:52],
			"op":              role,
			"status":          result,
			"start_timestamp": s.Start.UTC(),
			"timestamp":       end,
		})
	}
}

// Transaction uses the active Hyperf span as its root. Use a fixed operation
// name, never a URL or an ID. Unsampled calls still supply local breadcrumbs.
func (c *Client) Transaction(ctx context.Context, name string, run func(context.Context) error) error {
	if !label.MatchString(name) {
		return run(ctx)
	}
	return c.transaction(ctx, transactionInfo{name: name, op: "operation"}, run)
}

type transactionInfo struct {
	name, op, method string
}

var httpRoute = regexp.MustCompile(`^/[a-zA-Z0-9._~:/{}-]{0,199}$`)
var httpMethod = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,31}$`)

// Only the router's template is eligible. Never substitute the request URL,
// even for a miss or a template outside the bounded set of safe characters.
func (c *Client) httpTransaction(ctx context.Context, method, pattern string, run func(context.Context) error) error {
	info := transactionInfo{name: "http.server", op: "http.server"}
	if httpRoute.MatchString(pattern) && httpMethod.MatchString(method) {
		info.name, info.method = pattern, method
	}
	return c.transaction(ctx, info, run)
}

func (c *Client) transaction(ctx context.Context, info transactionInfo, run func(context.Context) error) error {
	m := telemetry.Current(ctx)
	if !m.Valid() || m.Traceparent == "" {
		return run(ctx)
	}
	start := time.Now().UTC()
	tx := &transaction{client: c, parent: m.Traceparent, spans: []object{}}
	ok := false
	defer func() {
		tx.mu.Lock()
		tx.closed = true
		spans := tx.spans
		tx.mu.Unlock()
		if m.Traceparent[54] != '1' || !c.reserve(false) {
			return
		}
		contexts := traceContext(m)
		trace := contexts["trace"].(object)
		trace["op"] = info.op
		trace["status"] = status(ok)
		event := object{
			"type":            "transaction",
			"transaction":     info.name,
			"contexts":        contexts,
			"spans":           spans,
			"start_timestamp": start,
			"timestamp":       time.Now().UTC(),
		}
		if info.method != "" {
			event["request"] = object{"method": info.method}
			event["transaction_info"] = object{"source": "route"}
		}
		if info.op == "operation" {
			event["tags"] = object{"request_id": m.RequestID}
		}
		c.encode("transaction", event)
	}()
	err := run(context.WithValue(ctx, key{}, tx))
	ok = err == nil
	return err
}

// Capture implements the reporting callback for telemetry.NewReportingSignals.
// Returned errors carry the capture site. Panic stacks also retain the fault site.
func (c *Client) Capture(ctx context.Context, f telemetry.Fault) {
	c.CaptureError(ctx, f, nil)
}

// CaptureError reports a fault from telemetry.NewErrorReportingSignals.
// The error is only inspected synchronously, never queued or serialized.
func (c *Client) CaptureError(ctx context.Context, f telemetry.Fault, err error) {
	if !f.Meta.Valid() || !slices.Contains([]string{"panic", "error", "timeout", "permanent"}, f.Kind) {
		c.invalid()
		return
	}
	d := c.diagnostics.Load()
	value := f.Kind
	if err != nil && f.Kind != "panic" {
		value = d.summary(err, f.Kind)
		if pcs, typ := origin(err); len(pcs) != 0 {
			f.Stack, f.Type = pcs, typ
		}
	}
	typ := f.Type
	if !label.MatchString(typ) {
		typ = "failure"
	}
	role := op(f.Role)
	exception := object{"type": typ, "value": value}
	if len(f.Stack) > 0 {
		var frames []object
		it := runtime.CallersFrames(f.Stack[:min(32, len(f.Stack))])
		for {
			frame, more := it.Next()
			if frame.File != "" && frame.Function != "" {
				entry := object{"filename": filepath.Base(frame.File), "function": frame.Function, "lineno": frame.Line}
				if d != nil && len(d.InAppPrefixes) > 0 {
					entry["in_app"] = d.inApp(frame.Function)
				}
				frames = append(frames, entry)
			}
			if !more {
				break
			}
		}
		slices.Reverse(frames)
		exception["stacktrace"] = object{"frames": frames}
	}
	event := object{
		"timestamp":   time.Now().UTC(),
		"level":       "error",
		"contexts":    traceContext(f.Meta),
		"tags":        object{"role": role, "kind": f.Kind, "request_id": f.Meta.RequestID},
		"exception":   object{"values": []object{exception}},
		"fingerprint": []string{"{{ default }}", role, f.Kind, typ},
	}
	if tx, _ := ctx.Value(key{}).(*transaction); tx != nil && tx.client == c &&
		f.Meta.Traceparent != "" && tx.parent[:35] == f.Meta.Traceparent[:35] {
		tx.mu.Lock()
		if len(tx.crumbs) > 0 {
			event["breadcrumbs"] = object{"values": slices.Clone(tx.crumbs)}
		}
		tx.mu.Unlock()
	}
	c.enqueue("event", event)
}

var slug = regexp.MustCompile("^[A-Za-z0-9_-]{1,50}$")

// Monitor sends a pair of check-ins for an existing cron monitor. A panic
// marks the run failed and continues unwinding. Invalid slugs bypass reporting.
func (c *Client) Monitor(ctx context.Context, name string, run func(context.Context) error) error {
	if !slug.MatchString(name) {
		return run(ctx)
	}
	id, start := uuid(), time.Now()
	contexts := traceContext(telemetry.Current(ctx))
	c.enqueue("check_in", object{"monitor_slug": name, "check_in_id": id, "status": "in_progress", "contexts": contexts})
	result := "error"
	defer func() {
		c.enqueue("check_in", object{
			"monitor_slug": name,
			"check_in_id":  id,
			"status":       result,
			"duration":     time.Since(start).Seconds(),
			"contexts":     contexts,
		})
	}()
	err := run(ctx)
	if err == nil {
		result = "ok"
	}
	return err
}
