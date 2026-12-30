package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"time"

	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/governance"
	"github.com/hyperf/hf/rpc"
)

// Keep non-idempotent and local-admission controls outside the load arms.
func contract() {
	var hits atomic.Int32
	var hang atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		readBody(r.Body)
		hits.Add(1)
		if hang.Load() {
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
			return
		}
		w.WriteHeader(503)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	pool := discovery.New()
	replace := func() { fail(pool.Replace([]discovery.Node{{URL: server.URL}})) }
	c := rpc.Client{Timeout: 200 * time.Millisecond, Policy: governance.Policy{Attempts: 2, Backoff: 10 * time.Millisecond}}
	probe := func(idempotent bool, class string, count int32) {
		old := hits.Load()
		_, e := c.CallWithPool(ctx, rpc.Call{Method: "test", Params: map[string]int{"key": 1}, Idempotent: idempotent}, pool, nil)
		_, actual := classify(e)
		require(actual == class && hits.Load()-old == count, "want %s/%d, got %s/%d", class, count, actual, hits.Load()-old)
		fmt.Printf("contract idempotent=%v class=%s actual_receipts=%d\n", idempotent, class, count)
	}
	probe(true, "empty", 0)
	replace()
	probe(false, "503", 1)
	var err error
	c.Policy.Breaker, err = governance.NewBreaker(1, 250*time.Millisecond)
	fail(err)
	probe(true, "503", 2)
	probe(true, "open", 0)
	time.Sleep(260 * time.Millisecond)
	old := hits.Load()
	_, e := c.CallWithPool(ctx, rpc.Call{Method: "test", Params: map[string]string{"key": strings.Repeat("x", rpc.MaxBytes)}}, pool, nil)
	require(e != nil && hits.Load() == old, "local oversized payload reached peer")
	fail(pool.Replace(nil))
	probe(true, "empty", 0)
	replace()
	hang.Store(true)
	probe(true, "timeout", 1)
	probe(true, "open", 0)
	fmt.Println("contract controls passed")
}
