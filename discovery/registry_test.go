package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
)

func TestConsul(t *testing.T) {
	const key = "test-only"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("X-Consul-Token") != key {
			t.Error("missing ACL token")
		}
		switch r.Method + " " + r.URL.Path {
		case "PUT /v1/agent/service/register":
			var v struct {
				ID, Name, Address string
				Port              int
				Meta              map[string]string
				Weights           struct{ Passing int }
				Check             struct{ TCP string }
			}
			if e := json.NewDecoder(r.Body).Decode(&v); e != nil || v.ID != "primary" || v.Address != "127.0.0.1" || v.Name != "checkout" || v.Port != 9080 || v.Meta["Protocol"] != "jsonrpc-http" || v.Weights.Passing != 3 || v.Check.TCP != "127.0.0.1:9080" || v.Meta["Path"] != "/rpc" {
				t.Errorf("registration %#v %v", v, e)
			}
		case "GET /v1/health/service/checkout":
			if r.URL.Query().Get("passing") != "true" {
				t.Error("missing health filter")
			}
			fmt.Fprint(w, `[
 {"Service":{"Address":"127.0.0.1","Port":9080,"Meta":{"Protocol":"jsonrpc-http","Scheme":"https","Path":"/rpc"},"Weights":{"Passing":3}},"Checks":[{"Status":"passing"}]},
 {"Service":{"Address":"127.0.0.1","Port":9081},"Checks":[{"Status":"passing"},{"Status":"critical"}]},
 {"Service":{"Address":"127.0.0.1","Port":9082,"Meta":{"Protocol":"grpc"}}},
 {"Service":{"Address":"::1","Port":9083,"Weights":{"Passing":1}}}
 ]`)
		case "PUT /v1/agent/service/deregister/primary":
		case "GET /v1/kv/hf/orders":
			if r.URL.Query().Get("raw") != "true" {
				t.Error("raw bytes not requested")
			}
			fmt.Fprint(w, "v1")
		case "GET /v1/kv/missing":
			w.WriteHeader(404)
		case "PUT /v1/kv/hf/orders":
			raw, e := io.ReadAll(r.Body)
			if e != nil || string(raw) != "v1" {
				t.Error("wrong value")
			}
			fmt.Fprint(w, "true")
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	ctx := t.Context()
	c, e := NewConsul(Config{Endpoint: server.URL, Token: key})
	require(t, e)
	v := Instance{"checkout", "primary", Node{"https://127.0.0.1:9080/rpc", 3}}
	require(t, c.Register(ctx, v))
	nodes, e := c.Resolve(ctx, "checkout")
	require(t, e)
	if !slices.Equal(nodes, []Node{{"http://[::1]:9083", 1}, v.Node}) {
		t.Fatal(nodes)
	}
	require(t, c.Deregister(ctx, v))
	require(t, c.PutKV(ctx, "hf/orders", []byte("v1")))
	val, e := c.GetKV(ctx, "hf/orders")
	if e != nil || string(val) != "v1" {
		t.Fatal(e, string(val))
	}
	if _, err := c.GetKV(ctx, "missing"); !errors.Is(err, ErrMissing) {
		t.Fatal(err)
	}
	if _, err := c.GetKV(ctx, "hf/../other"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if calls.Load() != 6 {
		t.Fatal(calls.Load())
	}
	t.Log("HTTP fixture: Consul register + filter critical/wrong protocol + deregister + KV")
}

func TestNacos(t *testing.T) {
	var registrations atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("groupName") != "hf" || q.Get("namespaceId") != "n1" || q.Get("serviceName") != "orders" {
			t.Error("wrong service scope")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /nacos/v1/ns/instance/list":
			if q.Get("healthyOnly") != "true" {
				t.Error("missing health filter")
			}
			fmt.Fprint(w, `{"hosts":[
 {"ip":"127.0.0.1","port":9080,"weight":0.25,"healthy":true},
 {"ip":"127.0.0.1","port":9081,"healthy":false},
 {"ip":"127.0.0.1","port":9082,"healthy":true,"enabled":false},
 {"ip":"127.0.0.1","port":9083,"healthy":true,"metadata":{"protocol":"grpc"}},
 {"ip":"127.0.0.1","port":9084,"healthy":true,"weight":0}
 ]}`)
		case "PUT /nacos/v1/ns/instance/beat":
			fmt.Fprint(w, `{"code":20404}`)
		case "POST /nacos/v1/ns/instance":
			registrations.Add(1)
			if q.Get("ip") != "127.0.0.1" || q.Get("port") != "9080" || q.Get("ephemeral") != "true" {
				t.Error("incorrect instance")
			}
			fmt.Fprint(w, "ok")
		case "DELETE /nacos/v1/ns/instance":
			fmt.Fprint(w, "error")
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	ctx := t.Context()
	n, e := NewNacos(Config{Endpoint: server.URL, Group: "hf", Namespace: "n1"})
	require(t, e)
	v := Instance{"orders", "primary", Node{"http://127.0.0.1:9080", 25}}
	require(t, n.Register(ctx, v))
	nodes, e := n.Resolve(ctx, v.Service)
	require(t, e)
	if !slices.Equal(nodes, []Node{v.Node}) {
		t.Fatal(nodes)
	}
	require(t, n.Heartbeat(ctx, v))
	if registrations.Load() != 2 {
		t.Fatal("missing re-registration")
	}
	if e := n.Deregister(ctx, v); !errors.Is(e, ErrResponse) {
		t.Fatal(e)
	}
	t.Log("HTTP fixture: Nacos group + namespace + weight 0.25 -> 25 + heartbeat 20404 re-register")
}

func TestErrorRetention(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/health/service/redirect":
			http.Redirect(w, r, "/fail", 302)
		case "/v1/health/service/unavailable":
			w.WriteHeader(503)
		case "/fail":
			t.Error("followed redirect")
		default:
			fmt.Fprint(w, "null")
		}
	}))
	defer s.Close()
	c, e := NewConsul(Config{Endpoint: s.URL})
	require(t, e)
	p := New()
	v := Node{"http://localhost:8110", 1}
	require(t, p.Replace([]Node{v}))
	for _, name := range []string{"redirect", "invalid", "unavailable"} {
		if e := p.Refresh(t.Context(), c, name); !errors.Is(e, ErrResponse) {
			t.Fatal(e)
		}
		if n, e := p.Next(); e != nil || n != v {
			t.Fatal("snapshot changed")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := c.Resolve(ctx, "unavailable"); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
