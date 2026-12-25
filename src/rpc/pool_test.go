package rpc

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hyperf-go/src/discovery"
	"github.com/hyperf/hyperf-go/src/governance"
	"github.com/hyperf/hyperf-go/src/telemetry"
)

func TestPoolFailover(t *testing.T) {
	ctx := telemetry.With(t.Context(), telemetry.Meta{RequestID: "request-42"})
	handler := fixture(t)
	var healthy atomic.Bool
	var a, b atomic.Int32
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.Add(1)
		if !healthy.Load() {
			w.WriteHeader(503)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer first.Close()
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.Add(1)
		handler.ServeHTTP(w, r)
	}))
	defer second.Close()
	client := Client{Timeout: 5 * time.Second, Policy: governance.Policy{Attempts: 2}}
	call := Call{Method: "/echo", Params: map[string]string{"key": "value"}}
	for _, safe := range []bool{false, true} {
		a.Store(0)
		b.Store(0)
		pool, err := discovery.NewResilient(1, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if err := pool.Replace([]discovery.Node{{URL: first.URL, Weight: 3}, {URL: second.URL}}); err != nil {
			t.Fatal(err)
		}
		call.Idempotent = safe
		var retries int
		_, err = client.CallWithPool(ctx, call, pool, func(i int) time.Duration {
			retries = i
			return time.Millisecond
		})
		if !safe {
			if !errors.Is(err, HTTPError(503)) || retries != 0 || a.Load() != 1 || b.Load() != 0 {
				t.Fatal("unsafe replay", err, retries, a.Load(), b.Load())
			}
			continue
		}
		if err != nil || retries != 1 || a.Load() != 1 || b.Load() != 1 {
			t.Fatal("failover", err, retries, a.Load(), b.Load())
		}
		healthy.Store(true)
		time.Sleep(time.Second)
		if _, err := client.CallWithPool(ctx, call, pool, nil); err != nil || a.Load() != 2 || b.Load() != 1 {
			t.Fatal("probe", err, a.Load(), b.Load())
		}
	}
}
