package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/governance"
	"github.com/hyperf/hf/telemetry"
)

type probeTransport func(*http.Request) (*http.Response, error)

func (f probeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	return f(r)
}

func TestPoolHalfOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool, _ := discovery.NewResilient(1, 2*time.Second)
		if err := pool.Replace([]discovery.Node{{URL: "http://pricing/rpc"}}); err != nil {
			t.Fatal(err)
		}
		breaker, _ := governance.NewBreaker(1, time.Second)
		c := Client{Timeout: 5 * time.Second, Policy: governance.Policy{Breaker: breaker}}
		ctx := telemetry.With(t.Context(), telemetry.Meta{RequestID: "ping"})
		call := func() error {
			_, err := c.CallWithPool(ctx, Call{Method: "/echo", Params: lookup{}}, pool, nil)
			return err
		}
		calls := 0
		release := make(chan struct{})
		c.Transport = probeTransport(func(*http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
			}
			<-release
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":"ping","result":{"id":"42","limit":1}}`))}, nil
		})
		if err := call(); err != HTTPError(503) {
			t.Fatal(err)
		}
		if err := call(); err != governance.ErrOpen {
			t.Fatal("expected open circuit", err)
		}
		time.Sleep(time.Second)
		// The circuit admits a probe before the only node is eligible.
		if err := call(); err != discovery.ErrNoNodes || calls != 1 {
			t.Fatal("empty probe", err, calls)
		}
		time.Sleep(time.Second)
		done := make(chan error, 1)
		go func() { done <- call() }()
		synctest.Wait()
		other := call()
		close(release)
		if err := <-done; err != nil || other != governance.ErrOpen || calls != 2 {
			t.Fatal("only one half-open probe allowed", err, other, calls)
		}
		if err := call(); err != nil || calls != 3 {
			t.Fatal("probe did not restore service", err, calls)
		}
	})
}

func TestTypedPoolFailover(t *testing.T) {
	input := lookup{"42", 2}
	ctx := telemetry.With(t.Context(), telemetry.Meta{RequestID: "order-42"})
	for _, safe := range []bool{false, true} {
		t.Run(fmt.Sprintf("idempotent=%t", safe), func(t *testing.T) {
			var a, b atomic.Int32
			var deadline atomic.Int64
			peer := func(count *atomic.Int32, status int) string {
				s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					count.Add(1)
					var req struct {
						ID      string
						Params  lookup
						Context telemetry.Meta
					}
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Params != input ||
						req.ID != "order-42" || req.Context.RequestID != req.ID || r.Header.Get("X-Request-ID") != req.ID {
						t.Error("request changed", req, err)
					}
					deadline.CompareAndSwap(0, req.Context.DeadlineMS)
					if req.Context.DeadlineMS <= 0 || deadline.Load() != req.Context.DeadlineMS {
						t.Error("deadline changed", req.Context)
					}
					w.WriteHeader(status)
					if status == 200 {
						fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%q,"result":{"id":"42","limit":2}}`, req.ID)
					}
				}))
				t.Cleanup(s.Close)
				return s.URL
			}
			first, second := peer(&a, 503), peer(&b, 200)
			pool, _ := discovery.NewResilient(1, time.Minute)
			if err := pool.Replace([]discovery.Node{{URL: first, Weight: 5}, {URL: second}}); err != nil {
				t.Fatal(err)
			}
			breaker, _ := governance.NewWindowBreaker(1, time.Minute, time.Minute)
			c := Client{Timeout: 5 * time.Second, Recorder: telemetry.NewRecorder(), Policy: governance.Policy{Attempts: 2, Breaker: breaker}}
			c.Next = func() (string, error) { panic("unexpected fallback to Next") }
			var retried int
			value, err := InvokeWithPool[lookup, lookup](ctx, &c, "/echo", input, safe, pool, func(i int) time.Duration {
				retried = i
				return 5 * time.Millisecond
			})
			if !safe {
				if err != HTTPError(503) || value != (lookup{}) || a.Load() != 1 || b.Load() != 0 || retried != 0 {
					t.Fatal("write replayed", value, err, a.Load(), b.Load(), retried)
				}
				return
			}
			if err != nil || value != input || a.Load() != 1 || b.Load() != 1 || retried != 1 {
				t.Fatal("read failover", value, err, a.Load(), b.Load(), retried)
			}
			spans := c.Recorder.Snapshot().Spans
			if len(spans) != 3 || spans[2].Role != "client" || spans[2].Outcome != "ok" || spans[0].Outcome != "error" || spans[1].Outcome != "ok" ||
				spans[0].Parent != spans[2].Trace || spans[1].Parent != spans[2].Trace {
				t.Fatal(spans)
			}
			deadline.Store(0)
			if got, err := InvokeWithPool[lookup, lookup](ctx, &c, "/echo", input, true, pool, nil); err != nil || got != input || b.Load() != 2 || a.Load() != 1 {
				t.Fatal("recovered read tripped service breaker or lost ejection", got, err, a.Load(), b.Load())
			}
		})
	}
}

func TestTypedPoolProtocol(t *testing.T) {
	input := lookup{"42", 2}
	const result = `"result":{"id":"42","limit":2}`
	for _, tc := range []struct{ name, fields string }{
		{"type", `"id":"ping","result":{"id":"42","limit":"2"}`},
		{"id", `"id":"other",` + result},
		{"business", `"id":"ping","error":{"code":404,"message":"absent"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fields := tc.fields
				if calls.Add(1) > 1 {
					fields = `"id":"ping",` + result
				}
				fmt.Fprintf(w, `{"jsonrpc":"2.0",%s}`, fields)
			}))
			defer s.Close()
			pool, _ := discovery.NewResilient(1, time.Minute)
			if err := pool.Replace([]discovery.Node{{URL: s.URL}}); err != nil {
				t.Fatal(err)
			}
			breaker, _ := governance.NewBreaker(1, time.Minute)
			c := Client{Timeout: 5 * time.Second, Recorder: telemetry.NewRecorder(), Policy: governance.Policy{Attempts: 2, Breaker: breaker}}
			call := func() (lookup, error) {
				ctx := telemetry.With(t.Context(), telemetry.Meta{RequestID: "ping"})
				return InvokeWithPool[lookup, lookup](ctx, &c, "/echo", input, true, pool, nil)
			}
			value, err := call()
			if stats := c.Recorder.Snapshot(); value != (lookup{}) || calls.Load() != 1 || stats.Calls != 2 || stats.Errors != 2 {
				t.Fatal("invalid reply escaped or retried", value, err, calls.Load(), stats)
			}
			if tc.name == "business" {
				var failure *Error
				if !errors.As(err, &failure) || failure.Code != 404 || failure.Message != "absent" {
					t.Fatal(err)
				}
				if got, err := call(); err != nil || got != input || calls.Load() != 2 {
					t.Fatal("business error affected health", got, err)
				}
				return
			}
			if _, next := pool.Next(); err != ErrProtocol || next != discovery.ErrNoNodes {
				t.Fatal("protocol failure did not eject node", err, next)
			}
			if _, err = call(); err != governance.ErrOpen || calls.Load() != 1 {
				t.Fatal("protocol failure did not trip circuit", err, calls.Load())
			}
		})
	}
}

func TestTypedPoolAdmission(t *testing.T) {
	for _, mode := range []string{"cancel", "quota", "rejoin", "empty"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pool, _ := discovery.NewResilient(1, time.Minute)
				replace := func(nodes ...discovery.Node) {
					t.Helper()
					if err := pool.Replace(nodes); err != nil {
						t.Fatal(err)
					}
				}
				node := discovery.Node{URL: "http://pricing/rpc"}
				breaker, _ := governance.NewBreaker(1, time.Minute)
				c := Client{Timeout: 5 * time.Second, Policy: governance.Policy{Attempts: 2, Breaker: breaker, Backoff: time.Second}}
				ctx := telemetry.With(t.Context(), telemetry.Meta{RequestID: "ping"})
				input := lookup{"42", 1}
				invoke := func(ctx context.Context, pool *discovery.Pool) error {
					_, err := InvokeWithPool[lookup, lookup](ctx, &c, "/echo", input, true, pool, nil)
					return err
				}
				var calls int
				c.Transport = probeTransport(func(*http.Request) (*http.Response, error) {
					calls++
					if calls == 1 {
						if mode == "rejoin" {
							// The first attempt completes after a different
							// instance has taken over the same URL.
							replace()
							replace(node)
						}
						return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":"ping","result":{"id":"42","limit":1}}`))}, nil
				})
				if err := invoke(ctx, nil); err != discovery.ErrInvalid {
					t.Fatal("nil pool", err)
				}
				if mode == "empty" {
					// With an explicit classification, the policy can opt in
					// to counting a discovery failure against the service.
					c.Policy.CountsFailure = func(err error) bool { return err == discovery.ErrNoNodes }
					if err := invoke(ctx, pool); err != discovery.ErrNoNodes {
						t.Fatal(err)
					}
					replace(node)
					if err := invoke(ctx, pool); err != governance.ErrOpen || calls != 0 {
						t.Fatal("explicit classification ignored", err, calls)
					}
					return
				}
				replace(node)
				if mode == "rejoin" {
					if err := invoke(ctx, pool); err != nil || calls != 2 {
						t.Fatal("late report affected replacement", err, calls)
					}
					return
				}
				request, cancel := context.WithCancel(ctx)
				defer cancel()
				want := context.Canceled
				if mode == "quota" {
					c.Policy.Bucket, _ = governance.NewBucket(0.5, 1)
					want = governance.ErrLimited
				} else {
					time.AfterFunc(time.Millisecond, cancel)
				}
				if err := invoke(request, pool); err != want || calls != 1 {
					t.Fatal("retry not suppressed", err, calls)
				}
				if _, err := pool.Next(); err != discovery.ErrNoNodes {
					t.Fatal("first failure not reported", err)
				}
				replace(discovery.Node{URL: "http://healthy/rpc"})
				time.Sleep(2 * time.Second)
				if err := invoke(ctx, pool); err != nil || calls != 2 {
					t.Fatal("local interruption tripped breaker", err, calls)
				}
			})
		})
	}
}
