package rpc

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperf/hf/discovery"
	"github.com/hyperf/hf/governance"
	"github.com/hyperf/hf/telemetry"
)

func TestPoolRefreshDuringRetry(t *testing.T) {
	var a, b atomic.Int32
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer first.Close()
	handler := fixture(t)
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.Add(1)
		handler.ServeHTTP(w, r)
	}))
	defer second.Close()

	// Simulate only the Consul health API. Both RPC nodes receive real HTTP.
	entry := func(s *httptest.Server, weight int) string {
		addr := s.Listener.Addr().(*net.TCPAddr)
		return fmt.Sprintf(`{"Service":{"Address":%q,"Port":%d,"Meta":{"Protocol":"jsonrpc-http"},"Weights":{"Passing":%d}},"Checks":[{"Status":"passing"}]}`, addr.IP.String(), addr.Port, weight)
	}
	nodeA, nodeB := entry(first, 3), entry(second, 1)
	var health atomic.Value
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/health/service/pricing" || r.URL.Query().Get("passing") != "true" {
			t.Errorf("unexpected registry query %s", r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, health.Load())
	}))
	defer registry.Close()
	consul, err := discovery.NewConsul(discovery.Config{Endpoint: registry.URL})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := discovery.NewResilient(1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	refresh := func(snapshot string, want error) {
		t.Helper()
		health.Store(snapshot)
		if err := pool.Refresh(t.Context(), consul, "pricing"); !errors.Is(err, want) {
			t.Fatalf("refresh: got %v, want %v", err, want)
		}
	}
	refresh("["+nodeA+"]", nil)

	breaker, err := governance.NewWindowBreaker(1, time.Minute, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	client := Client{Timeout: 5 * time.Second, Recorder: telemetry.NewRecorder(), Policy: governance.Policy{Attempts: 2, Breaker: breaker}}
	ctx := telemetry.With(t.Context(), telemetry.Meta{RequestID: "pricing-1"})
	read := Call{Method: "/echo", Params: []int{42}, Idempotent: true}
	reply, err := client.CallWithPool(ctx, read, pool, func(int) time.Duration {
		// B appears between attempts. A still has the higher weight, but
		// the refresh must preserve its ejection after the first 503.
		refresh("["+nodeA+","+nodeB+"]", nil)
		return 0
	})
	if err != nil || string(reply.Result) != "[42]" || a.Load() != 1 || b.Load() != 1 {
		t.Fatalf("failover: result=%s err=%v A=%d B=%d", reply.Result, err, a.Load(), b.Load())
	}
	spans := client.Recorder.Snapshot().Spans
	if len(spans) != 3 || spans[2].Role != "client" || spans[2].Outcome != "ok" || spans[2].ID != "pricing-1" {
		t.Fatalf("logical call: %+v", spans)
	}
	for i, outcome := range []string{"error", "ok"} {
		s := spans[i]
		if s.Role != "attempt" || s.Outcome != outcome || s.Parent != spans[2].Trace || s.ID != spans[2].ID {
			t.Fatalf("attempt %d: %+v", i+1, spans)
		}
	}

	// A bad snapshot must retain B. Neither the recovered 503 nor the
	// following business error should open a one-failure service breaker.
	refresh("null", discovery.ErrResponse)
	var remote *Error
	_, err = client.CallWithPool(t.Context(), Call{Method: "/fail", Params: []int{}, Idempotent: true}, pool, nil)
	if !errors.As(err, &remote) || remote.Code != 404 || a.Load() != 1 || b.Load() != 2 {
		t.Fatalf("business error: err=%v A=%d B=%d", err, a.Load(), b.Load())
	}
	if _, err := client.CallWithPool(t.Context(), read, pool, nil); err != nil || a.Load() != 1 || b.Load() != 3 {
		t.Fatalf("after 404: err=%v A=%d B=%d", err, a.Load(), b.Load())
	}
	refresh("[]", nil)
	if _, err := client.CallWithPool(t.Context(), read, pool, nil); !errors.Is(err, discovery.ErrNoNodes) || a.Load() != 1 || b.Load() != 3 {
		t.Fatalf("drain: err=%v A=%d B=%d", err, a.Load(), b.Load())
	}
	refresh("["+nodeB+"]", nil)
	if _, err := client.CallWithPool(t.Context(), read, pool, nil); err != nil || a.Load() != 1 || b.Load() != 4 {
		t.Fatalf("recovery: err=%v A=%d B=%d", err, a.Load(), b.Load())
	}
}
