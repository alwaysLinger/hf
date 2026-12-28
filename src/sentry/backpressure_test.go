package sentry

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/telemetry"
)

func TestSentryTransactionFlood(t *testing.T) {
	for _, capacity := range []int{1, 256} {
		t.Run(strconv.Itoa(capacity), func(t *testing.T) {
			started, gate := make(chan struct{}), make(chan struct{})
			resume := sync.OnceFunc(func() { close(gate) })
			defer resume()
			var received []string
			var mu sync.Mutex
			c := local(t, capacity, func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				fields := bytes.SplitN(body, []byte{'\n'}, 3)
				var item struct{ Type string }
				if err != nil || len(fields) != 3 || json.Unmarshal(fields[1], &item) != nil {
					t.Error("invalid envelope")
					return
				}
				mu.Lock()
				received = append(received, item.Type)
				if len(received) == 1 {
					close(started)
				}
				mu.Unlock()
				<-gate
				w.WriteHeader(http.StatusAccepted)
			})
			ctx := telemetry.With(t.Context(), telemetry.Meta{Traceparent: parent[:54] + "1"})
			run := func(context.Context) error { return nil }
			c.Transaction(ctx, "orders", run)
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("first transaction never reached the receiver")
			}
			// One in flight, followed by a burst exceeding the configured queue.
			for range capacity + 9 {
				c.Transaction(ctx, "orders", run)
			}
			// An out-of-range child timestamp would fail JSON encoding.
			// The saturated transaction must be rejected before reaching it.
			c.Transaction(ctx, "orders", func(work context.Context) error {
				trace := telemetry.Current(work).Traceparent
				c.Observe(work, telemetry.CompletedSpan{
					Span:  telemetry.Span{Parent: trace, Trace: trace[:36] + "3333333333333333-01"},
					Start: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC),
				})
				return nil
			})
			if got := c.DropStats(); got != (DropStats{QueueFull: 11}) {
				t.Fatal(got)
			}
			c.Capture(ctx, telemetry.Fault{Kind: "error", Role: "http"})
			resume()
			if err := c.Shutdown(t.Context()); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if s, d := c.Stats(); s != uint64(capacity+1) || d != 11 || len(received) != capacity+1 || received[capacity] != "event" {
				t.Fatalf("transaction flood displaced the exception: sent=%d dropped=%d received=%d", s, d, len(received))
			}
		})
	}
}

// Serialization failures must release their reservations immediately.
func TestSentryDropStats(t *testing.T) {
	c := local(t, 1, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	c.Capture(t.Context(), telemetry.Fault{Kind: "invalid"})
	c.enqueue("event", object{"bad": make(chan int)})
	c.enqueue("event", object{"oversize": strings.Repeat("x", 256<<10)})
	c.Capture(t.Context(), telemetry.Fault{Kind: "error"})
	if err := c.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	c.Capture(t.Context(), telemetry.Fault{Kind: "error"})
	if err := c.SetSendConcurrency(1); err == nil {
		t.Fatal("reconfigured a closed client")
	}
	want := DropStats{Invalid: 1, Encoding: 2, Rejected: 1, Closed: 1}
	if sent, lost := c.Stats(); sent != 0 || lost != 5 || c.DropStats() != want {
		t.Fatal(sent, lost, c.DropStats())
	}
}

func TestSentryShutdownDuringEncoding(t *testing.T) {
	for _, fail := range []bool{false, true} {
		c := local(t, 1, func(http.ResponseWriter, *http.Request) { t.Error("canceled request reached server") })
		if !c.reserve(false) {
			t.Fatal("reservation failed")
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := c.Shutdown(ctx); err != context.Canceled {
			t.Fatal(err)
		}
		payload := object{}
		want := DropStats{Canceled: 1}
		if fail {
			payload["invalid"] = make(chan int)
			want = DropStats{Encoding: 1}
		}
		c.encode("transaction", payload)
		if err := c.Shutdown(t.Context()); err != nil || c.DropStats() != want {
			t.Fatal(err, c.DropStats())
		}
	}
}

func TestSentryConcurrentAccounting(t *testing.T) {
	var received atomic.Uint64
	c := local(t, 16, func(http.ResponseWriter, *http.Request) { received.Add(1) })
	if err := c.SetSendConcurrency(4); err != nil {
		t.Fatal(err)
	}
	ctx := telemetry.With(t.Context(), telemetry.Meta{Traceparent: parent[:54] + "1"})
	var wg sync.WaitGroup
	var calls atomic.Uint64
	for range 64 {
		wg.Go(func() {
			for range 100 {
				c.Transaction(ctx, "checkout", func(context.Context) error { calls.Add(1); return nil })
			}
		})
	}
	wg.Wait()
	if err := c.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	s, d := c.Stats()
	if s == 0 || s != received.Load() || s+d != 6400 || calls.Load() != 6400 || c.DropStats() != (DropStats{QueueFull: d}) {
		t.Fatal(s, d, received.Load(), calls.Load(), c.DropStats())
	}
}

func TestSentryTransportFailure(t *testing.T) {
	c := local(t, 1, func(w http.ResponseWriter, r *http.Request) {
		// Close the connection without returning HTTP headers.
		panic(http.ErrAbortHandler)
	})
	c.Capture(t.Context(), telemetry.Fault{Kind: "error"})
	if err := c.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s, d := c.Stats(); s != 0 || d != 1 || c.DropStats() != (DropStats{Transport: 1}) {
		t.Fatal(s, d, c.DropStats())
	}
}
