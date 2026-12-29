package discovery

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestNacosWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const (
			a     = `{"hosts":[{"ip":"127.0.0.1","port":8000,"healthy":true}]}`
			b     = `{"hosts":[{"ip":"127.0.0.1","port":8001,"healthy":true}]}`
			addrA = "http://127.0.0.1:8000"
			addrB = "http://127.0.0.1:8001"
		)
		pool := New()
		require(t, pool.SetMaxSnapshotAge(3*time.Second))
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		steps := []struct {
			delay               int // seconds since the last refresh and callback completed
			reply, urlBefore    string
			errBefore, reported error
		}{
			{0, a, "", ErrNoNodes, nil},
			{1, a, addrA, nil, nil},
			{1, "503", addrA, nil, ErrResponse},
			{1, `{"hosts":[null]}`, addrA, nil, ErrResponse}, // identical A renewed the list
			{2, "timeout", "", ErrStaleSnapshot, context.DeadlineExceeded},
			{4, `{"hosts":null}`, "", ErrStaleSnapshot, ErrResponse},
			{8, `{"hosts":[{}]}`, "", ErrStaleSnapshot, ErrResponse},
			{8, a, "", ErrStaleSnapshot, nil},
			{1, `{"hosts":[{"healthy":null}]}`, addrA, nil, ErrResponse},
			{1, "503", addrA, nil, ErrResponse},
			{2, `{"hosts":[]}`, "", ErrStaleSnapshot, nil},
			{1, "503", "", ErrNoNodes, ErrResponse},
			{1, b, "", ErrNoNodes, nil},
			{1, "503", addrB, nil, ErrResponse},
		}
		calls, last := 0, time.Now()
		var pending error
		client := &http.Client{Timeout: time.Second, Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if pending != nil || calls >= len(steps) {
				t.Errorf("unexpected request %d, missing callback %v", calls, pending)
				cancel()
				return nil, ctx.Err()
			}
			step := steps[calls]
			if elapsed := time.Since(last); elapsed != time.Duration(step.delay)*time.Second {
				t.Errorf("step %d: delay %s, want %ds", calls, elapsed, step.delay)
			}
			if n, err := pool.Next(); n.URL != step.urlBefore || !errors.Is(err, step.errBefore) {
				t.Errorf("step %d: node %v, error %v", calls, n, err)
			}
			calls++
			pending = step.reported
			status := http.StatusOK
			switch step.reply {
			case "timeout":
				<-r.Context().Done()
				return nil, r.Context().Err()
			case "503":
				status = http.StatusServiceUnavailable
			}
			time.Sleep(100 * time.Millisecond)
			last = time.Now()
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(step.reply))}, nil
		})}
		n, err := NewNacos(Config{Endpoint: "http://registry", Client: client})
		require(t, err)
		err = n.Watch(ctx, "orders", pool, time.Second, func(err error) {
			if pending == nil || !errors.Is(err, pending) {
				t.Fatalf("callback after request %d: %v, want %v", calls, err, pending)
			}
			pending = nil
			time.Sleep(100 * time.Millisecond)
			last = time.Now()
			if calls == len(steps) {
				cancel()
			}
		})
		if !errors.Is(err, context.Canceled) || calls != len(steps) || pending != nil || time.Since(last) != 0 {
			t.Fatalf("calls=%d pending=%v stop=%v delay=%s", calls, pending, err, time.Since(last))
		}
	})
}

func TestNacosWatchCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := New()
		calls := 0
		ready := false
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if !ready {
				t.Fatal("unexpected request before successful preflight")
			}
			calls++
			if calls == 1 {
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
		})}
		n, err := NewNacos(Config{Endpoint: "http://registry", Client: client})
		require(t, err)
		for _, tc := range []struct {
			n        *Nacos
			name     string
			pool     *Pool
			interval time.Duration
		}{
			{nil, "orders", pool, time.Second},
			{&Nacos{}, "orders", pool, time.Second},
			{n, "/", pool, time.Second},
			{n, "orders", nil, time.Second},
			{n, "orders", pool, time.Millisecond - 1},
			{n, "orders", pool, math.MaxInt64/8 + 1},
		} {
			if err := tc.n.Watch(t.Context(), tc.name, tc.pool, tc.interval, nil); !errors.Is(err, ErrInvalid) {
				t.Fatalf("accepted %+v: %v", tc, err)
			}
		}
		onError := func(e error) { t.Fatalf("reported caller cancellation: %v", e) }
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		for _, interval := range []time.Duration{time.Millisecond, math.MaxInt64 / 8} {
			if err := n.Watch(ctx, "orders", pool, interval, onError); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		}
		// The first deadline interrupts HTTP, the second interrupts retry backoff.
		ready = true
		for i, cb := range []func(error){onError, nil} {
			start := time.Now()
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			err := n.Watch(ctx, "orders", pool, time.Minute, cb)
			cancel()
			if !errors.Is(err, context.DeadlineExceeded) || calls != i+1 || time.Since(start) != time.Second {
				t.Fatal(err, calls, time.Since(start))
			}
		}
	})
}
