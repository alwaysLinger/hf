package rpc

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/governance"
	"github.com/hyperf/hf/telemetry"
)

func TestPoolSnapshotAge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := discovery.New()
		if err := pool.SetMaxSnapshotAge(time.Second); err != nil {
			t.Fatal(err)
		}
		nodes := []discovery.Node{{URL: "http://pricing/rpc"}}
		if err := pool.Replace(nodes); err != nil {
			t.Fatal(err)
		}
		breaker, _ := governance.NewBreaker(2, time.Minute)
		var calls int
		c := Client{
			Timeout: 5 * time.Second,
			Policy:  governance.Policy{Attempts: 3, Backoff: time.Second, Breaker: breaker},
			Transport: probeTransport(func(*http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
			}),
		}
		call := func() error {
			_, err := c.CallWithPool(t.Context(), Call{Method: "/echo", Params: lookup{}}, pool, nil)
			return err
		}
		// Start one real failure short of opening the service circuit.
		if err := call(); err != HTTPError(503) || calls != 1 {
			t.Fatal(err, calls)
		}
		c.Recorder = telemetry.NewRecorder()
		start := time.Now()
		got, err := InvokeWithPool[lookup, lookup](t.Context(), &c, "/echo", lookup{}, true, pool, nil)
		if err != discovery.ErrStaleSnapshot || got != (lookup{}) || calls != 2 || time.Since(start) != time.Second {
			t.Fatal("expiry during backoff", got, err, calls, time.Since(start))
		}
		if err := call(); err != discovery.ErrStaleSnapshot || calls != 2 {
			t.Fatal("expired before first attempt", err, calls)
		}
		stats := c.Recorder.Snapshot()
		spans := stats.Spans
		if len(spans) != 3 || stats.Errors != 3 || spans[0].Role != "attempt" || spans[0].Parent != spans[1].Trace ||
			spans[1].Role != "client" || spans[2].Role != "client" {
			t.Fatal(stats)
		}
		// Neither refusal should count as another failure or erase the first.
		if err := pool.Replace(nodes); err != nil {
			t.Fatal(err)
		}
		if err := call(); err != HTTPError(503) || calls != 3 {
			t.Fatal("renewed snapshot blocked", err, calls)
		}
		if err := call(); err != governance.ErrOpen || calls != 3 {
			t.Fatal("prior failure forgotten", err, calls)
		}

		// A caller may explicitly classify local expiry as a service failure.
		c.Policy.Breaker, _ = governance.NewBreaker(1, time.Minute)
		c.Policy.CountsFailure = func(err error) bool { return err == discovery.ErrStaleSnapshot }
		time.Sleep(time.Second)
		if err := call(); err != discovery.ErrStaleSnapshot || calls != 3 {
			t.Fatal(err, calls)
		}
		if err := call(); err != governance.ErrOpen || calls != 3 {
			t.Fatal("custom classification ignored", err, calls)
		}
	})
}
