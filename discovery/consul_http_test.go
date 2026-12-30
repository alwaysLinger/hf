package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestConsulHTTPCheck(t *testing.T) {
	cfg := Config{Endpoint: "http://127.0.0.1:8500"}
	for _, p := range []string{
		"", "readyz", "//other", "http://other/ready", "/a//b", "/a/", "/.", "/a/../b",
		"/a?query", "/a#x", "/a%2fb", "/a\\b", "/a\nb", "/" + strings.Repeat("a", 128),
	} {
		if c, err := NewConsulWithHTTPCheck(cfg, p); c != nil || !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted invalid path %q: %v", p, err)
		}
	}
	if c, err := NewConsulWithHTTPCheck(Config{Endpoint: "bad"}, "/"); c != nil || !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid registry: %v", err)
	}
	for _, tc := range []struct{ endpoint, path, probe string }{
		{"http://127.0.0.1:8080/rpc", "/", "http://127.0.0.1:8080/"},
		{"https://[::1]:8443/rpc", "/health/v1.0/ready_z", "https://[::1]:8443/health/v1.0/ready_z"},
	} {
		t.Run(tc.probe, func(t *testing.T) {
			agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "PUT" || r.URL.Path != "/v1/agent/service/register" || r.URL.Query().Get("replace-existing-checks") != "true" || r.Header.Get("X-Consul-Token") != "acl-only" {
					t.Error("unexpected registration request")
				}
				var v struct {
					Meta    map[string]string
					Weights struct{ Passing int }
					Check   map[string]any
				}
				if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
					t.Error(err)
					return
				}
				want := map[string]any{"HTTP": tc.probe, "Method": "GET", "DisableRedirects": true, "Interval": "1s", "DeregisterCriticalServiceAfter": "2m"}
				if !reflect.DeepEqual(v.Check, want) || v.Meta["Path"] != "/rpc" || v.Meta["Protocol"] != "jsonrpc-http" || v.Weights.Passing != 3 {
					t.Errorf("invalid registration %+v", v)
				}
			}))
			defer agent.Close()
			c, err := NewConsulWithHTTPCheck(Config{Endpoint: agent.URL, Token: "acl-only"}, tc.path)
			require(t, err)
			require(t, c.Register(t.Context(), Instance{"checkout", "a", Node{tc.endpoint, 3}}))
		})
	}
}

// A login page returning 200 must not keep an unready instance in rotation.
func TestLiveConsulHTTPCheck(t *testing.T) {
	c, err := NewConsulWithHTTPCheck(Config{Endpoint: env(t, "M5_DISCOVERY_CONSUL")}, "/readyz")
	require(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var redirect, redirected, followed atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected probe method %s", r.Method)
		}
		if redirect.Load() {
			redirected.Store(true)
			http.Redirect(w, r, "/login", http.StatusFound)
		}
	})
	mux.HandleFunc("GET /login", func(http.ResponseWriter, *http.Request) { followed.Store(true) })
	host := httptest.NewServer(mux)
	defer host.Close()
	v := Instance{"checkout", "checkout-http", Node{host.URL + "/rpc", 3}}
	reg, err := RegisterScoped(ctx, c, v)
	require(t, err)
	defer func() { require(t, reg.Close()) }()
	eventually(t, ctx, c, v.Node)
	redirect.Store(true)
	eventually(t, ctx, c)
	if !redirected.Load() {
		t.Fatal("lost instance before serving a redirect")
	}
	redirect.Store(false)
	eventually(t, ctx, c, v.Node)
	if followed.Load() {
		t.Fatal("Consul followed the readiness redirect")
	}
	require(t, reg.Close())
	eventually(t, ctx, c)
	t.Log("GET /readyz: 200 -> 302 without following -> 200, RPC address and weight restored, then withdrawn")
}
