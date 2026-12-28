package sentry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/telemetry"
)

func waitForSender(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("sender did not reach expected state")
		}
		runtime.Gosched()
	}
}

func TestSentrySendConcurrency(t *testing.T) {
	var calls atomic.Int32
	block := make(chan struct{})
	defer close(block)
	c := local(t, 3, func(http.ResponseWriter, *http.Request) {
		calls.Add(1)
		<-block
	})
	for _, n := range []int{0, 33} {
		if c.SetSendConcurrency(n) == nil {
			t.Fatalf("accepted concurrency %d", n)
		}
	}
	for _, n := range []int{1, 8, 16, 32, 2} {
		if err := c.SetSendConcurrency(n); err != nil {
			t.Fatal(err)
		}
	}
	for range 12 {
		c.Capture(t.Context(), telemetry.Fault{Kind: "error"})
	}
	waitForSender(t, func() bool { return calls.Load() == 2 })
	if c.SetSendConcurrency(1) == nil {
		t.Fatal("changed concurrency during delivery")
	}
	// Parallel senders share the same total budget as the default sender.
	if drops := c.DropStats(); drops.QueueFull != 8 {
		t.Fatalf("unexpected admission counts: %+v", drops)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.Shutdown(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	wait, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- c.Shutdown(wait) }()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if sent, dropped := c.Stats(); sent != 0 || dropped != 12 || c.DropStats().Canceled != 4 || calls.Load() != 2 {
		t.Fatalf("sent=%d dropped=%d calls=%d reasons=%+v", sent, dropped, calls.Load(), c.DropStats())
	}
}

func TestSentrySharedCooldown(t *testing.T) {
	for _, tc := range []struct {
		header, value string
		status        int
		sent          uint64
	}{
		{"Retry-After", "60", 429, 1},
		{"X-Sentry-Rate-Limits", "60:transaction", 202, 2},
	} {
		t.Run(tc.header, func(t *testing.T) {
			first, second := make(chan struct{}, 1), make(chan struct{}, 1)
			defer close(first)
			defer close(second)
			var calls atomic.Int32
			c := local(t, 4, func(w http.ResponseWriter, _ *http.Request) {
				switch calls.Add(1) {
				case 1:
					<-first
					w.Header().Set(tc.header, tc.value)
					w.WriteHeader(tc.status)
				case 2:
					<-second
					// A later, much shorter limit must not undo the first.
					w.Header().Set("X-Sentry-Rate-Limits", "0.000000001:error")
					w.WriteHeader(202)
				default:
					t.Error("sent during cooldown")
				}
			})
			if err := c.SetSendConcurrency(2); err != nil {
				t.Fatal(err)
			}
			capture := func() { c.Capture(t.Context(), telemetry.Fault{Kind: "error"}) }
			for range 3 {
				capture()
			}
			waitForSender(t, func() bool { return calls.Load() == 2 })
			first <- struct{}{}
			// The queued event is already blocked by the first response.
			waitForSender(t, func() bool { return c.DropStats().RateLimited == 3-tc.sent })
			second <- struct{}{}
			waitForSender(t, func() bool { sent, _ := c.Stats(); return sent == tc.sent })
			capture()
			if err := c.Shutdown(t.Context()); err != nil {
				t.Fatal(err)
			}
			if sent, dropped := c.Stats(); sent != tc.sent || dropped != 4-sent ||
				c.DropStats().RateLimited != dropped || calls.Load() != 2 {
				t.Fatalf("sent=%d dropped=%d calls=%d reasons=%+v", sent, dropped, calls.Load(), c.DropStats())
			}
		})
	}
}

func TestSentryConcurrentCheckIns(t *testing.T) {
	var count atomic.Int32
	c := local(t, 32, func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		var payload struct{ Status string }
		lines := bytes.Split(data, []byte{'\n'})
		if err != nil || len(lines) != 4 || json.Unmarshal(lines[2], &payload) != nil {
			t.Error("invalid check-in")
			return
		}
		n := count.Add(1)
		if n%2 == 1 && payload.Status != "in_progress" || n%2 == 0 && payload.Status != "ok" {
			t.Error("out-of-order check-in", n, payload.Status)
		}
	})
	if err := c.SetSendConcurrency(4); err != nil {
		t.Fatal(err)
	}
	for range 16 {
		c.Monitor(t.Context(), "hourly", func(context.Context) error { return nil })
	}
	if err := c.Shutdown(t.Context()); err != nil || count.Load() != 32 {
		t.Fatal(err, count.Load(), c.DropStats())
	}
}
