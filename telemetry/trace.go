// Package telemetry carries a validated subset of W3C trace context. It retains
// bounded, sampled spans and counts all calls, including unsampled requests.
package telemetry

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Meta struct {
	RequestID   string `json:"request_id,omitempty"`
	Traceparent string `json:"traceparent,omitempty"`
	DeadlineMS  int64  `json:"deadline_ms,omitempty"`
}

var parentPattern = regexp.MustCompile("^00-[a-f0-9]{32}-[a-f0-9]{16}-0[01]$")
var requestPattern = regexp.MustCompile("^[a-zA-Z0-9._:-]{1,128}$")

func (m Meta) Valid() bool {
	p := m.Traceparent
	return m.DeadlineMS >= 0 && (m.RequestID == "" || requestPattern.MatchString(m.RequestID)) && (p == "" || parentPattern.MatchString(p) && strings.Trim(p[3:35], "0") != "" && strings.Trim(p[36:52], "0") != "")
}

type key struct{}

func Current(ctx context.Context) Meta                 { m, _ := ctx.Value(key{}).(Meta); return m }
func With(ctx context.Context, m Meta) context.Context { return context.WithValue(ctx, key{}, m) }
func generate(n int) string {
	b := make([]byte, n)
	for {
		rand.Read(b)
		s := hex.EncodeToString(b)
		if strings.Trim(s, "0") != "" {
			return s
		}
	}
}

type Span struct {
	Role    string `json:"role"`
	Method  string `json:"method"`
	ID      string `json:"request_id"`
	Trace   string `json:"trace"`
	Parent  string `json:"parent"`
	Outcome string `json:"outcome"`
	Micros  int64  `json:"micros"`
}
type Stats struct {
	Calls  uint64 `json:"calls"`
	Errors uint64 `json:"errors"`
	// Cumulative request duration buckets: <=1ms, <=10ms, <=100ms, <=1s, all.
	Buckets [5]uint64 `json:"duration_us"`
	Spans   []Span    `json:"spans"`
}

// CompletedSpan is sent to observers for every operation, including unsampled ones.
type CompletedSpan struct {
	Span
	Start time.Time
}

// Tracer starts a span using Current(ctx) and returns a child carrying
// its traceparent, the actual parent traceparent and a completion callback.
type Tracer interface {
	Start(ctx context.Context, role string) (context.Context, string, func(string))
}

type Recorder struct {
	tracer      Tracer
	observers   []func(context.Context, CompletedSpan)
	totalMicros uint64
	mu          sync.Mutex
	stats       Stats
	next        int
}

// NewRecorder creates an independent recorder. Observers run synchronously
// outside the statistics lock and must support concurrent callers.
func NewRecorder(observers ...func(context.Context, CompletedSpan)) *Recorder {
	return NewTracingRecorder(nil, observers...)
}

// NewTracingRecorder borrows a tracer for span IDs, propagation and export.
func NewTracingRecorder(t Tracer, observers ...func(context.Context, CompletedSpan)) *Recorder {
	return &Recorder{tracer: t, observers: append([]func(context.Context, CompletedSpan){}, observers...)}
}

func (r *Recorder) Snapshot() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.stats
	s.Spans = append(append([]Span{}, s.Spans[r.next:]...), s.Spans[:r.next]...)
	return s
}

// Begin generates a child span. The caller finishes once, even on error.
// A nil Recorder still propagates context, but stores nothing.
func (r *Recorder) Begin(ctx context.Context, role, method string) (context.Context, func(string)) {
	m := Current(ctx)
	if !m.Valid() {
		m = Meta{}
	}
	if m.RequestID == "" {
		m.RequestID = generate(16)
	}
	if deadline, ok := ctx.Deadline(); ok {
		m.DeadlineMS = deadline.UnixMilli()
	}
	parent := m.Traceparent
	start := time.Now()
	var done func(string)
	if r != nil && r.tracer != nil {
		ctx, parent, done = r.tracer.Start(With(ctx, m), role)
		m.Traceparent = Current(ctx).Traceparent
	} else if parent == "" {
		m.Traceparent = "00-" + generate(16) + "-" + generate(8) + "-01"
	} else {
		m.Traceparent = parent[:36] + generate(8) + parent[52:]
	}
	child := With(ctx, m)
	var once sync.Once
	return child, func(outcome string) {
		if r == nil {
			return
		}
		once.Do(func() {
			elapsed := time.Since(start)
			s := Span{role, method, m.RequestID, m.Traceparent, parent, outcome, elapsed.Microseconds()}
			r.record(s, elapsed)
			if done != nil {
				done(outcome)
			}
			for _, observe := range r.observers {
				if observe != nil {
					observeSafely(observe, child, CompletedSpan{Span: s, Start: start})
				}
			}
		})
	}
}

// A faulty optional observer must not change a business result.
func observeSafely(observe func(context.Context, CompletedSpan), ctx context.Context, s CompletedSpan) {
	defer func() { recover() }()
	observe(ctx, s)
}

func (r *Recorder) record(s Span, elapsed time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats.Calls++
	r.totalMicros += uint64(s.Micros)
	if s.Outcome != "ok" {
		r.stats.Errors++
	}
	for i, b := range []time.Duration{time.Millisecond, 10 * time.Millisecond, 100 * time.Millisecond, time.Second} {
		if elapsed <= b {
			r.stats.Buckets[i]++
		}
	}
	r.stats.Buckets[4]++
	if !strings.HasSuffix(s.Trace, "-01") {
		return
	}
	if len(r.stats.Spans) < 128 {
		r.stats.Spans = append(r.stats.Spans, s)
	} else {
		r.stats.Spans[r.next] = s
		r.next = (r.next + 1) % 128
	}
}
