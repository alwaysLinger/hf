package discovery

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestConsulWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const healthy = `[{"Service":{"Address":"127.0.0.1","Port":8000}}]`
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		pool := New()
		var calls, failures int
		var prev time.Time
		want := []struct {
			index, reply, body string
			status             int
			before             bool
		}{
			{"", "9", healthy, 200, false},
			{"9", "9", healthy, 200, true},
			{"9", "4", healthy, 200, true}, // rollback forces a new full read
			{"", "0", healthy, 200, true},  // zero clamps to one
			{"1", "", `[]`, 200, true},
			{"", "bad", `[]`, 200, true},
			{"", "17", `[]`, 503, true},
			{"", "17", "null", 200, true},
			{"", "17", `[{"Service":{"Address":"127.0.0.1","Port":8000}},{"Service":{"Address":"127.0.0.1","Port":8000}}]`, 200, true},
			{"", "18", `[]`, 200, true}, // only an authoritative empty set drains
			{"18", "19", healthy, 200, false},
		}
		client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if calls >= len(want) {
				t.Fatal("unexpected extra query")
			}
			step := want[calls]
			q := req.URL.Query()
			wait := ""
			if step.index != "" {
				wait = "2s"
			}
			if req.URL.Path != "/v1/health/service/orders" || req.Header.Get("X-Consul-Token") != "test" || q.Get("passing") != "true" || q.Get("index") != step.index || q.Get("wait") != wait {
				t.Fatalf("step %d unexpected query %v", calls, q)
			}
			n, e := pool.Next()
			if (step.before && (e != nil || n.URL != "http://127.0.0.1:8000")) || (!step.before && !errors.Is(e, ErrNoNodes)) {
				t.Fatalf("step %d pool %v err %v", calls, n, e)
			}
			if calls == 3 && time.Since(prev) < 250*time.Millisecond {
				t.Fatal("rapid replies not throttled")
			}
			if calls >= 5 && calls <= 9 && time.Since(prev) != (100*time.Millisecond)<<(calls-5) {
				t.Fatalf("step %d backoff %s", calls, time.Since(prev))
			}
			prev = time.Now()
			calls++
			h := make(http.Header)
			if step.reply != "" {
				h.Set("X-Consul-Index", step.reply)
			}
			if calls == len(want) {
				cancel()
			}
			return &http.Response{Header: h, StatusCode: step.status, Body: io.NopCloser(strings.NewReader(step.body))}, nil
		})}
		c, e := NewConsul(Config{Endpoint: "http://registry", Client: client, Token: "test"})
		require(t, e)
		err := c.Watch(ctx, "orders", pool, 2*time.Second, func(error) { failures++ })
		if !errors.Is(err, context.Canceled) || calls != len(want) || failures != 5 {
			t.Fatalf("unexpected cancellation %v calls=%d failures=%d", err, calls, failures)
		}
		if _, e := pool.Next(); !errors.Is(e, ErrNoNodes) {
			t.Fatal("canceled response restored a drained pool")
		}
		t.Log("index rollback, zero index, malformed headers, 503, bad snapshots, bounded retry and cancellation verified")
	})
}

func TestWatchSnapshotAge(t *testing.T) {
	for _, mode := range []string{"poll", "blocking"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pool := New()
				require(t, pool.SetMaxSnapshotAge(2*time.Second))
				calls := 0
				client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					calls++
					if calls > 3 {
						t.Fatal("unexpected extra query")
					}
					if req.URL.Query().Get("index") == "9" {
						time.Sleep(time.Second) // Simulate the blocking wait without an index change.
					}
					status := http.StatusOK
					if calls == 3 {
						status = http.StatusServiceUnavailable
					}
					return &http.Response{
						Header:     http.Header{"X-Consul-Index": {"9"}},
						StatusCode: status,
						Body:       io.NopCloser(strings.NewReader(`[{"Service":{"Address":"127.0.0.1","Port":8000}}]`)),
					}, nil
				})}
				c, err := NewConsul(Config{Endpoint: "http://registry", Client: client})
				require(t, err)
				if mode == "poll" {
					err = pool.Watch(t.Context(), c, "orders", time.Second)
				} else {
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					stop := c.Watch(ctx, "orders", pool, time.Second, func(e error) {
						err = e
						cancel()
					})
					if !errors.Is(stop, context.Canceled) {
						t.Fatal(stop)
					}
				}
				if calls != 3 || !errors.Is(err, ErrResponse) {
					t.Fatalf("calls=%d error=%v", calls, err)
				}
				// At 2s the initial list would have expired. The identical 1s
				// response renewed it until 3s, and the 503 did not extend it.
				if n, err := pool.Next(); err != nil || n.URL != "http://127.0.0.1:8000" {
					t.Fatal(n, err)
				}
				time.Sleep(time.Second)
				if _, err := pool.Next(); !errors.Is(err, ErrStaleSnapshot) {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestConsulWatchCancel(t *testing.T) {
	entered := make(chan struct{})
	canceled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Query().Get("index") == "" {
			w.Header().Set("X-Consul-Index", "12")
			io.WriteString(w, `[{"Service":{"Address":"127.0.0.1","Port":9000}}]`)
			return
		}
		if req.URL.Query().Get("index") != "12" {
			t.Error("wrong blocking index")
		}
		close(entered)
		<-req.Context().Done()
		close(canceled)
	}))
	defer server.Close()
	c, err := NewConsul(Config{Endpoint: server.URL})
	require(t, err)
	for _, d := range []time.Duration{0, time.Nanosecond, 4 * time.Second, 11 * time.Minute} {
		if e := c.Watch(t.Context(), "orders", New(), d, nil); !errors.Is(e, ErrInvalid) {
			t.Fatal("invalid wait accepted", d, e)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	pool := New()
	go func() {
		done <- c.Watch(ctx, "orders", pool, 2*time.Second, func(err error) { t.Errorf("unexpected failure: %v", err) })
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("expected a blocking request")
	}
	n, err := pool.Next()
	if err != nil || n.URL != "http://127.0.0.1:9000" {
		t.Fatal(n, err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not observe cancellation")
	}
	t.Log("HTTP fixture: initial indexed snapshot applied, cancellation terminated the in-flight blocking request")
}
