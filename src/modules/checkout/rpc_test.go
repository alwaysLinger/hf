package checkout

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/huangdijia/hyperf-go/src/discovery"
	"github.com/huangdijia/hyperf-go/src/rpc"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestOrderParameters(t *testing.T) {
	for _, v := range []string{`["42"]`, `{"id":"42"}`} {
		if id, e := orderID([]byte(v)); id != "42" || e != nil {
			t.Fatal(id, e)
		}
	}
	for _, v := range []string{`["0"]`, `["1","2"]`, `{"id":"42","id":"43"}`, `{"ID":"42"}`, `{"id":42}`, `[42]`, `{"id":"18446744073709551616"}`, `{"id":"042"}`} {
		if _, e := orderID([]byte(v)); e == nil {
			t.Fatal(v)
		}
	}
}
func TestSnapshotFailover(t *testing.T) {
	for _, k := range []string{"HF_RPC_CONSUL", "HF_RPC_ETCD", "HF_RPC_NACOS", "HF_RPC_NODES"} {
		t.Setenv(k, "")
	}
	var called atomic.Int32
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called.Add(1); w.WriteHeader(503) }))
	defer down.Close()
	service, _ := rpc.NewServer(time.Second, nil)
	service.Handle("/order/find", func(ctx context.Context, params json.RawMessage) (any, error) { return "ok", nil })
	up := httptest.NewServer(service)
	defer up.Close()
	t.Setenv("HF_RPC_NODES", `[{"url":"`+down.URL+`"},{"url":"`+up.URL+`"}]`)
	g, release, e := NewOrderRPC(nil)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	if e = applyNodes(g.pool, []byte(`[{"url":"invalid"}]`)); e == nil {
		t.Fatal("bad snapshot")
	}
	if _, e := RPCFind(t.Context(), []string{"42", "call-id"}, g); e != nil || called.Load() != 1 {
		t.Fatal("failover", e)
	}
	if e = applyNodes(g.pool, []byte("[]")); e != nil {
		t.Fatal(e)
	}
	if _, e := RPCFind(t.Context(), []string{"42", "call-id"}, g); !errors.Is(e, discovery.ErrNoNodes) {
		t.Fatal("empty did not drain", e)
	}
	t.Log("invalid snapshot retained, idempotent call failed over to second endpoint, empty snapshot drained nodes")
}
