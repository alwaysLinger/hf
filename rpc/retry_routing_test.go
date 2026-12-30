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
	t.Run("business error", func(t *testing.T) {
		// The code alone cannot prove the handler did not run.
		f := setup(t, "A")
		f.pool.SetPreferDifferentNodeOnRetry(true)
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
			f.replace(f.second)
			got, err := f.client.CallWithPool(t.Context(), f.call, f.pool, nil)
			if err != nil || string(got.Result) != "[42]" {
				t.Fatal(got, err)
			}
			f.replace(f.first, f.second)
			return 0
		}, nil)
	})
}
