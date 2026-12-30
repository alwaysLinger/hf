package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/governance"
)

func TestPoolRetryRouting(t *testing.T) {
	// At 5:1 the normal scheduler picks A twice before its second 503
	// ejects it. Keep A in the snapshot to model a delayed refresh.
	type trial struct {
		pool          *discovery.Pool
		client        Client
		call          Call
		a, b          *Server
		first, second discovery.Node
		replace       func(...discovery.Node)
		peer          func(string, *Server, int) discovery.Node
	}
	setup := func(t *testing.T, want string) *trial {
		t.Helper()
		pool, err := discovery.NewResilient(2, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		f := &trial{
			pool:   pool,
			client: Client{Timeout: 5 * time.Second, Policy: governance.Policy{Attempts: 2}},
			call:   Call{Method: "/echo", Params: []int{42}, Idempotent: true},
			a:      fixture(t), b: fixture(t),
		}
		var mu sync.Mutex
		var hits string
		t.Cleanup(func() {
			mu.Lock()
			defer mu.Unlock()
			if hits != want {
				t.Errorf("got HTTP attempts %s, want %s", hits, want)
			}
		})
		f.peer = func(name string, s *Server, weight int) discovery.Node {
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				hits += name
				mu.Unlock()
				s.ServeHTTP(w, r)
			}))
			t.Cleanup(h.Close)
			return discovery.Node{URL: h.URL, Weight: weight}
		}
		f.replace = func(nodes ...discovery.Node) {
			t.Helper()
			if err := pool.Replace(nodes); err != nil {
				t.Fatal(err)
			}
		}
		f.first, f.second = f.peer("A", f.a, 5), f.peer("B", f.b, 1)
		f.replace(f.first, f.second)
		return f
	}
	run := func(t *testing.T, f *trial, backoff func(int) time.Duration, want error) {
		t.Helper()
		<-f.a.BeginHTTPDrain()
		got, err := f.client.CallWithPool(t.Context(), f.call, f.pool, backoff)
		if !errors.Is(err, want) || err == nil && string(got.Result) != "[42]" || f.a.recorder.Snapshot().Calls != 0 {
			t.Fatalf("reply %s, err %v, want %v, A handler calls %d", got.Result, err, want, f.a.recorder.Snapshot().Calls)
		}
	}
	t.Run("default", func(t *testing.T) {
		run(t, setup(t, "AA"), nil, HTTPError(503))
	})
	t.Run("prefer other", func(t *testing.T) {
		f := setup(t, "AB")
		f.pool.SetPreferDifferentNodeOnRetry(true)
		run(t, f, nil, nil)
	})
	t.Run("single node", func(t *testing.T) {
		f := setup(t, "AA")
		f.pool.SetPreferDifferentNodeOnRetry(true)
		f.replace(f.first)
		run(t, f, nil, HTTPError(503))
	})
	t.Run("write", func(t *testing.T) {
		f := setup(t, "A")
		f.pool.SetPreferDifferentNodeOnRetry(true)
		f.call.Idempotent = false
		run(t, f, nil, HTTPError(503))
	})
	businessError := func(t *testing.T, f *trial) {
		t.Helper()
		// The code alone cannot prove the handler did not run.
		f.call.Method = "/reserved"
		if err := f.a.Handle(f.call.Method, func(context.Context, json.RawMessage) (any, error) {
			return nil, &Error{Code: -32002, Message: "Server draining"}
		}); err != nil {
			t.Fatal(err)
		}
		got, err := f.client.CallWithPool(t.Context(), f.call, f.pool, nil)
		if err == nil || got.Failure == nil || got.Failure.Code != -32002 || f.a.recorder.Snapshot().Calls != 1 {
			t.Fatal(got, err)
		}
	}
	t.Run("business error", func(t *testing.T) {
		f := setup(t, "A")
		f.pool.SetPreferDifferentNodeOnRetry(true)
		businessError(t, f)
	})
	t.Run("only avoid last", func(t *testing.T) {
		// C is healthy, but after B fails A is again the preferred candidate.
		f := setup(t, "ABA")
		f.pool.SetPreferDifferentNodeOnRetry(true)
		<-f.b.BeginHTTPDrain()
		f.replace(f.first, f.second, f.peer("C", fixture(t), 1))
		f.client.Policy.Attempts = 3
		run(t, f, nil, HTTPError(503))
	})
	untried := func(t *testing.T, want string) *trial {
		t.Helper()
		f := setup(t, want)
		f.pool.SetPreferUntriedNodesOnRetry(true)
		<-f.b.BeginHTTPDrain()
		f.replace(f.first, f.second, f.peer("C", fixture(t), 1))
		f.client.Policy.Attempts = 3
		return f
	}
	t.Run("prefer untried", func(t *testing.T) {
		run(t, untried(t, "ABC"), nil, nil)
	})
	t.Run("untried beyond attempt limit", func(t *testing.T) {
		f := untried(t, "AB")
		f.client.Policy.Attempts = 2
		run(t, f, nil, HTTPError(503))
	})
	t.Run("untried beyond quota", func(t *testing.T) {
		f := untried(t, "AB")
		bucket, err := governance.NewBucket(0.01, 2)
		if err != nil {
			t.Fatal(err)
		}
		f.client.Policy.Bucket = bucket
		run(t, f, nil, governance.ErrLimited)
	})
	t.Run("untried write", func(t *testing.T) {
		f := untried(t, "A")
		f.call.Idempotent = false
		run(t, f, nil, HTTPError(503))
	})
	t.Run("untried business error", func(t *testing.T) {
		businessError(t, untried(t, "A"))
	})
	nested := func(t *testing.T, f *trial, node discovery.Node) {
		t.Helper()
		f.replace(node)
		got, err := f.client.CallWithPool(t.Context(), f.call, f.pool, nil)
		if err != nil || string(got.Result) != "[42]" {
			t.Fatal(got, err)
		}
	}
	t.Run("untried after refresh and overlapping call", func(t *testing.T) {
		f := setup(t, "ABCC")
		f.pool.SetPreferUntriedNodesOnRetry(true)
		f.client.Policy.Attempts = 3
		<-f.b.BeginHTTPDrain()
		third := f.peer("C", fixture(t), 1)
		run(t, f, func(retry int) time.Duration {
			if retry == 2 {
				// A and B disappear and return in new positions. Only the
				// nested call has tried C when the outer call resumes.
				nested(t, f, third)
				f.replace(third, f.first, f.second)
			}
			return 0
		}, nil)
	})
	t.Run("refresh between attempts", func(t *testing.T) {
		f := setup(t, "AC")
		f.pool.SetPreferDifferentNodeOnRetry(true)
		third := f.peer("C", fixture(t), 1)
		run(t, f, func(int) time.Duration { f.replace(f.first, third); return 0 }, nil)
	})
	t.Run("overlapping calls", func(t *testing.T) {
		// An independent call on the same client and pool reaches B while
		// the first backs off. Its selection must not replace the first's A.
		f := setup(t, "ABB")
		f.pool.SetPreferDifferentNodeOnRetry(true)
		run(t, f, func(int) time.Duration {
			nested(t, f, f.second)
			f.replace(f.first, f.second)
			return 0
		}, nil)
	})
}
