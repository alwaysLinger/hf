package rpc

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/governance"
	"github.com/hyperf/hf/telemetry"
)

func TestRPCDeadlineInFlight(t *testing.T) {
	for _, status := range []int{200, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const budget, cooldown = 200 * time.Millisecond, 250 * time.Millisecond
				pool, _ := discovery.NewResilient(1, cooldown)
				if err := pool.Replace([]discovery.Node{{URL: "http://peer.invalid/rpc"}}); err != nil {
					t.Fatal(err)
				}
				breaker, _ := governance.NewBreaker(1, cooldown)
				c := Client{
					Timeout:  time.Second,
					Recorder: telemetry.NewRecorder(),
					Policy:   governance.Policy{Attempts: 2, Breaker: breaker},
				}
				var calls int
				c.Transport = probeTransport(func(r *http.Request) (*http.Response, error) {
					calls++
					var body io.Reader = strings.NewReader(`{"jsonrpc":"2.0","id":"ping","result":731}`)
					if calls == 1 {
						// Expire while waiting for headers or reading a valid body.
						if status == 503 {
							time.Sleep(budget)
							unexpected := drainReader(func([]byte) (int, error) {
								t.Error("read after deadline")
								return 0, io.EOF
							})
							return &http.Response{StatusCode: 503, Body: io.NopCloser(unexpected)}, nil
						}
						body = io.MultiReader(drainReader(func([]byte) (int, error) {
							time.Sleep(budget)
							return 0, io.EOF
						}), body)
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
				})
				call := func(ctx context.Context) error {
					_, err := c.CallWithPool(ctx, Call{Method: "/echo", Params: lookup{}, Idempotent: true}, pool, func(int) time.Duration {
						t.Error("retry after deadline")
						return 0
					})
					return err
				}
				ctx := telemetry.With(t.Context(), telemetry.Meta{RequestID: "ping"})
				if err := call(pendingDeadline{ctx, time.Now().Add(budget)}); err != context.DeadlineExceeded || calls != 1 {
					t.Errorf("late response: err=%v calls=%d", err, calls)
				}
				spans := c.Recorder.Snapshot().Spans
				if len(spans) != 2 || spans[0].Role != "attempt" || spans[1].Role != "client" ||
					spans[0].Outcome != "error" || spans[1].Outcome != "error" {
					t.Error("expected one failed attempt and one failed call", spans)
				}
				if _, err := pool.Next(); err != discovery.ErrNoNodes {
					t.Error("node not ejected", err)
				}
				if err := call(ctx); err != governance.ErrOpen || calls != 1 {
					t.Fatal("circuit did not open", err, calls)
				}
				time.Sleep(cooldown)
				if err := call(ctx); err != nil || calls != 2 {
					t.Fatal("probe failed", err, calls)
				}
				if _, err := pool.Next(); err != nil {
					t.Fatal("node not restored", err)
				}
			})
		})
	}
}

func TestRPCDeadlineDuringObservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := Client{
			Timeout: time.Second,
			Next:    func() (string, error) { return "http://peer.invalid/rpc", nil },
			Transport: probeTransport(func(*http.Request) (*http.Response, error) {
				body := strings.NewReader(`{"jsonrpc":"2.0","id":"ping","result":731}`)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
			}),
			Recorder: telemetry.NewRecorder(func(_ context.Context, s telemetry.CompletedSpan) {
				if s.Role == "attempt" {
					time.Sleep(time.Second)
				}
			}),
		}
		ctx := telemetry.With(t.Context(), telemetry.Meta{RequestID: "ping"})
		reply, err := c.Call(ctx, Call{Method: "/echo", Params: lookup{}})
		if err != context.DeadlineExceeded || len(reply.Result) != 0 {
			t.Fatalf("late client result %q, err %v", reply.Result, err)
		}
	})
}
