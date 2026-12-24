// Package otlp sends a restricted projection of sampled Hyperf Go spans over
// OTLP/HTTP JSON. Give the exporter to an OpenTelemetry batch span processor.
package otlp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

var _ sdktrace.SpanExporter = (*Exporter)(nil)
var errEndpoint = errors.New("otlp: expected HTTPS or loopback HTTP endpoint with a trace path")
var errResponse = errors.New("otlp: invalid collector response")

// Exporter supports concurrent batches. Construct it with New and do not copy it.
type Exporter struct {
	endpoint  string
	transport *http.Transport
	mu        sync.Mutex
	closed    bool
	active    int
	done      chan struct{}
}

// New takes a complete trace URL, usually ending in /v1/traces. Plain HTTP
// requires a numeric loopback IP. Requests go directly to the given URL.
func New(endpoint string) (*Exporter, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(endpoint, "#") || u.Path == "" || u.Path == "/" || strings.HasSuffix(u.Host, ":") {
		return nil, errEndpoint
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback()) {
		return nil, errEndpoint
	}
	if p := u.Port(); p != "" {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || n == 0 {
			return nil, errEndpoint
		}
	}
	return &Exporter{endpoint: u.String(), done: make(chan struct{}), transport: &http.Transport{
		ForceAttemptHTTP2: true, IdleConnTimeout: 30 * time.Second, MaxConnsPerHost: 4,
		MaxResponseHeaderBytes: 64 << 10,
	}}, nil
}

// Shutdown refuses new work and waits for accepted batches. A caller that
// timed out can call Shutdown again. The final sender also releases idle sockets.
func (e *Exporter) Shutdown(ctx context.Context) error {
	e.mu.Lock()
	if e.done == nil {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	e.finishLocked()
	e.mu.Unlock()
	select {
	case <-e.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *Exporter) finishLocked() {
	if e.closed && e.active == 0 && e.transport != nil {
		e.transport.CloseIdleConnections()
		e.transport = nil
		close(e.done)
	}
}

// ExportSpans uses at most three attempts within the caller's budget or
// five seconds, whichever expires first. A partial rejection is never replayed.
func (e *Exporter) ExportSpans(ctx context.Context, batch []sdktrace.ReadOnlySpan) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	e.mu.Lock()
	if e.closed || e.transport == nil {
		e.mu.Unlock()
		return errors.New("otlp: exporter is closed or uninitialized")
	}
	e.active++
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.active--
		e.finishLocked()
		e.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body, err := encode(ctx, batch)
	if err != nil || len(body) == 0 {
		return err
	}
	for attempt := 0; ; attempt++ {
		retry, after, err := e.send(ctx, body)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !retry || attempt == 2 {
			return err
		}
		base := (100 * time.Millisecond) << attempt
		delay := max(after, base+rand.N(base))
		if deadline, _ := ctx.Deadline(); time.Until(deadline) <= delay {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

func retryAfter(value string) time.Duration {
	if seconds, err := strconv.ParseUint(value, 10, 64); err == nil {
		return time.Duration(min(seconds, 5)) * time.Second
	}
	if d, err := http.ParseTime(value); err == nil {
		return time.Until(d)
	}
	return 0
}

func (e *Exporter) send(ctx context.Context, b []byte) (bool, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(b))
	if err != nil {
		return false, 0, errEndpoint
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	// RoundTrip never follows redirects. Keep raw URLs, transport errors and
	// arbitrary collector diagnostics out of the SDK error handler.
	res, err := e.transport.RoundTrip(req)
	if err != nil {
		return true, 0, errors.New("otlp: collector transport failure")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		retry := res.StatusCode == 429 || res.StatusCode == 502 || res.StatusCode == 503 || res.StatusCode == 504
		return retry, retryAfter(res.Header.Get("Retry-After")), fmt.Errorf("otlp: collector HTTP %d", res.StatusCode)
	}
	media, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return false, 0, errResponse
	}
	const maxResponse = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil || len(raw) > maxResponse {
		return false, 0, errResponse
	}
	var reply *struct {
		Partial *struct {
			Rejected json.Number `json:"rejectedSpans"`
			Message  string      `json:"errorMessage"`
		} `json:"partialSuccess"`
	}
	if json.Unmarshal(raw, &reply) != nil || reply == nil {
		return false, 0, errResponse
	}
	if partial := reply.Partial; partial != nil && partial.Rejected != "" {
		n, err := partial.Rejected.Int64()
		if err != nil || n < 0 {
			return false, 0, errResponse
		}
		if n > 0 {
			return false, 0, fmt.Errorf("otlp: collector rejected %d spans", n)
		}
	}
	return false, 0, nil
}
